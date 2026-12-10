package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"graft/server/internal/config"
)

const diagnosePreflightCommandName = "graft diagnose preflight"

type diagnosePreflightOptions struct {
	envFile         string
	composeFile     string
	set             []string
	allowProcessEnv bool
	format          string
}

// newDiagnoseCommand 创建统一的只读诊断命令树。
func newDiagnoseCommand() *cobra.Command {
	command := &cobra.Command{
		Use:          "diagnose",
		Short:        "Run read-only operational diagnostics and preflight checks",
		Long:         "Graft diagnose commands require explicit inputs, never mutate files or databases, never auto-repair, and exit non-zero whenever a scan is incomplete or fails.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	command.AddCommand(newDiagnosePreflightCommand())
	return command
}

// newDiagnosePreflightCommand 创建遵循只读诊断约定的离线配置与 Compose 预检子命令。
func newDiagnosePreflightCommand() *cobra.Command {
	opts := diagnosePreflightOptions{format: "text"}
	command := &cobra.Command{
		Use:   "preflight",
		Short: "Run read-only configuration and Compose contract preflight checks",
		Long: "Validates explicitly provided configuration and/or Docker Compose inputs without ambient .env discovery, " +
			"file mutations, or auto-repair. Exits 0 only when all requested checks complete and pass, 1 when checks complete " +
			"with contract failures, and 2 when the scan is incomplete.",
		Example: "  graft diagnose preflight --env-file .env --compose-file compose.yml\n" +
			"  graft diagnose preflight --env-file .env --format json\n" +
			"  graft diagnose preflight --allow-process-env --format json",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDiagnosePreflight(cmd, opts)
		},
	}
	command.Flags().StringVar(&opts.envFile, "env-file", "", "explicit .env file path to inspect (no ambient discovery)")
	command.Flags().StringVar(&opts.composeFile, "compose-file", "", "explicit Docker Compose file path to inspect")
	command.Flags().StringArrayVar(&opts.set, "set", nil, "explicit KEY=VALUE override for read-only evaluation; repeatable")
	command.Flags().BoolVar(&opts.allowProcessEnv, "allow-process-env", false, "explicitly include process environment variables in configuration evaluation")
	command.Flags().StringVar(&opts.format, "format", "text", "report format: text or json")
	return command
}

func runDiagnosePreflight(cmd *cobra.Command, opts diagnosePreflightOptions) error {
	if opts.format != "text" && opts.format != "json" {
		return &DiagnosticExitError{
			code:    diagnosticIncompleteExitCode,
			message: fmt.Sprintf("unsupported diagnostic report format %q: expected text or json", opts.format),
		}
	}
	if !opts.hasExplicitInput() {
		return &DiagnosticExitError{
			code:    diagnosticIncompleteExitCode,
			message: "explicit configuration input is required: pass --env-file, --compose-file, --set, or --allow-process-env",
		}
	}
	if err := validateExplicitSetOverrides(opts.set); err != nil {
		return err
	}

	input := DiagnosticInputSummary{
		EnvFile:         strings.TrimSpace(opts.envFile),
		ComposeFile:     strings.TrimSpace(opts.composeFile),
		OverrideCount:   len(opts.set),
		AllowProcessEnv: opts.allowProcessEnv,
		DiscoverEnvFile: false,
	}
	specs := buildDiagnosePreflightSpecs(opts)
	report := RunReadOnlyDiagnostics(cmd.Context(), diagnosePreflightCommandName, input, specs)
	if err := WriteDiagnosticReport(cmd.OutOrStdout(), report, opts.format); err != nil {
		return err
	}
	return DiagnosticReportExitError(report)
}

func (o diagnosePreflightOptions) hasExplicitInput() bool {
	return strings.TrimSpace(o.envFile) != "" ||
		strings.TrimSpace(o.composeFile) != "" ||
		len(o.set) > 0 ||
		o.allowProcessEnv
}

func buildDiagnosePreflightSpecs(opts diagnosePreflightOptions) []DiagnosticCheckSpec {
	specs := make([]DiagnosticCheckSpec, 0, diagnosticIncompleteExitCode)
	composeFile := strings.TrimSpace(opts.composeFile)
	if composeFile != "" {
		specs = append(specs, DiagnosticCheckSpec{
			Name: "compose-contract",
			Run: func(_ context.Context) DiagnosticCheckResult {
				return runComposeContractDiagnostic(composeFile)
			},
		})
	}
	if strings.TrimSpace(opts.envFile) != "" || len(opts.set) > 0 || opts.allowProcessEnv {
		specs = append(specs, DiagnosticCheckSpec{
			Name: "config-contract",
			Run: func(_ context.Context) DiagnosticCheckResult {
				return runConfigContractDiagnostic(opts)
			},
		})
	}
	return specs
}

func runComposeContractDiagnostic(composeFile string) DiagnosticCheckResult {
	if err := verifyReadableRegularFile(composeFile); err != nil {
		return DiagnosticCheckResult{
			Name:    "compose-contract",
			Status:  DiagnosticCheckIncomplete,
			Summary: fmt.Sprintf("compose file is unreadable: %v", err),
		}
	}
	if err := config.ValidateComposeFile(composeFile); err != nil {
		return DiagnosticCheckResult{
			Name:    "compose-contract",
			Status:  DiagnosticCheckFailed,
			Summary: "compose contract validation failed",
			Details: []string{err.Error()},
		}
	}
	return DiagnosticCheckResult{
		Name:    "compose-contract",
		Status:  DiagnosticCheckPassed,
		Summary: "compose topology and contract rules passed",
	}
}

func runConfigContractDiagnostic(opts diagnosePreflightOptions) DiagnosticCheckResult {
	envFile := strings.TrimSpace(opts.envFile)
	if envFile != "" {
		if err := verifyReadableRegularFile(envFile); err != nil {
			return DiagnosticCheckResult{
				Name:    "config-contract",
				Status:  DiagnosticCheckIncomplete,
				Summary: fmt.Sprintf("env file is unreadable: %v", err),
			}
		}
	}

	resolveOpts := config.ResolveOptions{
		EnvFile:         envFile,
		Set:             opts.set,
		DiscoverEnvFile: false,
	}
	if !opts.allowProcessEnv {
		resolveOpts.Environment = map[string]string{}
	}

	report, err := config.ResolveAndValidate(resolveOpts)
	if err == nil {
		return DiagnosticCheckResult{
			Name:    "config-contract",
			Status:  DiagnosticCheckPassed,
			Summary: fmt.Sprintf("configuration contract passed (%d resolved keys)", len(report.Values)),
		}
	}
	if config.IsValidationError(err) {
		return DiagnosticCheckResult{
			Name:    "config-contract",
			Status:  DiagnosticCheckFailed,
			Summary: err.Error(),
			Details: formatConfigDiagnosticFindings(report.Findings),
		}
	}
	return DiagnosticCheckResult{
		Name:    "config-contract",
		Status:  DiagnosticCheckIncomplete,
		Summary: "configuration evaluation could not complete due to unreadable or malformed input",
	}
}

func validateExplicitSetOverrides(overrides []string) error {
	for index, entry := range overrides {
		key, _, hasSeparator := strings.Cut(entry, "=")
		if !hasSeparator || strings.TrimSpace(key) == "" {
			return &DiagnosticExitError{
				code:    diagnosticIncompleteExitCode,
				message: fmt.Sprintf("invalid --set override at index %d: expected KEY=VALUE with non-empty key", index),
			}
		}
	}
	return nil
}

func verifyReadableRegularFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	// #nosec G304 -- 路径仅由运维通过显式 CLI 参数传入，用于只读可读性检查。
	handle, err := os.Open(path)
	if err != nil {
		return err
	}
	return handle.Close()
}

func formatConfigDiagnosticFindings(findings []config.Finding) []string {
	details := make([]string, 0, len(findings))
	for _, item := range findings {
		details = append(details, fmt.Sprintf("[%s] %s (%s): %s", item.Severity, item.Key, item.Code, item.Description))
	}
	return details
}
