package store

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestPostgresExecutionOwnerRejectsAnotherServerBeforeRecovery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repository, err := NewSQLRepository(db, SQLDialectPostgres)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT pg_try_advisory_lock").WithArgs(executionOwnershipKey).WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(false))
	if _, err := repository.AcquireExecutionOwnership(context.Background()); err == nil {
		t.Fatal("second active execution owner accepted")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionOwnershipAdmissionStateMachine(t *testing.T) {
	// 一次瞬时探测失败不得锁定准入；N 次连续失败进入退化并拒绝新请求；
	// 探测恢复即自动回到就绪；只有真实的所有权冲突才永久失去。
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	if ready, diagnostic := ownership.Admission(); !ready || diagnostic != "execution_ready" {
		t.Fatalf("fresh ownership admission = %v/%s", ready, diagnostic)
	}
	for failures := 1; failures < ExecutionOwnershipDegradedAfter; failures++ {
		if degraded := ownership.ProbeFailed(); degraded {
			t.Fatalf("transient ping failure %d degraded admission", failures)
		}
		if ready, diagnostic := ownership.Admission(); !ready || diagnostic != "execution_ready" {
			t.Fatalf("admission degraded after %d failures = %v/%s", failures, ready, diagnostic)
		}
	}
	if !ownership.ProbeFailed() {
		t.Fatal("expected degraded admission after the failure threshold")
	}
	if ready, diagnostic := ownership.Admission(); ready || diagnostic != ExecutionOwnershipAdmissionDegraded {
		t.Fatalf("degraded admission = %v/%s", ready, diagnostic)
	}
	// 探测恢复：退化自动清除，无需重启。
	ownership.ProbeSucceeded()
	if ready, diagnostic := ownership.Admission(); !ready || diagnostic != "execution_ready" {
		t.Fatalf("admission did not self-heal = %v/%s", ready, diagnostic)
	}
}

func TestExecutionOwnershipLatchesOnlyOnGenuineConflict(t *testing.T) {
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	for i := 0; i < ExecutionOwnershipDegradedAfter; i++ {
		ownership.ProbeFailed()
	}
	ownership.OwnershipConflict()
	if ready, diagnostic := ownership.Admission(); ready || diagnostic != "execution_ownership_lost" {
		t.Fatalf("conflicted admission = %v/%s", ready, diagnostic)
	}
	select {
	case <-ownership.Lost:
	default:
		t.Fatal("genuine ownership conflict must close the lost channel")
	}
	// lost 之后的探测不得复活所有权。
	ownership.ProbeSucceeded()
	if ready, diagnostic := ownership.Admission(); ready || diagnostic != "execution_ownership_lost" {
		t.Fatalf("lost ownership resurrected = %v/%s", ready, diagnostic)
	}
}

func TestExecutionOwnershipReacquireBackoffIsBounded(t *testing.T) {
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	for i := 0; i < ExecutionOwnershipDegradedAfter; i++ {
		ownership.ProbeFailed()
	}
	if !ownership.ShouldReacquire() {
		t.Fatal("first reacquire attempt must happen immediately at degraded")
	}
	ownership.failures = ExecutionOwnershipDegradedAfter + executionOwnershipReacquireGap - 1
	if ownership.ShouldReacquire() {
		t.Fatal("reacquire attempt fired inside the bounded gap")
	}
	ownership.failures = ExecutionOwnershipDegradedAfter + executionOwnershipReacquireGap
	if !ownership.ShouldReacquire() {
		t.Fatal("reacquire attempt must fire at the gap boundary")
	}
}

func TestExecutionOwnershipCloseWithoutConnection(t *testing.T) {
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	if err := ownership.Close(); err != nil {
		t.Fatalf("close without connection: %v", err)
	}
}

func TestPostgresExecutionOwnerDegradesOnTransientPingFailure(t *testing.T) {
	// 单次探测失败进入退化但不永久失去所有权；退化可自动恢复（既有的 1 次失败即失去语义已废止）。
	// 缩短监视周期避免 5 次生产周期探测与 5s 超时竞态；defer LIFO 保证先关闭监视循环再恢复全局变量。
	restore := shortenOwnershipMonitorForTest()
	defer restore()

	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repository, err := NewSQLRepository(db, SQLDialectPostgres)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT pg_try_advisory_lock").WithArgs(executionOwnershipKey).WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(true))
	// 后续探测不再设置期望：sqlmock 使其失败，监视循环按连续失败计数进入退化。
	mock.ExpectPing().WillReturnError(errors.New("ownership connection lost"))
	ownership, err := repository.AcquireExecutionOwnership(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = ownership.Close()
		}
	}()
	deadline := time.Now().Add(ownershipTestDeadline)
	for {
		ready, diagnostic := ownership.Admission()
		if !ready {
			if diagnostic != ExecutionOwnershipAdmissionDegraded {
				t.Fatalf("degraded diagnostic = %s, want %s", diagnostic, ExecutionOwnershipAdmissionDegraded)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ownership did not degrade after repeated ping failures")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// 瞬时退化不得关闭 Lost；永久失去仅由真实的所有权冲突触发。
	select {
	case <-ownership.Lost:
		t.Fatal("transient ping failure must not report ownership loss")
	default:
	}
	// 监视循环仍在运行（未放弃自我恢复），关闭后随运行时一起释放。
	closed = true
	if err := ownership.Close(); err != nil {
		t.Fatalf("close degraded ownership: %v", err)
	}
}

// 缩短后的监视周期与重取截止（生产值为 1s / 5s）以及监视回归的统一等待上限。
const (
	ownershipTestPingInterval   = 10 * time.Millisecond
	ownershipTestReacquireBound = 50 * time.Millisecond
	ownershipTestDeadline       = 5 * time.Second
)

// shortenOwnershipMonitorForTest 缩短监视周期与重取截止以加速回归。返回的恢复函数必须在
// ownershipMonitorFixture.start 的停止函数之后调用，避免与仍在读取的监视循环竞争。
func shortenOwnershipMonitorForTest() func() {
	interval, bound := executionOwnershipPingInterval, executionOwnershipReacquireTimeout
	executionOwnershipPingInterval, executionOwnershipReacquireTimeout = ownershipTestPingInterval, ownershipTestReacquireBound
	return func() { executionOwnershipPingInterval, executionOwnershipReacquireTimeout = interval, bound }
}

// ownershipMonitorFixture 提供启用了探测监视的 Postgres 仓储；未声明期望的探测一律失败，
// 驱动状态机进入退化。sqlmock 不支持与驱动调用并发的期望注册：期望必须在 start 之前声明。
type ownershipMonitorFixture struct {
	repository *SQLRepository
	mock       sqlmock.Sqlmock
	ownership  *ExecutionOwnership
}

func newOwnershipMonitorFixture(t *testing.T) *ownershipMonitorFixture {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewSQLRepository(db, SQLDialectPostgres)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	lost := make(chan struct{})
	return &ownershipMonitorFixture{
		repository: repository, mock: mock,
		ownership: &ExecutionOwnership{Lost: lost, lost: lost, connection: connection},
	}
}

// start 在测试拥有的 goroutine 内启动监视循环；停止函数等待循环退出，让缩短后的包级周期
// 可以在没有读者时安全恢复。停止函数可重复调用。
func (f *ownershipMonitorFixture) start() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.repository.monitorExecutionOwnership(ctx, f.ownership)
	}()
	return func() {
		cancel()
		<-done
	}
}

// waitUntilOwnershipCondition 轮询所有权状态机直到条件成立；监视循环卡死时以明确信息失败。
func waitUntilOwnershipCondition(t *testing.T, message string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(ownershipTestDeadline)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(ownershipTestPingInterval)
	}
}

func ownershipSnapshot(ownership *ExecutionOwnership) (state ExecutionOwnershipState, failures int, holdingConnection bool) {
	ownership.mu.Lock()
	defer ownership.mu.Unlock()
	return ownership.state, ownership.failures, ownership.connection != nil
}

func expectOwnershipLock(mock sqlmock.Sqlmock) *sqlmock.ExpectedQuery {
	return mock.ExpectQuery("SELECT pg_try_advisory_lock").WithArgs(executionOwnershipKey)
}

func TestExecutionOwnershipMonitorRetriesAfterFailedReacquire(t *testing.T) {
	// 重取失败（数据库仍不可达）后监视循环不得退出：保持退化并在下一个重取点继续尝试，
	// 直到重新取得所有权。回归点：失败即退出会把准入永久锁在退化，直到后端重启。
	restore := shortenOwnershipMonitorForTest()
	defer restore()
	fixture := newOwnershipMonitorFixture(t)
	// 第一次重取因锁查询失败而落空，第二次重取成功。
	expectOwnershipLock(fixture.mock).WillReturnError(errors.New("database is restarting"))
	expectOwnershipLock(fixture.mock).WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(true))
	stop := fixture.start()
	defer stop()

	waitUntilOwnershipCondition(t, "ownership did not degrade after repeated ping failures", func() bool {
		state, _, _ := ownershipSnapshot(fixture.ownership)
		return state == ExecutionOwnershipDegraded
	})
	waitUntilOwnershipCondition(t, "ownership stayed degraded after a failed reacquire attempt", func() bool {
		state, _, _ := ownershipSnapshot(fixture.ownership)
		return state == ExecutionOwnershipReady
	})
	stop()
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("monitor did not retry the reacquire: %v", err)
	}
}

func TestExecutionOwnershipInFlightWorkDefersReacquire(t *testing.T) {
	// 退化期间存在在飞执行时不得释放并重取所有权：独占锁短暂空出的窗口会让另一运行时
	// 取得执行权并对在飞阶段执行恢复。在飞执行结束后才重取并回到就绪。
	restore := shortenOwnershipMonitorForTest()
	defer restore()
	fixture := newOwnershipMonitorFixture(t)
	expectOwnershipLock(fixture.mock).WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(true))
	var inFlight atomic.Bool
	inFlight.Store(true)
	fixture.ownership.SetInFlightPredicate(inFlight.Load)
	stop := fixture.start()
	defer stop()

	// 进入退化后越过前两个重取点：保持退化，旧连接始终未被释放（任何重取尝试都会先释放它）。
	waitUntilOwnershipCondition(t, "ownership did not degrade after repeated ping failures", func() bool {
		state, _, _ := ownershipSnapshot(fixture.ownership)
		return state == ExecutionOwnershipDegraded
	})
	pastSecondAttempt := (ExecutionOwnershipDegradedAfter + executionOwnershipReacquireGap) * 2
	deadline := time.Now().Add(ownershipTestDeadline)
	for {
		state, failures, holding := ownershipSnapshot(fixture.ownership)
		if !holding || state != ExecutionOwnershipDegraded {
			t.Fatalf("in-flight work must keep the lock held while degraded: holding=%v state=%s failures=%d", holding, state, failures)
		}
		if failures >= pastSecondAttempt {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ownership monitor stopped counting probe failures")
		}
		time.Sleep(ownershipTestPingInterval)
	}

	inFlight.Store(false)
	waitUntilOwnershipCondition(t, "ownership did not reacquire after in-flight work ended", func() bool {
		state, _, _ := ownershipSnapshot(fixture.ownership)
		return state == ExecutionOwnershipReady
	})
	stop()
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ownership was not reacquired after in-flight work ended: %v", err)
	}
}

func TestExecutionOwnershipReacquireAttemptIsBounded(t *testing.T) {
	// 单次重取尝试有独立截止：锁查询停滞时在截止后返回并保持退化，不阻塞监视循环。
	restore := shortenOwnershipMonitorForTest()
	defer restore()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repository, err := NewSQLRepository(db, SQLDialectPostgres)
	if err != nil {
		t.Fatal(err)
	}
	// 停滞明显长于截止、又短于等待上限：截止失效时调用会带着“已取得”返回并使回归失败。
	expectOwnershipLock(mock).WillDelayFor(3 * time.Second).WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(true))
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	result := make(chan bool, 1)
	go func() { result <- repository.reacquireExecutionOwnership(context.Background(), ownership) }()
	select {
	case reacquired := <-result:
		if reacquired {
			t.Fatal("a stalled lock query must not be reported as reacquired ownership")
		}
	case <-time.After(ownershipTestDeadline):
		t.Fatal("reacquire attempt blocked on a stalled lock query")
	}
}

func TestExecutionOwnershipInFlightPredicateRunsOutsideOwnershipLock(t *testing.T) {
	// 谓词在所有权锁之外调用。运行时的准入路径先持运行时读锁再取所有权锁，谓词则读取
	// 运行时状态；持锁调用会在这两把锁之间形成循环等待，卡死整个 Task Runtime。
	lost := make(chan struct{})
	ownership := &ExecutionOwnership{Lost: lost, lost: lost}
	ownership.SetInFlightPredicate(func() bool {
		ready, _ := ownership.Admission()
		return ready
	})
	result := make(chan bool, 1)
	go func() { result <- ownership.HasInFlightExecutions() }()
	select {
	case inFlight := <-result:
		if !inFlight {
			t.Fatal("in-flight predicate result was not returned")
		}
	case <-time.After(ownershipTestDeadline):
		t.Fatal("in-flight predicate ran while holding the ownership lock")
	}
}
