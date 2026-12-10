package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"graft/server/internal/contract/errorcode"
	messagecontract "graft/server/internal/contract/message"
	"graft/server/internal/moduleapi"
)

type recordingRuntimeAgentGateway struct {
	claimed   moduleapi.ExternalExecutionClaimRequest
	renewed   moduleapi.ExternalExecutionLeaseHandle
	logs      moduleapi.ExternalExecutionLogBatch
	receipt   moduleapi.ExternalExecutionReceipt
	result    moduleapi.ExternalExecutionResult
	lease     moduleapi.ExternalExecutionLease
	claims    int
	misses    int
	inspects  int
	materials int
}

func (g *recordingRuntimeAgentGateway) ClaimExternalExecution(_ context.Context, request moduleapi.ExternalExecutionClaimRequest) (moduleapi.ExternalExecutionLease, error) {
	g.claimed = request
	g.claims++
	if g.claims <= g.misses {
		return moduleapi.ExternalExecutionLease{}, moduleapi.ErrExternalExecutionNotFound
	}
	return g.lease, nil
}
func (g *recordingRuntimeAgentGateway) InspectExternalExecution(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	g.inspects++
	return g.lease, nil
}
func (g *recordingRuntimeAgentGateway) ReadExternalExecutionLease(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	return g.lease, nil
}
func (g *recordingRuntimeAgentGateway) RenewExternalExecution(_ context.Context, handle moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	g.renewed = handle
	return g.lease, nil
}
func (g *recordingRuntimeAgentGateway) ResolveExternalExecutionMaterial(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionMaterial, error) {
	g.materials++
	return moduleapi.ExternalExecutionMaterial{Protocol: "test/v1", Payload: []byte(`{}`)}, nil
}
func (g *recordingRuntimeAgentGateway) RecordExternalExecutionResult(_ context.Context, result moduleapi.ExternalExecutionResult) error {
	g.result = result
	return nil
}
func (g *recordingRuntimeAgentGateway) AppendExternalExecutionLogs(_ context.Context, batch moduleapi.ExternalExecutionLogBatch) error {
	g.logs = batch
	return nil
}
func (g *recordingRuntimeAgentGateway) SettleExternalExecution(_ context.Context, receipt moduleapi.ExternalExecutionReceipt) (moduleapi.ExternalReceiptSettlement, error) {
	g.receipt = receipt
	return moduleapi.ExternalReceiptSettlement{TaskID: g.lease.TaskID, StageID: g.lease.StageID, Status: moduleapi.TaskStatusRunning}, nil
}
func (g *recordingRuntimeAgentGateway) ExpireExternalExecutions(context.Context, int) (int, error) {
	return 0, nil
}

type recordingAgentBindingReader struct {
	binding moduleapi.RuntimeTargetAgentBinding
}

func (r recordingAgentBindingReader) ReadAgentBinding(context.Context, int64, string) (moduleapi.RuntimeTargetAgentBinding, error) {
	return r.binding, nil
}

func TestConfigureExecutionRoutesRejectsCapabilityOutsideBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gateway := &recordingRuntimeAgentGateway{}
	server := newExecutionAgentTestServer()
	if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "runtime/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, agentExecutionClaimPath, strings.NewReader(`{"provider_id":"docker","capability":"build_execution","capability_version":"runtime/v1"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("claim status=%d", recorder.Code)
	}
}

func TestConfigureExecutionRoutesRejectsCapabilityVersionMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gateway := &recordingRuntimeAgentGateway{}
	server := newExecutionAgentTestServer()
	binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
	if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, agentExecutionClaimPath, strings.NewReader(`{"provider_id":"docker","capability":"compose_execution","capability_version":"docker/v2"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || gateway.claims != 0 {
		t.Fatalf("claim status=%d claims=%d", recorder.Code, gateway.claims)
	}
}

func TestConfigureExecutionRoutesRejectsRetiredCertificateGeneration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gateway := &recordingRuntimeAgentGateway{}
	identity := AgentMTLSIdentity{AgentIdentity: moduleapi.AgentIdentity{IdentityID: "identity-7", TargetID: 7, AgentID: "agent-7", Generation: 1, CertificateSerial: "serial-old", PublicKeyFingerprint: "fingerprint-old"}}
	server := newExecutionAgentTestServerWithIdentity(identity)
	binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", TargetID: 7, AgentID: "agent-7", Generation: 2, ExpiresAt: time.Now().Add(time.Hour), CertificateSerial: "serial-new", PublicKeyFingerprint: "fingerprint-new", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
	if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, agentExecutionClaimPath, strings.NewReader(`{"provider_id":"docker","capability":"compose_execution","capability_version":"docker/v1"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized || gateway.claims != 0 {
		t.Fatalf("claim status=%d claims=%d", recorder.Code, gateway.claims)
	}
	renewRequest := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-old/renew", strings.NewReader(`{"fence_token":"fence-old"}`))
	renewRequest.Header.Set("Content-Type", "application/json")
	renewRecorder := httptest.NewRecorder()
	server.engine.ServeHTTP(renewRecorder, renewRequest)
	if renewRecorder.Code != http.StatusUnauthorized || gateway.renewed.LeaseID != "" {
		t.Fatalf("renew status=%d handle=%#v", renewRecorder.Code, gateway.renewed)
	}
}

func TestExecutionRoutesRejectLeaseCapabilityRemovedFromCurrentGeneration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()
	for _, test := range []struct {
		name, suffix, body string
	}{
		{name: "renew", suffix: "/renew", body: `{"fence_token":"fence-build"}`},
		{name: "material", suffix: "/material", body: `{"fence_token":"fence-build"}`},
		{name: "result", suffix: "/results", body: `{"fence_token":"fence-build","protocol":"build-execution-result/v1","payload":{}}`},
		{name: "logs", suffix: "/logs", body: `{"fence_token":"fence-build","entries":[{"stream":"system","level":"info","line":"provider operation started"}]}`},
		{name: "receipt", suffix: "/receipts", body: `{"fence_token":"fence-build","outcome":"success","integrity_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := &recordingRuntimeAgentGateway{lease: moduleapi.ExternalExecutionLease{
				ID: "lease-build", RuntimeTargetID: 7, ProviderID: "docker", Capability: "oci-build",
				CapabilityVersion: "docker/v1", LeaseExpiresAt: now.Add(time.Minute), AbsoluteDeadlineAt: now.Add(time.Hour),
			}}
			server := newExecutionAgentTestServer()
			binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"container_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
			if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-build"+test.suffix, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			server.engine.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized || gateway.renewed.LeaseID != "" || gateway.materials != 0 || gateway.result.Handle.LeaseID != "" || gateway.logs.Handle.LeaseID != "" || gateway.receipt.Handle.LeaseID != "" {
				t.Fatalf("status=%d gateway=%#v", recorder.Code, gateway)
			}
		})
	}
}

func TestExecutionRoutesForwardFencedLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()
	gateway := &recordingRuntimeAgentGateway{lease: moduleapi.ExternalExecutionLease{ID: "lease-1", TaskID: 11, StageID: 12, RuntimeTargetID: 7, ProviderID: "docker", Capability: "compose_execution", FenceToken: "fence-1", CapabilityVersion: "runtime/v1", LeaseTTL: time.Minute, LeaseExpiresAt: now.Add(time.Minute), AbsoluteDeadlineAt: now.Add(time.Hour)}}
	server := newExecutionAgentTestServer()
	bindings := recordingAgentBindingReader{binding: moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "runtime/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}}
	if err := server.ConfigureExecutionRoutes(gateway, bindings); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, agentExecutionClaimPath, strings.NewReader(`{"provider_id":"docker","capability":"compose_execution","capability_version":"runtime/v1"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || gateway.claimed.Capability != "compose_execution" || gateway.claimed.CapabilityVersion != "runtime/v1" || gateway.claimed.RuntimeTargetID != 7 {
		t.Fatalf("claim status=%d request=%#v", recorder.Code, gateway.claimed)
	}
	materialRequest := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-1/material", strings.NewReader(`{"fence_token":"fence-1"}`))
	materialRequest.Header.Set("Content-Type", "application/json")
	materialRecorder := httptest.NewRecorder()
	server.engine.ServeHTTP(materialRecorder, materialRequest)
	if materialRecorder.Code != http.StatusOK || !strings.Contains(materialRecorder.Body.String(), `"protocol":"test/v1"`) {
		t.Fatalf("material status=%d body=%s", materialRecorder.Code, materialRecorder.Body.String())
	}
	resultRequest := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-1/results", strings.NewReader(`{"fence_token":"fence-1","protocol":"build-execution-result/v1","payload":{"digest":"sha256:result"}}`))
	resultRequest.Header.Set("Content-Type", "application/json")
	resultRecorder := httptest.NewRecorder()
	server.engine.ServeHTTP(resultRecorder, resultRequest)
	if resultRecorder.Code != http.StatusNoContent || gateway.result.Protocol != "build-execution-result/v1" || string(gateway.result.Payload) != `{"digest":"sha256:result"}` {
		t.Fatalf("result status=%d forwarded=%#v", resultRecorder.Code, gateway.result)
	}
}

func TestLongPollAgentExecutionRetriesUntilWorkArrives(t *testing.T) {
	gateway := &recordingRuntimeAgentGateway{misses: 2, lease: moduleapi.ExternalExecutionLease{ID: "lease-delayed"}}
	lease, err := longPollAgentExecution(context.Background(), gateway, moduleapi.ExternalExecutionClaimRequest{RuntimeTargetID: 7, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "runtime/v1"}, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if lease.ID != "lease-delayed" || gateway.claims != 3 {
		t.Fatalf("lease=%#v claims=%d", lease, gateway.claims)
	}
}

type admissionRefusingGateway struct {
	recordingRuntimeAgentGateway
	err error
}

func (g *admissionRefusingGateway) ClaimExternalExecution(context.Context, moduleapi.ExternalExecutionClaimRequest) (moduleapi.ExternalExecutionLease, error) {
	return moduleapi.ExternalExecutionLease{}, g.err
}

func TestExecutionRoutesReturnServiceUnavailableWhenAdmissionRefusesClaim(t *testing.T) {
	// 执行准入的拒绝（所有权退化或失去）是预期的暂时拒绝：以 503 和专用业务码返回，
	// 不得落到 500 / common.internal_error（回归点：泛化的内部错误把可恢复的拒绝伪装成故障）。
	gin.SetMode(gin.TestMode)
	gateway := &admissionRefusingGateway{err: fmt.Errorf("%w: %s", moduleapi.ErrTaskExecutionUnavailable, "execution_admission_degraded")}
	server := newExecutionAgentTestServer()
	binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
	if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, agentExecutionClaimPath, strings.NewReader(`{"provider_id":"docker","capability":"compose_execution","capability_version":"docker/v1"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.engine.ServeHTTP(recorder, request)
	wantCode := `"code":"` + errorcode.FromMessageKey(messagecontract.CommonTaskExecutionUnavailable).String() + `"`
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), wantCode) {
		t.Fatalf("admission refusal status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

type receiptGateway struct {
	recordingRuntimeAgentGateway
	read      moduleapi.ExternalExecutionLease
	readErr   error
	settleErr error
}

func (g *receiptGateway) ReadExternalExecutionLease(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	return g.read, g.readErr
}

func (g *receiptGateway) SettleExternalExecution(_ context.Context, receipt moduleapi.ExternalExecutionReceipt) (moduleapi.ExternalReceiptSettlement, error) {
	if g.settleErr != nil {
		return moduleapi.ExternalReceiptSettlement{}, g.settleErr
	}
	g.receipt = receipt
	return moduleapi.ExternalReceiptSettlement{TaskID: 11, StageID: 12, Status: moduleapi.TaskStatusSuccess}, nil
}

// 回执路由对“租约已关闭”必须给出确定性的非身份拒绝：代理把 401/403 当作身份失效，
// 会清空内存态并永久停止领取（回归点：代理中断后租约过期，迟到回执被回以 401）。
// 归属与 capability 校验不因租约过期而放宽：被撤权的代理不能凭旧 fence 令牌继续结算。
func TestExecutionRoutesAnswerClosedLeaseReceiptsWithoutIdentityFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	closed := fmt.Errorf("%w: %w", moduleapi.ErrExternalExecutionLeaseClosed, errors.New("state conflict"))
	owned := moduleapi.ExternalExecutionLease{RuntimeTargetID: 7, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1"}
	for _, test := range []struct {
		name        string
		read        moduleapi.ExternalExecutionLease
		readErr     error
		settleErr   error
		wantStatus  int
		wantSettled bool
	}{
		{name: "closed lease settles", read: owned, wantStatus: http.StatusOK, wantSettled: true},
		{name: "closed lease superseded by server convergence", read: owned, settleErr: closed, wantStatus: http.StatusConflict},
		{name: "fence mismatch", readErr: closed, settleErr: closed, wantStatus: http.StatusConflict},
		{name: "unknown lease", readErr: moduleapi.ErrExternalExecutionNotFound, wantStatus: http.StatusNotFound},
		{name: "unknown lease reported by settlement", read: owned, settleErr: moduleapi.ErrExternalExecutionNotFound, wantStatus: http.StatusNotFound},
		{name: "lease owned by another target", read: moduleapi.ExternalExecutionLease{RuntimeTargetID: 8, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1"}, wantStatus: http.StatusUnauthorized},
		{name: "lease with a capability no longer allowed", read: moduleapi.ExternalExecutionLease{RuntimeTargetID: 7, ProviderID: "docker", Capability: "oci-build", CapabilityVersion: "docker/v1"}, wantStatus: http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := &receiptGateway{read: test.read, readErr: test.readErr, settleErr: test.settleErr}
			server := newExecutionAgentTestServer()
			binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
			if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-1/receipts", strings.NewReader(`{"fence_token":"fence-1","outcome":"success","integrity_sha256":"`+strings.Repeat("a", 64)+`"}`))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			server.engine.ServeHTTP(recorder, request)
			if settled := gateway.receipt.Handle.LeaseID == "lease-1"; recorder.Code != test.wantStatus || settled != test.wantSettled {
				t.Fatalf("receipt status=%d want=%d settled=%v body=%s", recorder.Code, test.wantStatus, settled, recorder.Body.String())
			}
		})
	}
}

type leaseRefusalGateway struct {
	recordingRuntimeAgentGateway
	read      moduleapi.ExternalExecutionLease
	readErr   error
	opErr     error
	renewedOp bool
	logsOp    bool
	matOp     bool
	resOp     bool
}

func (g *leaseRefusalGateway) ReadExternalExecutionLease(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	return g.read, g.readErr
}

func (g *leaseRefusalGateway) RenewExternalExecution(_ context.Context, handle moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionLease, error) {
	g.renewedOp = true
	if g.opErr != nil {
		return moduleapi.ExternalExecutionLease{}, g.opErr
	}
	g.renewed = handle
	return g.read, nil
}

func (g *leaseRefusalGateway) AppendExternalExecutionLogs(_ context.Context, batch moduleapi.ExternalExecutionLogBatch) error {
	g.logsOp = true
	if g.opErr != nil {
		return g.opErr
	}
	g.logs = batch
	return nil
}

func (g *leaseRefusalGateway) ResolveExternalExecutionMaterial(context.Context, moduleapi.ExternalExecutionLeaseHandle) (moduleapi.ExternalExecutionMaterial, error) {
	g.matOp = true
	if g.opErr != nil {
		return moduleapi.ExternalExecutionMaterial{}, g.opErr
	}
	return moduleapi.ExternalExecutionMaterial{Protocol: "test/v1", Payload: []byte(`{}`)}, nil
}

func (g *leaseRefusalGateway) RecordExternalExecutionResult(_ context.Context, result moduleapi.ExternalExecutionResult) error {
	g.resOp = true
	if g.opErr != nil {
		return g.opErr
	}
	g.result = result
	return nil
}

// TestExecutionRoutesAnswerClosedLeaseOperationsWithoutIdentityFailure 验证 renew/logs/material/results
// 对非存活租约返回确定性 409/404，而对错归属或被撤权 capability 仍返回 401。
func TestExecutionRoutesAnswerClosedLeaseOperationsWithoutIdentityFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	closed := fmt.Errorf("%w: %w", moduleapi.ErrExternalExecutionLeaseClosed, errors.New("state conflict"))
	owned := moduleapi.ExternalExecutionLease{ID: "lease-1", RuntimeTargetID: 7, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1", LeaseTTL: time.Minute, LeaseExpiresAt: time.Now().UTC().Add(time.Minute), AbsoluteDeadlineAt: time.Now().UTC().Add(time.Hour)}
	routes := []struct {
		name, suffix, body string
		okStatus           int
	}{
		{name: "renew", suffix: "/renew", body: `{"fence_token":"fence-1"}`, okStatus: http.StatusOK},
		{name: "logs", suffix: "/logs", body: `{"fence_token":"fence-1","entries":[{"stream":"system","level":"info","line":"ok"}]}`, okStatus: http.StatusNoContent},
		{name: "material", suffix: "/material", body: `{"fence_token":"fence-1"}`, okStatus: http.StatusOK},
		{name: "results", suffix: "/results", body: `{"fence_token":"fence-1","protocol":"build-execution-result/v1","payload":{}}`, okStatus: http.StatusNoContent},
	}
	cases := []struct {
		name       string
		read       moduleapi.ExternalExecutionLease
		readErr    error
		opErr      error
		wantStatus int
		useOK      bool
	}{
		{name: "live lease succeeds", read: owned, useOK: true},
		{name: "expired or closed lease returns 409", read: owned, opErr: closed, wantStatus: http.StatusConflict},
		{name: "fence mismatch returns 409", readErr: closed, opErr: closed, wantStatus: http.StatusConflict},
		{name: "missing lease returns 404", readErr: moduleapi.ErrExternalExecutionNotFound, wantStatus: http.StatusNotFound},
		{name: "missing lease from operation returns 404", read: owned, opErr: moduleapi.ErrExternalExecutionNotFound, wantStatus: http.StatusNotFound},
		{name: "wrong target returns 401", read: moduleapi.ExternalExecutionLease{RuntimeTargetID: 8, ProviderID: "docker", Capability: "compose_execution", CapabilityVersion: "docker/v1"}, wantStatus: http.StatusUnauthorized},
		{name: "disallowed capability returns 401", read: moduleapi.ExternalExecutionLease{RuntimeTargetID: 7, ProviderID: "docker", Capability: "oci-build", CapabilityVersion: "docker/v1"}, wantStatus: http.StatusUnauthorized},
	}
	for _, route := range routes {
		for _, tc := range cases {
			t.Run(route.name+"/"+tc.name, func(t *testing.T) {
				gateway := &leaseRefusalGateway{read: tc.read, readErr: tc.readErr, opErr: tc.opErr}
				server := newExecutionAgentTestServer()
				binding := moduleapi.RuntimeTargetAgentBinding{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", ExpiresAt: time.Now().Add(time.Hour), TargetID: 7, AgentID: "agent-7", ProviderID: "docker", Capabilities: []string{"compose_execution"}, CapabilityVersion: "docker/v1", Status: moduleapi.RuntimeTargetAgentStatusActive}
				if err := server.ConfigureExecutionRoutes(gateway, recordingAgentBindingReader{binding: binding}); err != nil {
					t.Fatal(err)
				}
				request := httptest.NewRequest(http.MethodPost, "/agent/v1/execution-leases/lease-1"+route.suffix, strings.NewReader(route.body))
				request.Header.Set("Content-Type", "application/json")
				recorder := httptest.NewRecorder()
				server.engine.ServeHTTP(recorder, request)
				want := tc.wantStatus
				if tc.useOK {
					want = route.okStatus
				}
				if recorder.Code != want {
					t.Fatalf("%s/%s status=%d want=%d body=%s", route.name, tc.name, recorder.Code, want, recorder.Body.String())
				}
			})
		}
	}
}

func newExecutionAgentTestServer() *AgentServer {
	return newExecutionAgentTestServerWithIdentity(AgentMTLSIdentity{AgentIdentity: moduleapi.AgentIdentity{IdentityID: "identity-7", Generation: 2, CertificateSerial: "serial-7", PublicKeyFingerprint: "fingerprint-7", TargetID: 7, AgentID: "agent-7"}})
}

func newExecutionAgentTestServerWithIdentity(identity AgentMTLSIdentity) *AgentServer {
	engine := gin.New()
	engine.Use(func(ctx *gin.Context) {
		ctx.Set(agentIdentityContextKey, identity)
		ctx.Next()
	})
	return &AgentServer{engine: engine}
}
