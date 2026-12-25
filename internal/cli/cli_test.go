package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

// run executes gitts with args and returns the exit code plus captured output.
func run(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code = ExecuteTo(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestVersion(t *testing.T) {
	testutil.Isolate(t)
	code, out, errOut := run(t, "version")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	if out != "gitts "+Version+"\n" {
		t.Errorf("stdout = %q", out)
	}

	code, out, _ = run(t, "version", "--json")
	if code != ExitOK {
		t.Fatalf("json exit = %d", code)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("not JSON: %v (%q)", err, out)
	}
	if payload["version"] != Version || payload["module"] != modulePath {
		t.Errorf("payload = %+v", payload)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	testutil.Isolate(t)
	code, _, errOut := run(t, "frobnicate")
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestUnknownFlagIsUsageError(t *testing.T) {
	testutil.Isolate(t)
	code, _, errOut := run(t, "version", "--bogus")
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errOut, "unknown flag") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestConfigPathInitCheckRoundTrip(t *testing.T) {
	testutil.Isolate(t)
	path := filepath.Join(t.TempDir(), "conf", "config.toml")

	code, out, errOut := run(t, "--config", path, "config", "path")
	if code != ExitOK {
		t.Fatalf("config path exit = %d: %s", code, errOut)
	}
	if strings.TrimSpace(out) != path {
		t.Errorf("config path stdout = %q, want %q", out, path)
	}

	// No file yet: check must be happy and say so.
	code, out, errOut = run(t, "--config", path, "config", "check")
	if code != ExitOK {
		t.Fatalf("check (missing) exit = %d: %s", code, errOut)
	}
	if !strings.Contains(out, "using defaults") {
		t.Errorf("stdout = %q", out)
	}

	code, out, errOut = run(t, "--config", path, "config", "init")
	if code != ExitOK {
		t.Fatalf("init exit = %d: %s", code, errOut)
	}
	if !strings.Contains(out, "wrote "+path) {
		t.Errorf("stdout = %q", out)
	}

	// Init refuses to clobber.
	code, _, errOut = run(t, "--config", path, "config", "init")
	if code != ExitError {
		t.Errorf("second init exit = %d, want %d (%s)", code, ExitError, errOut)
	}

	code, out, errOut = run(t, "--config", path, "config", "check")
	if code != ExitOK {
		t.Fatalf("check (fresh file) exit = %d: %s", code, errOut)
	}
	if !strings.Contains(out, "config OK") {
		t.Errorf("stdout = %q", out)
	}
}

func TestConfigCheckReportsBadFileWithPositionAndExitOne(t *testing.T) {
	testutil.Isolate(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[sound]\nvolume = 999\n"
	if err := writeFile(path, content); err != nil {
		t.Fatal(err)
	}

	code, out, _ := run(t, "--config", path, "config", "check")
	if code != ExitError {
		t.Errorf("exit = %d, want %d", code, ExitError)
	}
	if !strings.Contains(out, "sound.volume") {
		t.Errorf("stdout = %q", out)
	}

	// JSON mode carries structured issues.
	code, out, _ = run(t, "--config", path, "--json", "config", "check")
	if code != ExitError {
		t.Errorf("json exit = %d, want %d", code, ExitError)
	}
	var payload struct {
		Valid  bool `json:"valid"`
		Issues []struct {
			Line    int    `json:"line"`
			Message string `json:"message"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("not JSON: %v (%q)", err, out)
	}
	if payload.Valid || len(payload.Issues) != 1 {
		t.Errorf("payload = %+v", payload)
	}
}

func TestConfigCheckUnknownKeyHasLineAndColumn(t *testing.T) {
	testutil.Isolate(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeFile(path, "# c\n[sound]\nvolme = 10\n"); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, "--config", path, "config", "check")
	if code != ExitError {
		t.Fatalf("exit = %d, want %d", code, ExitError)
	}
	if !strings.Contains(out, ":3:") {
		t.Errorf("expected a line-3 position in %q", out)
	}
	if !strings.Contains(out, "volme") {
		t.Errorf("expected the unknown key in %q", out)
	}
}

func TestConfigEditWithoutEditorFails(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("EDITOR", "")
	path := filepath.Join(t.TempDir(), "config.toml")
	code, _, errOut := run(t, "--config", path, "config", "edit")
	if code != ExitError {
		t.Errorf("exit = %d, want %d", code, ExitError)
	}
	if !strings.Contains(errOut, "$EDITOR") {
		t.Errorf("stderr = %q", errOut)
	}
}

// TestGlobalFlagsReachSubcommands makes sure the persistent flags are really
// global and that -v is the short form of --verbose.
func TestGlobalFlagsReachSubcommands(t *testing.T) {
	testutil.Isolate(t)
	if code, _, _ := run(t, "-v", "version"); code != ExitOK {
		t.Errorf("-v version exit = %d", code)
	}
	if code, _, _ := run(t, "version", "-v"); code != ExitOK {
		t.Errorf("version -v exit = %d", code)
	}
}

// writeFile writes content to path, creating no directories.
func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
