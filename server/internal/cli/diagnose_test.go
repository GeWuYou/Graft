package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	testDiagFilePerm     = 0o600
	testDiagReadOnlyDir  = 0o500
	testDiagWritableDir  = 0o700
	testDiagValidEnvText = "GRAFT_CONFIG_SCHEMA_VERSION=1\n" +
		"GRAFT_APP_ENV=development\n" +
		"GRAFT_EXECUTION_MODE=local\n" +
		"GRAFT_AUTH_JWT_SECRET=diagnostic-test-signing-material-32bytes\n" +
		"GRAFT_DATABASE_URL=postgres://graft:graft@127.0.0.1:5432/graft?sslmode=disable\n"
	testDiagInvalidEnvText = "GRAFT_CONFIG_SCHEMA_VERSION=1\n" +
		"GRAFT_APP_ENV=production\n" +
		"GRAFT_EXECUTION_MODE=invalid-mode\n"
)

func TestDiagnosePreflightRequiresExplicitInput(t *testing.T) {
	command := NewRootCommand()
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&output)
	command.SetArgs([]string{"diagnose", "preflight"})
	err := command.Execute()
	if err == nil {
		t.Fatal("expected bare diagnose preflight without explicit inputs to fail")
	}
	assertDiagnosticExitCode(t, err, diagnosticIncompleteExitCode)
}

func TestDiagnosePreflightRejectsUnsupportedFormat(t *testing.T) {
	command := NewRootCommand()
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&output)
	command.SetArgs([]string{"diagnose", "preflight", "--allow-process-env", "--format", "yaml"})
	err := command.Execute()
	if err == nil {
		t.Fatal("expected unsupported format to fail")
	}
	assertDiagnosticExitCode(t, err, diagnosticIncompleteExitCode)
}

func TestDiagnosePreflightRejectsMalformedSetWithoutLeakingSecret(t *testing.T) {
	secret := "private-token-must-never-leak-on-malformed-set"
	command := NewRootCommand()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.SetOut(&stdout)
	command.SetErr(&stderr)
	command.SetArgs([]string{"diagnose", "preflight", "--set", "=" + secret, "--format", "json"})
	err := command.Execute()
	if err == nil {
		t.Fatal("expected malformed --set override to fail")
	}
	assertDiagnosticExitCode(t, err, diagnosticIncompleteExitCode)
	combined := err.Error() + "\n" + stdout.String() + "\n" + stderr.String()
	if strings.Contains(combined, secret) {
		t.Fatalf("malformed --set error leaked raw secret:\n%s", combined)
	}
}

func TestDiagnosePreflightPassesWithExplicitEnvAndCompose(t *testing.T) {
	dir := t.TempDir()
	envPath := writeTestDiagnosticFile(t, dir, "explicit.env", testDiagValidEnvText)
	composePath := copyRepoComposeFixture(t, dir)

	report, err := executeDiagnosePreflightJSON(t, []string{
		"--env-file", envPath,
		"--compose-file", composePath,
		"--format", "json",
	})
	if err != nil {
		t.Fatalf("expected passing preflight, got err=%v report=%+v", err, report)
	}
	if !report.ReadOnly || report.AutoRepair {
		t.Fatalf("expected read_only=true auto_repair=false, got %+v", report)
	}
	if report.Input.DiscoverEnvFile {
		t.Fatal("expected discover_env_file=false for explicit diagnostic input")
	}
	if report.Status != DiagnosticStatusOK || !report.Completeness.Complete {
		t.Fatalf("expected complete ok status, got status=%q completeness=%+v", report.Status, report.Completeness)
	}
	if report.Completeness.ExpectedChecks != 2 || report.Completeness.ExecutedChecks != 2 || report.Completeness.PassedChecks != 2 {
		t.Fatalf("unexpected check counts: %+v", report.Completeness)
	}
}

func TestDiagnosePreflightCompleteFailureReturnsExitCodeOne(t *testing.T) {
	dir := t.TempDir()
	envPath := writeTestDiagnosticFile(t, dir, "broken.env", testDiagInvalidEnvText)

	report, err := executeDiagnosePreflightJSON(t, []string{
		"--env-file", envPath,
		"--format", "json",
	})
	if err == nil {
		t.Fatal("expected invalid config to return error")
	}
	assertDiagnosticExitCode(t, err, diagnosticFailedExitCode)
	if !report.Completeness.Complete || report.Status != DiagnosticStatusFailed {
		t.Fatalf("expected complete failed status, got status=%q completeness=%+v", report.Status, report.Completeness)
	}
	if report.Completeness.FailedChecks != 1 {
		t.Fatalf("expected 1 failed check, got %+v", report.Completeness)
	}
}

func TestDiagnosePreflightIncompleteInputsExitNonZero(t *testing.T) {
	missingEnv := filepath.Join(t.TempDir(), "missing.env")
	missingCompose := filepath.Join(t.TempDir(), "missing-compose.yml")

	report, err := executeDiagnosePreflightJSON(t, []string{
		"--env-file", missingEnv,
		"--compose-file", missingCompose,
		"--format", "json",
	})
	if err == nil {
		t.Fatal("expected missing inputs to fail closed as incomplete")
	}
	assertDiagnosticExitCode(t, err, diagnosticIncompleteExitCode)
	if report.Completeness.Complete || report.Status != DiagnosticStatusIncomplete {
		t.Fatalf("expected incomplete report, got status=%q completeness=%+v", report.Status, report.Completeness)
	}
	if report.Completeness.IncompleteChecks != 2 || len(report.Completeness.IncompleteReasons) != 2 {
		t.Fatalf("expected 2 incomplete checks and reasons, got %+v", report.Completeness)
	}
}

func TestRunReadOnlyDiagnosticsMarksCanceledAndEmptyScansIncomplete(t *testing.T) {
	emptyReport := RunReadOnlyDiagnostics(context.Background(), "graft diagnose test", DiagnosticInputSummary{}, nil)
	if emptyReport.Completeness.Complete || emptyReport.Status != DiagnosticStatusIncomplete {
		t.Fatalf("empty scan must be incomplete, got %+v", emptyReport)
	}
	assertDiagnosticExitCode(t, DiagnosticReportExitError(emptyReport), diagnosticIncompleteExitCode)

	ctx, cancel := context.WithCancel(context.Background())
	report := RunReadOnlyDiagnostics(ctx, "graft diagnose test", DiagnosticInputSummary{}, []DiagnosticCheckSpec{
		{
			Name: "first",
			Run: func(_ context.Context) DiagnosticCheckResult {
				cancel()
				return DiagnosticCheckResult{Name: "first", Status: DiagnosticCheckPassed, Summary: "ok"}
			},
		},
		{
			Name: "second",
			Run: func(_ context.Context) DiagnosticCheckResult {
				return DiagnosticCheckResult{Name: "second", Status: DiagnosticCheckPassed, Summary: "should be skipped"}
			},
		},
	})
	if report.Completeness.Complete || report.Completeness.SkippedChecks != 1 {
		t.Fatalf("expected canceled second check to mark scan incomplete, got %+v", report.Completeness)
	}
	assertDiagnosticExitCode(t, DiagnosticReportExitError(report), diagnosticIncompleteExitCode)

	singleCtx, cancelSingle := context.WithCancel(context.Background())
	singleReport := RunReadOnlyDiagnostics(singleCtx, "graft diagnose test", DiagnosticInputSummary{}, []DiagnosticCheckSpec{
		{
			Name: "only",
			Run: func(_ context.Context) DiagnosticCheckResult {
				cancelSingle()
				return DiagnosticCheckResult{Name: "only", Status: DiagnosticCheckPassed, Summary: "ok"}
			},
		},
	})
	if singleReport.Completeness.Complete || singleReport.Status != DiagnosticStatusIncomplete {
		t.Fatalf("expected cancellation during sole check to mark scan incomplete, got %+v", singleReport)
	}
	assertDiagnosticExitCode(t, DiagnosticReportExitError(singleReport), diagnosticIncompleteExitCode)
}

func TestVerifyReadableRegularFileRejectsNonRegularTargets(t *testing.T) {
	dir := t.TempDir()
	if err := verifyReadableRegularFile(dir); err == nil {
		t.Fatal("expected directory to be rejected as non-regular file")
	}
	if runtime.GOOS != "windows" {
		if err := verifyReadableRegularFile("/dev/null"); err == nil {
			t.Fatal("expected device file /dev/null to be rejected as non-regular file")
		}
	}
}

func TestDiagnosePreflightHasNoWriteSideEffects(t *testing.T) {
	dir := t.TempDir()
	validEnv := writeTestDiagnosticFile(t, dir, "valid.env", testDiagValidEnvText)
	invalidEnv := writeTestDiagnosticFile(t, dir, "invalid.env", testDiagInvalidEnvText)
	composePath := copyRepoComposeFixture(t, dir)

	before := snapshotDirectoryDigests(t, dir)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, testDiagReadOnlyDir); err != nil {
			t.Fatalf("lock test directory read-only: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, testDiagWritableDir) })
	}

	if _, err := executeDiagnosePreflightJSON(t, []string{
		"--env-file", validEnv,
		"--compose-file", composePath,
		"--format", "json",
	}); err != nil {
		t.Fatalf("passing diagnose preflight failed in read-only directory: %v", err)
	}

	if _, err := executeDiagnosePreflightJSON(t, []string{
		"--env-file", invalidEnv,
		"--compose-file", composePath,
		"--format", "json",
	}); err == nil {
		t.Fatal("expected invalid env to fail without auto-repair")
	}

	after := snapshotDirectoryDigests(t, dir)
	if len(before) != len(after) {
		t.Fatalf("directory file count changed: before=%v after=%v", before, after)
	}
	for path, digest := range before {
		if after[path] != digest {
			t.Fatalf("file %s changed during read-only diagnostic: before=%s after=%s", path, digest, after[path])
		}
	}
}

func TestDiagnosePreflightTextOutputAndSecretRedaction(t *testing.T) {
	secret := "super-secret-jwt-value-must-not-appear"
	command := NewRootCommand()
	var stdout bytes.Buffer
	command.SetOut(&stdout)
	command.SetErr(&stdout)
	command.SetArgs([]string{
		"diagnose", "preflight",
		"--set", "GRAFT_CONFIG_SCHEMA_VERSION=1",
		"--set", "GRAFT_APP_ENV=development",
		"--set", "GRAFT_EXECUTION_MODE=local",
		"--set", "GRAFT_AUTH_JWT_SECRET=" + secret,
		"--set", "GRAFT_DATABASE_URL=postgres://graft:graft@127.0.0.1:5432/graft?sslmode=disable",
		"--format", "text",
	})
	if err := command.Execute(); err != nil {
		t.Fatalf("expected text preflight to pass, got %v\noutput:\n%s", err, stdout.String())
	}
	rendered := stdout.String()
	for _, needle := range []string{"read_only=true", "auto_repair=false", "complete=true", "[passed] config-contract"} {
		if !strings.Contains(rendered, needle) {
			t.Fatalf("expected %q in text output:\n%s", needle, rendered)
		}
	}
	if strings.Contains(rendered, secret) {
		t.Fatalf("diagnostic output leaked raw secret value:\n%s", rendered)
	}
}

func executeDiagnosePreflightJSON(t *testing.T, args []string) (DiagnosticReport, error) {
	t.Helper()
	command := NewRootCommand()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.SetOut(&stdout)
	command.SetErr(&stderr)
	command.SetArgs(append([]string{"diagnose", "preflight"}, args...))
	execErr := command.Execute()

	var report DiagnosticReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode diagnostic json report: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	return report, execErr
}

func assertDiagnosticExitCode(t *testing.T, err error, expected int) {
	t.Helper()
	var coded interface{ ExitCode() int }
	if !errors.As(err, &coded) {
		t.Fatalf("expected coded exit error %d, got %T (%v)", expected, err, err)
	}
	if coded.ExitCode() != expected {
		t.Fatalf("expected exit code %d, got %d (%v)", expected, coded.ExitCode(), err)
	}
}

func writeTestDiagnosticFile(t *testing.T, dir string, name string, content string) string {
	t.Helper()
	rootDir, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open fixture root %s: %v", dir, err)
	}
	defer func() { _ = rootDir.Close() }()
	if err := rootDir.WriteFile(name, []byte(content), testDiagFilePerm); err != nil {
		t.Fatalf("write fixture %s: %v", name, err)
	}
	return filepath.Join(dir, name)
}

func copyRepoComposeFixture(t *testing.T, dir string) string {
	t.Helper()
	source := filepath.Join("..", "..", "..", "compose.yml")
	// #nosec G304 -- 固定读取仓库根 compose.yml 作为只读诊断测试夹具。
	contents, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read repo compose.yml: %v", err)
	}
	return writeTestDiagnosticFile(t, dir, "compose.yml", string(contents))
}

func snapshotDirectoryDigests(t *testing.T, root string) map[string]string {
	t.Helper()
	rootDir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("open snapshot root %s: %v", root, err)
	}
	defer func() { _ = rootDir.Close() }()
	digests := make(map[string]string)
	err = fs.WalkDir(rootDir.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := rootDir.ReadFile(rel)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		digests[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot directory digests: %v", err)
	}
	return digests
}
