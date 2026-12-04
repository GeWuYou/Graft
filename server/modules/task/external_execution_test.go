package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"graft/server/internal/moduleapi"
	taskstore "graft/server/modules/task/store"
)

func TestExternalExecutionSuccessAdvancesNonFinalStage(t *testing.T) {
	runtime, repository, taskID := newExternalExecutionPipeline(t)
	lease := settleFirstExternalExecutionStage(t, runtime, taskID)
	assertExternalExecutionAdvanced(t, repository, taskID, lease.StageID)
	if err := runtime.runOne(context.Background()); err != nil {
		t.Fatalf("run final local stage: %v", err)
	}
	if task := mustTask(t, repository, taskID); task.Status != moduleapi.TaskStatusSuccess {
		t.Fatalf("task after final stage = %#v", task)
	}
}

func newExternalExecutionPipeline(t *testing.T) (*Runtime, *taskstore.SQLRepository, uint64) {
	t.Helper()
	runtime, repository := newRuntimeForTest(t)
	if err := runtime.RegisterStageExecutor(&recordingExecutor{}); err != nil {
		t.Fatalf("register final executor: %v", err)
	}
	input := testSubmitInput(2, 1)
	input.Plan.Stages[0].RecoveryPolicy = moduleapi.StageRecoveryManualReconcile
	input.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation("operation-stage-1")
	receipt, err := runtime.Submit(context.Background(), input)
	if err != nil {
		t.Fatalf("submit external execution task: %v", err)
	}
	if err := runtime.runOne(context.Background()); err != nil {
		t.Fatalf("run local worker with external stage pending: %v", err)
	}
	pending, err := repository.ListStages(context.Background(), receipt.TaskID)
	if err != nil || len(pending) != 2 || pending[0].Status != moduleapi.StageStatusPending || pending[0].Attempt != 0 {
		t.Fatalf("external stage after local worker = %#v err=%v", pending, err)
	}
	return runtime, repository, receipt.TaskID
}

func settleFirstExternalExecutionStage(t *testing.T, runtime *Runtime, taskID uint64) moduleapi.ExternalExecutionLease {
	t.Helper()
	lease := claimTestExternalExecution(t, runtime)
	if lease.TaskID != taskID || lease.StageID == 0 || lease.Attempt != 1 || lease.FenceToken == "" {
		t.Fatalf("claimed lease = %#v", lease)
	}
	if err := runtime.AppendExternalExecutionLogs(context.Background(), moduleapi.ExternalExecutionLogBatch{
		Handle:  externalExecutionHandle(lease),
		Entries: []moduleapi.TaskLogEntry{{Stream: "system", Level: "info", Line: "provider operation started"}},
	}); err != nil {
		t.Fatalf("append external logs: %v", err)
	}
	settlement, err := runtime.SettleExternalExecution(context.Background(), testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeSuccess, ""))
	if err != nil {
		t.Fatalf("settle external execution: %v", err)
	}
	if settlement.Status != moduleapi.TaskStatusRunning {
		t.Fatalf("non-final settlement status = %s", settlement.Status)
	}
	return lease
}

func assertExternalExecutionAdvanced(t *testing.T, repository *taskstore.SQLRepository, taskID uint64, stageID uint64) {
	t.Helper()
	stages, err := repository.ListStages(context.Background(), taskID)
	if err != nil || len(stages) != 2 || stages[0].Status != moduleapi.StageStatusSuccess || stages[1].Status != moduleapi.StageStatusPending {
		t.Fatalf("stages after non-final receipt = %#v err=%v", stages, err)
	}
	logs, err := repository.ListLogs(context.Background(), taskID, 0, 10)
	if err != nil || len(logs) != 1 || logs[0].StageID == nil || *logs[0].StageID != stageID {
		t.Fatalf("external execution logs = %#v err=%v", logs, err)
	}
}

func TestExternalExecutionReceiptReplayAndFenceConflict(t *testing.T) {
	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	receipt := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeSuccess, "")
	first, err := runtime.SettleExternalExecution(context.Background(), receipt)
	if err != nil || first.Idempotent {
		t.Fatalf("first settlement = %#v err=%v", first, err)
	}
	second, err := runtime.SettleExternalExecution(context.Background(), receipt)
	if err != nil || !second.Idempotent {
		t.Fatalf("replayed settlement = %#v err=%v", second, err)
	}
	conflict := receipt
	conflict.IntegritySHA256 = strings.Repeat("b", 64)
	if _, err := runtime.SettleExternalExecution(context.Background(), conflict); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("conflicting receipt error = %v", err)
	}
	wrongFence := receipt
	wrongFence.Handle.FenceToken = strings.Repeat("f", 64)
	if _, err := runtime.SettleExternalExecution(context.Background(), wrongFence); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("wrong fence error = %v", err)
	}
}

func TestExternalExecutionRejectsUnstableFailureCode(t *testing.T) {
	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	receipt := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeFailed, "connect unix:///var/run/docker.sock")
	if _, err := runtime.SettleExternalExecution(context.Background(), receipt); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("unsafe failure code error = %v", err)
	}
}

func TestExternalExecutionSettlementProjectsFailureDiagnostics(t *testing.T) {
	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	receipt := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeFailed, "provider_operation_failed")
	receipt.FailureStage = moduleapi.ExecutionStageComposeLoad
	receipt.FailureClass = moduleapi.ExecutionFailureClassInfrastructure
	receipt.DiagnosticSummary = "yaml: line 3: could not find expected ':'"
	settlement, err := runtime.SettleExternalExecution(context.Background(), receipt)
	if err != nil || settlement.Status != moduleapi.TaskStatusFailed {
		t.Fatalf("failed settlement = %#v err=%v", settlement, err)
	}
	view, err := runtime.GetTask(context.Background(), lease.TaskID)
	if err != nil {
		t.Fatalf("load task view: %v", err)
	}
	if view.FailureCode == nil || *view.FailureCode != "provider_operation_failed" || view.FailureStage == nil || *view.FailureStage != moduleapi.ExecutionStageComposeLoad {
		t.Fatalf("task failure projection = code:%v stage:%v", view.FailureCode, view.FailureStage)
	}
	if view.FailureClass == nil || *view.FailureClass != moduleapi.ExecutionFailureClassInfrastructure || view.FailureMessage == nil || *view.FailureMessage != receipt.DiagnosticSummary {
		t.Fatalf("task failure classification = class:%v summary:%v", view.FailureClass, view.FailureMessage)
	}
	assertExternalStageFailureProjection(t, runtime, lease.TaskID)
}

func assertExternalStageFailureProjection(t *testing.T, runtime *Runtime, taskID uint64) {
	t.Helper()
	stages, err := runtime.ListTaskStages(context.Background(), taskID)
	if err != nil || len(stages) != 1 {
		t.Fatalf("stage views = %#v err=%v", stages, err)
	}
	if stages[0].FailureStage == nil || *stages[0].FailureStage != moduleapi.ExecutionStageComposeLoad || stages[0].FailureClass == nil || *stages[0].FailureClass != moduleapi.ExecutionFailureClassInfrastructure {
		t.Fatalf("stage failure projection = %#v", stages[0])
	}
}

func TestExternalExecutionSettlementRejectsInvalidDiagnostics(t *testing.T) {
	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	receipt := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeFailed, "provider_operation_failed")
	receipt.FailureStage = moduleapi.ExecutionStageComposeLoad
	receipt.FailureClass = moduleapi.ExecutionFailureClassInfrastructure

	replay := receipt
	replay.DiagnosticSummary = strings.Repeat("长", moduleapi.ExecutionDiagnosticSummaryMaxRunes+1)
	if _, err := runtime.SettleExternalExecution(context.Background(), replay); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("oversized diagnostic summary error = %v", err)
	}
	multiline := receipt
	multiline.DiagnosticSummary = "first\nsecond"
	if _, err := runtime.SettleExternalExecution(context.Background(), multiline); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("multiline diagnostic summary error = %v", err)
	}
	success := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeSuccess, "")
	success.FailureStage = moduleapi.ExecutionStageComposeLoad
	success.FailureClass = moduleapi.ExecutionFailureClassInfrastructure
	if _, err := runtime.SettleExternalExecution(context.Background(), success); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("success receipt with failure attribution error = %v", err)
	}
}

func TestInspectExternalExecutionValidatesFenceWithoutRenewing(t *testing.T) {
	runtime, repository, lease := claimedExternalExecutionTask(t, 1)
	before, _, err := repository.GetExternalExecutionLease(context.Background(), lease.ID)
	if err != nil {
		t.Fatal(err)
	}
	inspected, err := runtime.InspectExternalExecution(context.Background(), externalExecutionHandle(lease))
	if err != nil || inspected.Capability != lease.Capability || inspected.CapabilityVersion != lease.CapabilityVersion {
		t.Fatalf("inspected lease = %#v err=%v", inspected, err)
	}
	after, _, err := repository.GetExternalExecutionLease(context.Background(), lease.ID)
	if err != nil || !after.LeaseExpiresAt.Equal(before.LeaseExpiresAt) {
		t.Fatalf("inspection changed lease expiry: before=%s after=%s err=%v", before.LeaseExpiresAt, after.LeaseExpiresAt, err)
	}
	wrongFence := externalExecutionHandle(lease)
	wrongFence.FenceToken = strings.Repeat("f", 64)
	if _, err := runtime.InspectExternalExecution(context.Background(), wrongFence); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("wrong fence inspection error = %v", err)
	}
}

// 代理中断后租约整体过期：迟到回执必须仍可结算，并以可识别的非身份拒绝收场。
// 回执路由曾把过期租约一律按身份失效（401）回应，代理因此清空内存态并永久停止领取。
func TestExpiredExternalExecutionLeaseSettlesLateReceipt(t *testing.T) {
	runtime, repository, lease := shortLivedExternalExecutionLease(t)
	receipt := testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeNeedsAttention, "agent_execution_interrupted")
	settlement, err := runtime.SettleExternalExecution(context.Background(), receipt)
	if err != nil || settlement.Status != moduleapi.TaskStatusNeedsAttention {
		t.Fatalf("late interrupted receipt = %#v err=%v", settlement, err)
	}
	// 同一回执的重放（代理未收到上一次的 200）必须幂等返回，而不是被拒绝。
	replay, err := runtime.SettleExternalExecution(context.Background(), receipt)
	if err != nil || !replay.Idempotent {
		t.Fatalf("late interrupted receipt replay = %#v err=%v", replay, err)
	}
	stored, _, err := repository.GetExternalExecutionLease(context.Background(), lease.ID)
	if err != nil || stored.State != moduleapi.ExternalExecutionLeaseStateSettled {
		t.Fatalf("expired lease after late receipt = %#v err=%v", stored, err)
	}
}

func TestExternalExecutionRefusalsStayRecognizableWithoutIdentityFailure(t *testing.T) {
	runtime, _, lease := shortLivedExternalExecutionLease(t)
	// 过期租约仍读得出归属与 capability：迟到回执的路由据此完成与存活租约相同的校验。
	view, err := runtime.ReadExternalExecutionLease(context.Background(), externalExecutionHandle(lease))
	if err != nil || view.RuntimeTargetID != lease.RuntimeTargetID || view.Capability != lease.Capability || view.CapabilityVersion != lease.CapabilityVersion {
		t.Fatalf("expired lease view = %#v err=%v", view, err)
	}
	// 存活检查对同一租约保持状态冲突语义。
	if _, err := runtime.InspectExternalExecution(context.Background(), externalExecutionHandle(lease)); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("expired lease inspection error = %v", err)
	}
	// fence 失配与服务器已不存在的租约是确定性的非身份拒绝，供回执路由回应 409/404。
	success := moduleapi.ExternalExecutionReceipt{Outcome: moduleapi.ExternalReceiptOutcomeSuccess, IntegritySHA256: strings.Repeat("c", 64)}
	success.Handle = externalExecutionHandle(lease)
	success.Handle.FenceToken = strings.Repeat("f", 64)
	if _, err := runtime.ReadExternalExecutionLease(context.Background(), success.Handle); !errors.Is(err, moduleapi.ErrExternalExecutionLeaseClosed) || !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("foreign fence read error = %v", err)
	}
	if _, err := runtime.SettleExternalExecution(context.Background(), success); !errors.Is(err, moduleapi.ErrExternalExecutionLeaseClosed) || !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("foreign fence settlement error = %v", err)
	}
	success.Handle = moduleapi.ExternalExecutionLeaseHandle{LeaseID: strings.Repeat("a", 64), FenceToken: lease.FenceToken}
	if _, err := runtime.ReadExternalExecutionLease(context.Background(), success.Handle); !errors.Is(err, moduleapi.ErrExternalExecutionNotFound) {
		t.Fatalf("missing lease read error = %v", err)
	}
	if _, err := runtime.SettleExternalExecution(context.Background(), success); !errors.Is(err, moduleapi.ErrExternalExecutionNotFound) {
		t.Fatalf("missing lease settlement error = %v", err)
	}
}

// shortLivedExternalExecutionLease 提交并领取一个租约很快到期的外部执行任务，并等到租约到期。
// 服务器尚未收敛时阶段仍为 running，供迟到回执回归使用。
func shortLivedExternalExecutionLease(t *testing.T) (*Runtime, *taskstore.SQLRepository, moduleapi.ExternalExecutionLease) {
	t.Helper()
	runtime, repository := newRuntimeForTest(t)
	input := testSubmitInput(1, 1)
	input.Plan.Stages[0].RecoveryPolicy = moduleapi.StageRecoveryManualReconcile
	input.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation("operation-stage-1")
	input.Plan.Stages[0].ExternalExecution.LeaseTTL = 5 * time.Millisecond
	if _, err := runtime.Submit(context.Background(), input); err != nil {
		t.Fatalf("submit short-lease external execution task: %v", err)
	}
	lease := claimTestExternalExecution(t, runtime)
	deadline := time.Now().Add(5 * time.Second)
	for {
		// 租约到期后存活检查开始返回状态冲突。
		_, err := runtime.InspectExternalExecution(context.Background(), externalExecutionHandle(lease))
		if errors.Is(err, taskstore.ErrStateConflict) {
			return runtime, repository, lease
		}
		if time.Now().After(deadline) {
			t.Fatalf("short-lease external execution lease did not expire: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestExternalExecutionRenewalObservesCancellationAndStopsRemainingStages(t *testing.T) {
	runtime, repository, lease := claimedExternalExecutionTask(t, 2)
	if err := runtime.Cancel(context.Background(), lease.TaskID); err != nil {
		t.Fatalf("request external execution cancellation: %v", err)
	}
	renewed, err := runtime.RenewExternalExecution(context.Background(), externalExecutionHandle(lease))
	if err != nil || !renewed.CancellationRequested {
		t.Fatalf("renewed lease = %#v err=%v", renewed, err)
	}
	persisted, cancelRequested, err := repository.GetExternalExecutionLease(context.Background(), lease.ID)
	if err != nil || !cancelRequested || persisted.CancelObservedAt == nil {
		t.Fatalf("persisted cancellation observation = %#v requested=%t err=%v", persisted, cancelRequested, err)
	}
	settlement, err := runtime.SettleExternalExecution(context.Background(), testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeSuccess, ""))
	if err != nil || settlement.Status != moduleapi.TaskStatusCancelled {
		t.Fatalf("cancelled settlement = %#v err=%v", settlement, err)
	}
	stages, err := repository.ListStages(context.Background(), lease.TaskID)
	if err != nil || len(stages) != 2 || stages[0].Status != moduleapi.StageStatusSuccess || stages[1].Status != moduleapi.StageStatusCancelled {
		t.Fatalf("cancelled stages = %#v err=%v", stages, err)
	}
}

func TestExternalExecutionLeaseSurvivesRestartUntilExpiry(t *testing.T) {
	runtime, repository, lease := claimedExternalExecutionTask(t, 1)
	if count, err := repository.RecoverInterruptedStages(context.Background(), time.Now().UTC()); err != nil || count != 0 {
		t.Fatalf("recover with active lease = count:%d err:%v", count, err)
	}
	stages, err := repository.ListStages(context.Background(), lease.TaskID)
	if err != nil || len(stages) != 1 || stages[0].Status != moduleapi.StageStatusRunning {
		t.Fatalf("active leased stage = %#v err=%v", stages, err)
	}
	if count, err := repository.ExpireExternalExecutionLeases(context.Background(), lease.AbsoluteDeadlineAt.Add(time.Second), 10); err != nil || count != 1 {
		t.Fatalf("expire external lease = count:%d err:%v", count, err)
	}
	if task := mustTask(t, repository, lease.TaskID); task.Status != moduleapi.TaskStatusNeedsAttention {
		t.Fatalf("task after lease expiry = %#v", task)
	}
	stages, err = repository.ListStages(context.Background(), lease.TaskID)
	if err != nil || stages[0].Status != moduleapi.StageStatusUnknown || stages[0].FailureCode == nil || *stages[0].FailureCode != "external_execution_lease_expired" {
		t.Fatalf("expired leased stage = %#v err=%v", stages, err)
	}
	late, err := runtime.SettleExternalExecution(context.Background(), testExternalExecutionReceipt(lease, moduleapi.ExternalReceiptOutcomeSuccess, ""))
	if err != nil || late.Status != moduleapi.TaskStatusSuccess {
		t.Fatalf("late fenced receipt = %#v err=%v", late, err)
	}
}

func TestExternalExecutionRetryClearsFailureDiagnostics(t *testing.T) {
	runtime, repository, first := failedExternalExecutionTaskWithDiagnostics(t)
	if err := runtime.RetryStage(context.Background(), first.TaskID, first.StageID); err != nil {
		t.Fatalf("retry failed external stage: %v", err)
	}
	task := mustTask(t, repository, first.TaskID)
	if task.Status != moduleapi.TaskStatusRunning || task.FailureCode != nil || task.FailureMessage != nil || task.FailureStage != nil || task.FailureClass != nil {
		t.Fatalf("task after retry = %#v", task)
	}
	stages, err := repository.ListStages(context.Background(), first.TaskID)
	if err != nil || len(stages) != 1 {
		t.Fatalf("stages after retry = %#v err=%v", stages, err)
	}
	stage := stages[0]
	if stage.Status != moduleapi.StageStatusPending || stage.FailureCode != nil || stage.FailureMessage != nil || stage.FailureStage != nil || stage.FailureClass != nil {
		t.Fatalf("pending stage after retry = %#v", stage)
	}
}

func TestExternalExecutionRetryCreatesFreshFencedAttempt(t *testing.T) {
	runtime, _, first := failedExternalExecutionTaskWithDiagnostics(t)
	if err := runtime.RetryStage(context.Background(), first.TaskID, first.StageID); err != nil {
		t.Fatalf("retry failed external stage: %v", err)
	}
	second := claimTestExternalExecution(t, runtime)
	if second.ID == first.ID || second.Attempt != first.Attempt+1 {
		t.Fatalf("retried external lease = first:%#v second:%#v", first, second)
	}
	if settlement, err := runtime.SettleExternalExecution(context.Background(), testExternalExecutionReceipt(second, moduleapi.ExternalReceiptOutcomeSuccess, "")); err != nil || settlement.Status != moduleapi.TaskStatusSuccess {
		t.Fatalf("settle retried stage = %#v err=%v", settlement, err)
	}
}

// failedExternalExecutionTaskWithDiagnostics 构造一个携带完整诊断事实的已失败外部执行任务。
func failedExternalExecutionTaskWithDiagnostics(t *testing.T) (*Runtime, *taskstore.SQLRepository, moduleapi.ExternalExecutionLease) {
	t.Helper()
	runtime, repository, first := claimedExternalExecutionTaskWithAttempts(t, 1, 2)
	receipt := testExternalExecutionReceipt(first, moduleapi.ExternalReceiptOutcomeFailed, "provider_operation_failed")
	receipt.FailureStage = moduleapi.ExecutionStageComposeLoad
	receipt.FailureClass = moduleapi.ExecutionFailureClassInfrastructure
	receipt.DiagnosticSummary = "yaml: line 3: could not find expected ':'"
	if settlement, err := runtime.SettleExternalExecution(context.Background(), receipt); err != nil || settlement.Status != moduleapi.TaskStatusFailed {
		t.Fatalf("failed settlement = %#v err=%v", settlement, err)
	}
	return runtime, repository, first
}

func TestExternalExecutionRetryCreatesNewFencedAttempt(t *testing.T) {
	runtime, repository, first := claimedExternalExecutionTaskWithAttempts(t, 1, 2)
	if count, err := repository.ExpireExternalExecutionLeases(context.Background(), first.AbsoluteDeadlineAt.Add(time.Second), 10); err != nil || count != 1 {
		t.Fatalf("expire first external lease = count:%d err:%v", count, err)
	}
	if err := runtime.RetryStage(context.Background(), first.TaskID, first.StageID); err != nil {
		t.Fatalf("retry expired external stage: %v", err)
	}
	second := claimTestExternalExecution(t, runtime)
	if second.ID == first.ID || second.Attempt != first.Attempt+1 || second.OperationID != first.OperationID {
		t.Fatalf("retried external lease = first:%#v second:%#v", first, second)
	}
	settlement, err := runtime.SettleExternalExecution(context.Background(), testExternalExecutionReceipt(second, moduleapi.ExternalReceiptOutcomeSuccess, ""))
	if err != nil || settlement.Status != moduleapi.TaskStatusSuccess {
		t.Fatalf("settle retried external stage = %#v err=%v", settlement, err)
	}
}

func TestExternalExecutionClaimScansPastUnmatchedPage(t *testing.T) {
	runtime, _ := newRuntimeForTest(t)
	for index := 0; index < externalExecutionCandidateLimit; index++ {
		submitExternalExecutionForTarget(t, runtime, int64(1000+index), "unmatched-operation")
	}
	matchedTaskID := submitExternalExecutionForTarget(t, runtime, 42, "matched-operation")
	lease := claimTestExternalExecution(t, runtime)
	if lease.TaskID != matchedTaskID {
		t.Fatalf("claimed paged external execution task = %d, want %d", lease.TaskID, matchedTaskID)
	}
}

func TestExternalExecutionRejectsIncompleteExpectationAndOversizedLogs(t *testing.T) {
	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	if err := runtime.AppendExternalExecutionLogs(context.Background(), moduleapi.ExternalExecutionLogBatch{
		Handle: externalExecutionHandle(lease), Entries: []moduleapi.TaskLogEntry{{Stream: "stdout", Level: "info", Line: strings.Repeat("x", externalExecutionLogLineMaxRunes+1)}},
	}); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("oversized log error = %v", err)
	}
	if err := runtime.AppendExternalExecutionLogs(context.Background(), moduleapi.ExternalExecutionLogBatch{
		Handle: externalExecutionHandle(lease), Entries: []moduleapi.TaskLogEntry{{Stream: "system", Level: "error", Line: "connect unix:///var/run/docker.sock"}},
	}); !errors.Is(err, taskstore.ErrInvalidInput) {
		t.Fatalf("unapproved provider log error = %v", err)
	}
	input := testSubmitInput(1, 1)
	input.Plan.Stages[0].ExternalExecution = &moduleapi.ExternalExecutionExpectation{RuntimeTargetID: 1}
	if _, err := runtime.Submit(context.Background(), input); err == nil {
		t.Fatal("incomplete external execution expectation was accepted")
	}
	duplicate := testSubmitInput(2, 1)
	duplicate.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation("duplicate-operation")
	duplicate.Plan.Stages[1].ExternalExecution = testExternalExecutionExpectation("duplicate-operation")
	if _, err := runtime.Submit(context.Background(), duplicate); err == nil {
		t.Fatal("duplicate external operation identity was accepted")
	}
}

func TestExternalExecutionBindsCapabilityVersionAndResolvesTransientMaterial(t *testing.T) {
	runtime, _ := newRuntimeForTest(t)
	input := testSubmitInput(1, 1)
	input.Plan.Stages[0].RecoveryPolicy = moduleapi.StageRecoveryManualReconcile
	input.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation("version-bound")
	if _, err := runtime.Submit(context.Background(), input); err != nil {
		t.Fatalf("submit version-bound task: %v", err)
	}
	if _, err := runtime.ClaimExternalExecution(context.Background(), moduleapi.ExternalExecutionClaimRequest{
		RuntimeTargetID: 42, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v2",
	}); !errors.Is(err, moduleapi.ErrExternalExecutionNotFound) {
		t.Fatalf("mismatched capability version error = %v", err)
	}

	runtime, _, lease := claimedExternalExecutionTask(t, 1)
	resolver := &recordingExternalMaterialResolver{}
	if err := runtime.RegisterExternalExecutionMaterialResolver(resolver); err != nil {
		t.Fatalf("register material resolver: %v", err)
	}
	material, err := runtime.ResolveExternalExecutionMaterial(context.Background(), externalExecutionHandle(lease))
	if err != nil {
		t.Fatalf("resolve material: %v", err)
	}
	if material.Protocol != "application-compose-material/v1" || string(material.Payload) != `{"workspace":"transient"}` {
		t.Fatalf("material = %#v", material)
	}
	if resolver.request.TaskID != lease.TaskID || resolver.request.StageID != lease.StageID || resolver.request.Attempt != lease.Attempt {
		t.Fatalf("resolver request = %#v", resolver.request)
	}
	stale := externalExecutionHandle(lease)
	stale.FenceToken = "stale"
	if _, err := runtime.ResolveExternalExecutionMaterial(context.Background(), stale); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("stale material error = %v", err)
	}
}

func TestExternalExecutionForwardsFencedResultWithoutPersistingPayload(t *testing.T) {
	runtime, repository, lease := claimedExternalExecutionTask(t, 1)
	recorder := &recordingExternalResultRecorder{}
	if err := runtime.RegisterExternalExecutionResultRecorder(recorder); err != nil {
		t.Fatalf("register result recorder: %v", err)
	}
	result := moduleapi.ExternalExecutionResult{Handle: externalExecutionHandle(lease), Protocol: "build-execution-result/v1", Payload: []byte(`{"digest":"sha256:result"}`)}
	if err := runtime.RecordExternalExecutionResult(context.Background(), result); err != nil {
		t.Fatalf("record external result: %v", err)
	}
	if err := runtime.RecordExternalExecutionResult(context.Background(), result); err != nil {
		t.Fatalf("replay identical external result: %v", err)
	}
	conflict := result
	conflict.Payload = []byte(`{"digest":"sha256:different"}`)
	if err := runtime.RecordExternalExecutionResult(context.Background(), conflict); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("conflicting result replay error = %v", err)
	}
	if recorder.request.TaskID != lease.TaskID || recorder.request.StageID != lease.StageID || recorder.request.Attempt != lease.Attempt || recorder.request.RuntimeTargetID != lease.RuntimeTargetID || recorder.request.OperationID != lease.OperationID || string(recorder.request.Result) != string(result.Payload) {
		t.Fatalf("result request = %#v", recorder.request)
	}
	if recorder.count != 2 {
		t.Fatalf("result recorder count = %d, want exact replay only", recorder.count)
	}
	task := mustTask(t, repository, lease.TaskID)
	if strings.Contains(string(task.State), "sha256:result") || strings.Contains(string(task.Plan), "sha256:result") {
		t.Fatalf("Task persisted transient result: state=%s plan=%s", task.State, task.Plan)
	}
	stale := result
	stale.Handle.FenceToken = "stale"
	if err := runtime.RecordExternalExecutionResult(context.Background(), stale); !errors.Is(err, taskstore.ErrStateConflict) {
		t.Fatalf("stale result error = %v", err)
	}
}

type recordingExternalMaterialResolver struct {
	request moduleapi.ExternalExecutionMaterialRequest
}

type recordingExternalResultRecorder struct {
	request moduleapi.ExternalExecutionResultRequest
	count   int
}

func (*recordingExternalResultRecorder) Type() moduleapi.StageExecutorType { return "test.executor" }

func (r *recordingExternalResultRecorder) RecordExternalExecutionResult(_ context.Context, request moduleapi.ExternalExecutionResultRequest) error {
	r.request = request
	r.count++
	return nil
}

func (*recordingExternalMaterialResolver) Type() moduleapi.StageExecutorType { return "test.executor" }

func (r *recordingExternalMaterialResolver) ResolveExternalExecutionMaterial(_ context.Context, request moduleapi.ExternalExecutionMaterialRequest) (moduleapi.ExternalExecutionMaterial, error) {
	r.request = request
	return moduleapi.ExternalExecutionMaterial{Protocol: "application-compose-material/v1", Payload: []byte(`{"workspace":"transient"}`)}, nil
}

func claimedExternalExecutionTask(t *testing.T, stageCount int) (*Runtime, *taskstore.SQLRepository, moduleapi.ExternalExecutionLease) {
	return claimedExternalExecutionTaskWithAttempts(t, stageCount, 1)
}

func claimedExternalExecutionTaskWithAttempts(t *testing.T, stageCount int, attempts int) (*Runtime, *taskstore.SQLRepository, moduleapi.ExternalExecutionLease) {
	t.Helper()
	runtime, repository := newRuntimeForTest(t)
	if stageCount > 1 {
		if err := runtime.RegisterStageExecutor(&recordingExecutor{}); err != nil {
			t.Fatalf("register remaining executor: %v", err)
		}
	}
	input := testSubmitInput(stageCount, attempts)
	input.Plan.Stages[0].RecoveryPolicy = moduleapi.StageRecoveryManualReconcile
	input.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation("operation-stage-1")
	if _, err := runtime.Submit(context.Background(), input); err != nil {
		t.Fatalf("submit external execution task: %v", err)
	}
	return runtime, repository, claimTestExternalExecution(t, runtime)
}

func submitExternalExecutionForTarget(t *testing.T, runtime *Runtime, runtimeTargetID int64, operationID string) uint64 {
	t.Helper()
	input := testSubmitInput(1, 1)
	input.Plan.Stages[0].RecoveryPolicy = moduleapi.StageRecoveryManualReconcile
	input.Plan.Stages[0].ExternalExecution = testExternalExecutionExpectation(operationID)
	input.Plan.Stages[0].ExternalExecution.RuntimeTargetID = runtimeTargetID
	receipt, err := runtime.Submit(context.Background(), input)
	if err != nil {
		t.Fatalf("submit external execution for target %d: %v", runtimeTargetID, err)
	}
	return receipt.TaskID
}

func claimTestExternalExecution(t *testing.T, runtime *Runtime) moduleapi.ExternalExecutionLease {
	t.Helper()
	lease, err := runtime.ClaimExternalExecution(context.Background(), moduleapi.ExternalExecutionClaimRequest{
		RuntimeTargetID: 42, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1",
	})
	if err != nil {
		t.Fatalf("claim external execution: %v", err)
	}
	return lease
}

func testExternalExecutionExpectation(operationID string) *moduleapi.ExternalExecutionExpectation {
	digest := sha256.Sum256([]byte(`null`))
	return &moduleapi.ExternalExecutionExpectation{
		RuntimeTargetID: 42, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1", Protocol: "runtime-agent/v1",
		OperationID: operationID, PayloadSHA256: hex.EncodeToString(digest[:]), LeaseTTL: time.Minute, AbsoluteDeadline: 10 * time.Minute,
	}
}

func externalExecutionHandle(lease moduleapi.ExternalExecutionLease) moduleapi.ExternalExecutionLeaseHandle {
	return moduleapi.ExternalExecutionLeaseHandle{LeaseID: lease.ID, FenceToken: lease.FenceToken}
}

func testExternalExecutionReceipt(lease moduleapi.ExternalExecutionLease, outcome moduleapi.ExternalReceiptOutcome, failureCode string) moduleapi.ExternalExecutionReceipt {
	return moduleapi.ExternalExecutionReceipt{Handle: externalExecutionHandle(lease), Outcome: outcome, FailureCode: failureCode, IntegritySHA256: strings.Repeat("c", 64)}
}
