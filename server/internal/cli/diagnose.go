package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	diagnosticSchemaVersion      = 1
	diagnosticFailedExitCode     = 1
	diagnosticIncompleteExitCode = 2

	// DiagnosticStatusOK 表示全部只读诊断检查完整执行且全部通过。
	DiagnosticStatusOK = "ok"
	// DiagnosticStatusFailed 表示全部只读诊断检查完整执行但存在失败项。
	DiagnosticStatusFailed = "failed"
	// DiagnosticStatusIncomplete 表示诊断扫描不完整，必须以非零状态失败关闭。
	DiagnosticStatusIncomplete = "incomplete"

	// DiagnosticCheckPassed 表示单项只读检查通过。
	DiagnosticCheckPassed = "passed"
	// DiagnosticCheckFailed 表示单项只读检查完成执行并检出契约或状态失败。
	DiagnosticCheckFailed = "failed"
	// DiagnosticCheckIncomplete 表示单项只读检查因输入缺失、不可读或执行受阻而未完成判定。
	DiagnosticCheckIncomplete = "incomplete"
	// DiagnosticCheckSkipped 表示单项只读检查未启动，例如上下文已取消。
	DiagnosticCheckSkipped = "skipped"
)

// DiagnosticInputSummary 记录显式配置输入摘要，永不输出敏感配置值。
type DiagnosticInputSummary struct {
	EnvFile         string `json:"env_file,omitempty"`
	ComposeFile     string `json:"compose_file,omitempty"`
	OverrideCount   int    `json:"override_count"`
	AllowProcessEnv bool   `json:"allow_process_env"`
	DiscoverEnvFile bool   `json:"discover_env_file"`
}

// DiagnosticCompleteness 记录一次只读诊断扫描的完整性判定。
type DiagnosticCompleteness struct {
	Complete          bool     `json:"complete"`
	ExpectedChecks    int      `json:"expected_checks"`
	ExecutedChecks    int      `json:"executed_checks"`
	PassedChecks      int      `json:"passed_checks"`
	FailedChecks      int      `json:"failed_checks"`
	IncompleteChecks  int      `json:"incomplete_checks"`
	SkippedChecks     int      `json:"skipped_checks"`
	IncompleteReasons []string `json:"incomplete_reasons,omitempty"`
}

// DiagnosticCheckResult 描述单个只读诊断项的执行结果。
type DiagnosticCheckResult struct {
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
}

// DiagnosticReport 是统一只读 diagnose/preflight 子命令的结构化输出契约。
type DiagnosticReport struct {
	SchemaVersion int                     `json:"schema_version"`
	Command       string                  `json:"command"`
	ReadOnly      bool                    `json:"read_only"`
	AutoRepair    bool                    `json:"auto_repair"`
	Input         DiagnosticInputSummary  `json:"input"`
	Status        string                  `json:"status"`
	Completeness  DiagnosticCompleteness  `json:"completeness"`
	Checks        []DiagnosticCheckResult `json:"checks"`
}

// DiagnosticCheckSpec 声明一个纳入只读诊断编排的检查项。
type DiagnosticCheckSpec struct {
	Name string
	Run  func(context.Context) DiagnosticCheckResult
}

// DiagnosticExitError 将诊断失败与扫描不完整映射为稳定的进程退出码。
type DiagnosticExitError struct {
	code    int
	message string
}

// Error 返回诊断失败的简短摘要。
func (e *DiagnosticExitError) Error() string {
	return e.message
}

// ExitCode 返回对应的进程退出码，使 CLI 入口可区分失败(1)与扫描不完整(2)。
func (e *DiagnosticExitError) ExitCode() int {
	return e.code
}

// RunReadOnlyDiagnostics 按统一只读、不自动修复、完整扫描契约执行全部检查项。
func RunReadOnlyDiagnostics(
	ctx context.Context,
	command string,
	input DiagnosticInputSummary,
	specs []DiagnosticCheckSpec,
) DiagnosticReport {
	if ctx == nil {
		ctx = context.Background()
	}
	input.DiscoverEnvFile = false

	report := DiagnosticReport{
		SchemaVersion: diagnosticSchemaVersion,
		Command:       command,
		ReadOnly:      true,
		AutoRepair:    false,
		Input:         input,
		Completeness: DiagnosticCompleteness{
			ExpectedChecks: len(specs),
		},
		Checks: make([]DiagnosticCheckResult, 0, len(specs)),
	}

	if len(specs) == 0 {
		report.Status = DiagnosticStatusIncomplete
		report.Completeness.IncompleteReasons = []string{"no diagnostic checks were registered"}
		return report
	}

	for _, spec := range specs {
		result := executeDiagnosticSpec(ctx, spec)
		report.Checks = append(report.Checks, result)
		tallyDiagnosticResult(&report.Completeness, result)
	}

	finalizeDiagnosticReport(&report)
	return report
}

func executeDiagnosticSpec(ctx context.Context, spec DiagnosticCheckSpec) DiagnosticCheckResult {
	if err := ctx.Err(); err != nil {
		return DiagnosticCheckResult{
			Name:    spec.Name,
			Status:  DiagnosticCheckSkipped,
			Summary: fmt.Sprintf("skipped because context ended before execution: %v", err),
		}
	}
	if spec.Run == nil {
		return DiagnosticCheckResult{
			Name:    spec.Name,
			Status:  DiagnosticCheckIncomplete,
			Summary: "diagnostic check has no executable runner",
		}
	}
	result := spec.Run(ctx)
	if strings.TrimSpace(result.Name) == "" {
		result.Name = spec.Name
	}
	if err := ctx.Err(); err != nil {
		return DiagnosticCheckResult{
			Name:    result.Name,
			Status:  DiagnosticCheckIncomplete,
			Summary: fmt.Sprintf("context ended during check execution: %v", err),
		}
	}
	return result
}

func tallyDiagnosticResult(summary *DiagnosticCompleteness, result DiagnosticCheckResult) {
	switch result.Status {
	case DiagnosticCheckPassed:
		summary.ExecutedChecks++
		summary.PassedChecks++
	case DiagnosticCheckFailed:
		summary.ExecutedChecks++
		summary.FailedChecks++
	case DiagnosticCheckIncomplete:
		summary.ExecutedChecks++
		summary.IncompleteChecks++
		summary.IncompleteReasons = append(summary.IncompleteReasons, fmt.Sprintf("%s: %s", result.Name, result.Summary))
	case DiagnosticCheckSkipped:
		summary.SkippedChecks++
		summary.IncompleteReasons = append(summary.IncompleteReasons, fmt.Sprintf("%s: %s", result.Name, result.Summary))
	default:
		summary.ExecutedChecks++
		summary.IncompleteChecks++
		summary.IncompleteReasons = append(summary.IncompleteReasons, fmt.Sprintf("%s: unrecognized check status %q", result.Name, result.Status))
	}
}

func finalizeDiagnosticReport(report *DiagnosticReport) {
	c := &report.Completeness
	c.Complete = c.ExpectedChecks > 0 &&
		c.SkippedChecks == 0 &&
		c.IncompleteChecks == 0 &&
		len(c.IncompleteReasons) == 0

	if !c.Complete {
		report.Status = DiagnosticStatusIncomplete
		return
	}
	if c.FailedChecks > 0 {
		report.Status = DiagnosticStatusFailed
		return
	}
	report.Status = DiagnosticStatusOK
}

// DiagnosticReportExitError 根据诊断完整性与检查结果返回最终 CLI 错误。
func DiagnosticReportExitError(report DiagnosticReport) error {
	if !report.Completeness.Complete {
		return &DiagnosticExitError{
			code:    diagnosticIncompleteExitCode,
			message: fmt.Sprintf("diagnostic scan incomplete (%d/%d checks executed)", report.Completeness.ExecutedChecks, report.Completeness.ExpectedChecks),
		}
	}
	if report.Status != DiagnosticStatusOK {
		return &DiagnosticExitError{
			code:    diagnosticFailedExitCode,
			message: fmt.Sprintf("diagnostic checks failed (%d failed)", report.Completeness.FailedChecks),
		}
	}
	return nil
}

// WriteDiagnosticReport 以 text 或 json 格式输出统一只读诊断报告。
func WriteDiagnosticReport(writer io.Writer, report DiagnosticReport, format string) error {
	switch format {
	case "json":
		encoder := json.NewEncoder(writer)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	case "text":
		return writeDiagnosticTextReport(writer, report)
	default:
		return fmt.Errorf("unsupported diagnostic report format %q: expected text or json", format)
	}
}

func writeDiagnosticTextReport(writer io.Writer, report DiagnosticReport) error {
	if _, err := fmt.Fprintf(
		writer,
		"command=%s read_only=%t auto_repair=%t status=%s complete=%t checks=%d/%d passed=%d failed=%d incomplete=%d skipped=%d\n",
		report.Command,
		report.ReadOnly,
		report.AutoRepair,
		report.Status,
		report.Completeness.Complete,
		report.Completeness.ExecutedChecks,
		report.Completeness.ExpectedChecks,
		report.Completeness.PassedChecks,
		report.Completeness.FailedChecks,
		report.Completeness.IncompleteChecks,
		report.Completeness.SkippedChecks,
	); err != nil {
		return err
	}
	for _, reason := range report.Completeness.IncompleteReasons {
		if _, err := fmt.Fprintf(writer, "incomplete_reason: %s\n", reason); err != nil {
			return err
		}
	}
	for _, check := range report.Checks {
		if _, err := fmt.Fprintf(writer, "[%s] %s: %s\n", check.Status, check.Name, check.Summary); err != nil {
			return err
		}
		for _, detail := range check.Details {
			if _, err := fmt.Fprintf(writer, "  - %s\n", detail); err != nil {
				return err
			}
		}
	}
	return nil
}
