package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"graft/server/internal/apperror"
	"graft/server/internal/contract/errorcode"
	messagecontract "graft/server/internal/contract/message"
	"graft/server/internal/logger/logsafe"
	"graft/server/internal/moduleapi"
)

const (
	agentExecutionClaimPath              = "/agent/v1/execution-leases/claim"
	agentExecutionRenewPath              = "/agent/v1/execution-leases/:leaseID/renew"
	agentExecutionLogsPath               = "/agent/v1/execution-leases/:leaseID/logs"
	agentExecutionMaterialPath           = "/agent/v1/execution-leases/:leaseID/material"
	agentExecutionResultPath             = "/agent/v1/execution-leases/:leaseID/results"
	agentExecutionReceiptPath            = "/agent/v1/execution-leases/:leaseID/receipts"
	maxAgentExecutionRequestBytes  int64 = 1 << 20
	agentExecutionLongPollWindow         = 20 * time.Second
	agentExecutionLongPollInterval       = 500 * time.Millisecond
)

// ConfigureExecutionRoutes 将 Task Runtime 的外部执行 capability 接入 Agent 专用 listener。
// Runtime Target binding reader 将证书绑定到当前持久化身份，并限定其可领取的 capability。
func (s *AgentServer) ConfigureExecutionRoutes(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader) error {
	if s == nil || s.engine == nil {
		return errors.New("agent mTLS server is unavailable")
	}
	if gateway == nil || bindings == nil {
		return errors.New("agent execution gateway and binding reader are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		return errors.New("agent mTLS server is already running")
	}
	if s.executionRoutesConfigured {
		return errors.New("agent execution routes are already configured")
	}
	routes := s.engine.Group("", resolveAgentExecutionIdentity(bindings, s.logger))
	routes.POST(agentExecutionClaimPath, agentExecutionClaimHandler(gateway, bindings, s.logger))
	routes.POST(agentExecutionRenewPath, agentExecutionRenewHandler(gateway, bindings, s.logger))
	routes.POST(agentExecutionLogsPath, agentExecutionLogsHandler(gateway, bindings, s.logger))
	routes.POST(agentExecutionMaterialPath, agentExecutionMaterialHandler(gateway, bindings, s.logger))
	routes.POST(agentExecutionResultPath, agentExecutionResultHandler(gateway, bindings, s.logger))
	routes.POST(agentExecutionReceiptPath, agentExecutionReceiptHandler(gateway, bindings, s.logger))
	s.executionRoutesConfigured = true
	return nil
}

type agentExecutionClaimRequest struct {
	ProviderID        string `json:"provider_id"`
	Capability        string `json:"capability"`
	CapabilityVersion string `json:"capability_version"`
}

type agentExecutionLeaseResponse struct {
	ID                    string          `json:"lease_id"`
	TaskID                uint64          `json:"task_id"`
	StageID               uint64          `json:"stage_id"`
	Attempt               int             `json:"attempt"`
	ExecutorType          string          `json:"executor_type"`
	RuntimeTargetID       int64           `json:"runtime_target_id"`
	ProviderID            string          `json:"provider_id"`
	Capability            string          `json:"capability"`
	CapabilityVersion     string          `json:"capability_version"`
	Protocol              string          `json:"protocol"`
	OperationID           string          `json:"operation_id"`
	PayloadSHA256         string          `json:"payload_sha256"`
	Input                 json.RawMessage `json:"input"`
	FenceToken            string          `json:"fence_token"`
	State                 string          `json:"state"`
	LeaseTTLMS            int64           `json:"lease_ttl_ms"`
	LeaseExpiresAt        time.Time       `json:"lease_expires_at"`
	AbsoluteDeadlineAt    time.Time       `json:"absolute_deadline_at"`
	CancellationRequested bool            `json:"cancellation_requested"`
}

func agentExecutionClaimHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionClaimRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil || !agentCapabilityAllowed(ctx, bindings, identity, request.ProviderID, request.Capability, request.CapabilityVersion) {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		lease, err := longPollAgentExecution(ctx.Request.Context(), gateway, moduleapi.ExternalExecutionClaimRequest{RuntimeTargetID: identity.TargetID, ProviderID: strings.TrimSpace(request.ProviderID), Capability: strings.TrimSpace(request.Capability), CapabilityVersion: strings.TrimSpace(request.CapabilityVersion)}, func() bool {
			return agentCapabilityAllowed(ctx, bindings, identity, request.ProviderID, request.Capability, request.CapabilityVersion)
		})
		if errors.Is(err, errAgentExecutionIdentityRejected) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		if errors.Is(err, moduleapi.ErrTaskExecutionUnavailable) {
			// 执行准入的预期拒绝（所有权退化或失去）：503 让代理稍后重新领取，退化自愈后无需重启。
			abortAgentExecutionUnavailable(ctx, logger, err)
			return
		}
		if errors.Is(err, moduleapi.ErrExternalExecutionNotFound) {
			ctx.Status(http.StatusNoContent)
			return
		}
		if err != nil {
			abortAgentExecutionFailure(ctx, logger)
			return
		}
		ctx.JSON(http.StatusOK, marshalAgentExecutionLease(lease))
	}
}

func longPollAgentExecution(ctx context.Context, gateway moduleapi.RuntimeAgentExecutionGateway, request moduleapi.ExternalExecutionClaimRequest, authorized func() bool) (moduleapi.ExternalExecutionLease, error) {
	deadline := time.NewTimer(agentExecutionLongPollWindow)
	defer deadline.Stop()
	for {
		if !authorized() {
			return moduleapi.ExternalExecutionLease{}, errAgentExecutionIdentityRejected
		}
		lease, err := gateway.ClaimExternalExecution(ctx, request)
		if !errors.Is(err, moduleapi.ErrExternalExecutionNotFound) {
			return lease, err
		}
		poll := time.NewTimer(agentExecutionLongPollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return moduleapi.ExternalExecutionLease{}, ctx.Err()
		case <-deadline.C:
			poll.Stop()
			return moduleapi.ExternalExecutionLease{}, moduleapi.ErrExternalExecutionNotFound
		case <-poll.C:
		}
	}
}

type agentExecutionHandleRequest struct {
	FenceToken string `json:"fence_token"`
}

func agentExecutionRenewHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || !agentIdentityBindingActive(ctx, bindings, identity) || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionHandleRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil || strings.TrimSpace(ctx.Param("leaseID")) == "" {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		handle := moduleapi.ExternalExecutionLeaseHandle{LeaseID: ctx.Param("leaseID"), FenceToken: request.FenceToken}
		if !agentExecutionHandleAllowed(ctx, gateway, bindings, identity, handle) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		lease, err := gateway.RenewExternalExecution(ctx.Request.Context(), handle)
		if err != nil {
			abortAgentExecutionFailure(ctx, logger)
			return
		}
		ctx.JSON(http.StatusOK, marshalAgentExecutionLease(lease))
	}
}

type agentExecutionLogsRequest struct {
	FenceToken string                   `json:"fence_token"`
	Entries    []moduleapi.TaskLogEntry `json:"entries"`
}

func agentExecutionLogsHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || !agentIdentityBindingActive(ctx, bindings, identity) || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionLogsRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		handle := moduleapi.ExternalExecutionLeaseHandle{LeaseID: ctx.Param("leaseID"), FenceToken: request.FenceToken}
		if !agentExecutionHandleAllowed(ctx, gateway, bindings, identity, handle) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		if err := gateway.AppendExternalExecutionLogs(ctx.Request.Context(), moduleapi.ExternalExecutionLogBatch{Handle: handle, Entries: request.Entries}); err != nil {
			abortAgentExecutionFailure(ctx, logger)
			return
		}
		ctx.Status(http.StatusNoContent)
	}
}

func agentExecutionMaterialHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || !agentIdentityBindingActive(ctx, bindings, identity) || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionHandleRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil || strings.TrimSpace(ctx.Param("leaseID")) == "" {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		handle := moduleapi.ExternalExecutionLeaseHandle{LeaseID: ctx.Param("leaseID"), FenceToken: request.FenceToken}
		if !agentExecutionHandleAllowed(ctx, gateway, bindings, identity, handle) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		material, err := gateway.ResolveExternalExecutionMaterial(ctx.Request.Context(), handle)
		if err != nil {
			abortAgentExecutionFailure(ctx, logger)
			return
		}
		ctx.JSON(http.StatusOK, gin.H{"protocol": material.Protocol, "payload": material.Payload})
	}
}

type agentExecutionResultRequest struct {
	FenceToken string          `json:"fence_token"`
	Protocol   string          `json:"protocol"`
	Payload    json.RawMessage `json:"payload"`
}

func agentExecutionResultHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || !agentIdentityBindingActive(ctx, bindings, identity) || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionResultRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		handle := moduleapi.ExternalExecutionLeaseHandle{LeaseID: ctx.Param("leaseID"), FenceToken: request.FenceToken}
		if !agentExecutionHandleAllowed(ctx, gateway, bindings, identity, handle) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		if err := gateway.RecordExternalExecutionResult(ctx.Request.Context(), moduleapi.ExternalExecutionResult{Handle: handle, Protocol: strings.TrimSpace(request.Protocol), Payload: request.Payload}); err != nil {
			abortAgentExecutionFailure(ctx, logger)
			return
		}
		ctx.Status(http.StatusNoContent)
	}
}

type agentExecutionReceiptRequest struct {
	FenceToken        string `json:"fence_token"`
	Outcome           string `json:"outcome"`
	FailureCode       string `json:"failure_code"`
	FailureStage      string `json:"failure_stage"`
	FailureClass      string `json:"failure_class"`
	DiagnosticSummary string `json:"diagnostic_summary"`
	IntegritySHA256   string `json:"integrity_sha256"`
}

// parseAgentExecutionReceipt 校验受限回执的可观察诊断事实；成功回执不得携带失败归因。
func parseAgentExecutionReceipt(request agentExecutionReceiptRequest) (moduleapi.ExternalExecutionReceipt, bool) {
	outcome := moduleapi.ExternalReceiptOutcome(strings.TrimSpace(request.Outcome))
	failureStage := moduleapi.ExecutionStage(strings.TrimSpace(request.FailureStage))
	failureClass := moduleapi.ExecutionFailureClass(strings.TrimSpace(request.FailureClass))
	summary := moduleapi.SanitizeExecutionDiagnosticSummary(request.DiagnosticSummary)
	if failureStage != "" && !moduleapi.ValidExecutionStage(string(failureStage)) {
		return moduleapi.ExternalExecutionReceipt{}, false
	}
	if failureClass != "" && !moduleapi.ValidExecutionFailureClass(string(failureClass)) {
		return moduleapi.ExternalExecutionReceipt{}, false
	}
	if outcome == moduleapi.ExternalReceiptOutcomeSuccess && (failureStage != "" || failureClass != "" || summary != "") {
		return moduleapi.ExternalExecutionReceipt{}, false
	}
	return moduleapi.ExternalExecutionReceipt{
		Outcome:           outcome,
		FailureStage:      failureStage,
		FailureClass:      failureClass,
		DiagnosticSummary: summary,
	}, true
}

func agentExecutionReceiptHandler(gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, ok := AgentMTLSIdentityFromGinContext(ctx)
		if !ok || !agentIdentityBindingActive(ctx, bindings, identity) || agentLedgerHasForbiddenHeaders(ctx) {
			abortAgentLedgerIdentity(ctx, logger)
			return
		}
		var request agentExecutionReceiptRequest
		if err := decodeAgentExecutionJSON(ctx, &request); err != nil {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		receipt, ok := parseAgentExecutionReceipt(request)
		if !ok {
			abortInvalidAgentLedgerRequest(ctx, logger)
			return
		}
		receipt.Handle = moduleapi.ExternalExecutionLeaseHandle{LeaseID: ctx.Param("leaseID"), FenceToken: request.FenceToken}
		receipt.FailureCode = strings.TrimSpace(request.FailureCode)
		receipt.IntegritySHA256 = strings.TrimSpace(request.IntegritySHA256)
		if !agentExecutionReceiptAllowed(ctx, gateway, bindings, identity, receipt.Handle, logger) {
			return
		}
		settlement, err := gateway.SettleExternalExecution(ctx.Request.Context(), receipt)
		if err != nil {
			abortAgentExecutionSettlement(ctx, logger, err)
			return
		}
		ctx.JSON(http.StatusOK, settlement)
	}
}

// agentExecutionReceiptAllowed 校验回执归属，且不依赖租约是否存活：过期或已结算的租约仍要通过与存活
// 租约相同的归属与 capability 校验（被撤权的代理不能凭旧 fence 令牌继续结算），通过后交由结算事务按
// fence 令牌与租约状态裁决。回执路由不得把“租约已关闭”当作身份失效回应：代理收到 401/403 会清空
// 内存态并永久停止领取。返回 false 表示响应已写入。
func agentExecutionReceiptAllowed(ctx *gin.Context, gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, identity AgentMTLSIdentity, handle moduleapi.ExternalExecutionLeaseHandle, logger *zap.Logger) bool {
	lease, err := gateway.ReadExternalExecutionLease(ctx.Request.Context(), handle)
	switch {
	case err == nil:
		if lease.RuntimeTargetID != identity.TargetID || !agentCapabilityAllowed(ctx, bindings, identity, lease.ProviderID, lease.Capability, lease.CapabilityVersion) {
			abortAgentLedgerIdentity(ctx, logger)
			return false
		}
	case errors.Is(err, moduleapi.ErrExternalExecutionLeaseClosed):
		// fence 失配：没有可校验的视图，结算事务会按 fence 哈希整体拒绝。
	case errors.Is(err, moduleapi.ErrExternalExecutionNotFound):
		abortAgentExecutionNotFound(ctx, logger)
		return false
	default:
		abortAgentExecutionFailure(ctx, logger)
		return false
	}
	return true
}

// abortAgentExecutionSettlement 写入回执结算失败的响应：已被服务器自身收敛取代的回执（阶段不再处于
// running/unknown，或 fence 失配）得到 409，服务器已不存在的租约得到 404。二者都不是身份失效，
// 代理据此丢弃过时的执行日志并恢复领取；其余错误保持 500。
func abortAgentExecutionSettlement(ctx *gin.Context, logger *zap.Logger, cause error) {
	switch {
	case errors.Is(cause, moduleapi.ErrExternalExecutionLeaseClosed):
		logsafe.Warn(logger, "agent execution receipt superseded by server convergence", zap.String("request_id", EnsureRequestID(ctx)))
		AbortAppError(ctx, nil, logger, apperror.New(apperror.Descriptor{Kind: apperror.KindConflict, Code: errorcode.CommonInternalError, MessageKey: messagecontract.CommonInternalError}))
	case errors.Is(cause, moduleapi.ErrExternalExecutionNotFound):
		abortAgentExecutionNotFound(ctx, logger)
	default:
		abortAgentExecutionFailure(ctx, logger)
	}
}

func abortAgentExecutionNotFound(ctx *gin.Context, logger *zap.Logger) {
	AbortAppError(ctx, nil, logger, apperror.New(apperror.Descriptor{Kind: apperror.KindNotFound, Code: errorcode.CommonNotFound, MessageKey: messagecontract.CommonNotFound}))
}

func abortAgentExecutionFailure(ctx *gin.Context, logger *zap.Logger) {
	AbortAppError(ctx, nil, logger, apperror.New(apperror.Descriptor{Kind: apperror.KindInternal, Code: errorcode.CommonInternalError, MessageKey: messagecontract.CommonInternalError}))
}

// abortAgentExecutionUnavailable 写入执行准入的预期拒绝：HTTP 503 让代理稍后重新领取。
// 代理不解析错误响应体，具体诊断码只进入服务端日志。
func abortAgentExecutionUnavailable(ctx *gin.Context, logger *zap.Logger, cause error) {
	logsafe.Warn(logger, "agent execution claim refused by execution admission", zap.Error(cause))
	WriteLocalizedError(ctx, nil, http.StatusServiceUnavailable, messagecontract.CommonTaskExecutionUnavailable.String(), nil)
	ctx.Abort()
}

func decodeAgentExecutionJSON(ctx *gin.Context, destination any) error {
	if ctx == nil || ctx.Request == nil || ctx.Request.Body == nil || !agentLedgerJSONContentType(ctx.GetHeader("Content-Type")) {
		return errors.New("agent execution request content type is invalid")
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, maxAgentExecutionRequestBytes)
	decoder := json.NewDecoder(ctx.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("agent execution request must contain one JSON value")
	}
	return nil
}

func marshalAgentExecutionLease(lease moduleapi.ExternalExecutionLease) agentExecutionLeaseResponse {
	return agentExecutionLeaseResponse{ID: lease.ID, TaskID: lease.TaskID, StageID: lease.StageID, Attempt: lease.Attempt, ExecutorType: string(lease.ExecutorType), RuntimeTargetID: lease.RuntimeTargetID, ProviderID: lease.ProviderID, Capability: lease.Capability, CapabilityVersion: lease.CapabilityVersion, Protocol: lease.Protocol, OperationID: lease.OperationID, PayloadSHA256: lease.PayloadSHA256, Input: lease.Input, FenceToken: lease.FenceToken, State: string(lease.State), LeaseTTLMS: lease.LeaseTTL.Milliseconds(), LeaseExpiresAt: lease.LeaseExpiresAt.UTC(), AbsoluteDeadlineAt: lease.AbsoluteDeadlineAt.UTC(), CancellationRequested: lease.CancellationRequested}
}

func agentCapabilityAllowed(ctx *gin.Context, bindings moduleapi.RuntimeTargetAgentBindingReader, identity AgentMTLSIdentity, providerID, capability, capabilityVersion string) bool {
	binding, err := bindings.ReadAgentBinding(ctx.Request.Context(), identity.TargetID, identity.AgentID)
	if err != nil || !agentIdentityMatchesBinding(identity, binding) ||
		binding.ProviderID != strings.TrimSpace(providerID) || binding.CapabilityVersion != strings.TrimSpace(capabilityVersion) {
		return false
	}
	for _, candidate := range binding.Capabilities {
		if candidate == strings.TrimSpace(capability) {
			return true
		}
	}
	return false
}

func agentIdentityBindingActive(ctx *gin.Context, bindings moduleapi.RuntimeTargetAgentBindingReader, identity AgentMTLSIdentity) bool {
	binding, err := bindings.ReadAgentBinding(ctx.Request.Context(), identity.TargetID, identity.AgentID)
	return err == nil && agentIdentityMatchesBinding(identity, binding)
}

func agentIdentityMatchesBinding(identity AgentMTLSIdentity, binding moduleapi.RuntimeTargetAgentBinding) bool {
	return agentCertificateMatchesBinding(identity, binding) && binding.IdentityID == identity.IdentityID &&
		binding.Generation == identity.Generation
}

func agentExecutionHandleAllowed(ctx *gin.Context, gateway moduleapi.RuntimeAgentExecutionGateway, bindings moduleapi.RuntimeTargetAgentBindingReader, identity AgentMTLSIdentity, handle moduleapi.ExternalExecutionLeaseHandle) bool {
	lease, err := gateway.InspectExternalExecution(ctx.Request.Context(), handle)
	return err == nil && lease.RuntimeTargetID == identity.TargetID &&
		agentCapabilityAllowed(ctx, bindings, identity, lease.ProviderID, lease.Capability, lease.CapabilityVersion)
}
