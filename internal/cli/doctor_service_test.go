package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

func TestCheckServiceWith(t *testing.T) {
	testutil.Isolate(t)
	lookSystemctl := func(name string) (string, error) {
		if name == "systemctl" {
			return "/usr/bin/systemctl", nil
		}
		return "", errors.New("missing")
	}
	home := t.TempDir()

	t.Run("healthy active running", func(t *testing.T) {
		run := func(name string, args ...string) ([]byte, error) {
			if name == "systemctl" {
				if containsArgs(args, "is-active") {
					return []byte("active\n"), nil
				}
				if containsArgs(args, "show") {
					return []byte("ActiveState=active\nSubState=running\n"), nil
				}
			}
			return nil, errors.New("unexpected: " + name)
		}
		got := checkServiceWith(lookSystemctl, run, func() (string, error) { return home, nil })
		if got.Status != "pass" {
			t.Fatalf("status=%s detail=%q", got.Status, got.Detail)
		}
		if !strings.Contains(got.Detail, "active (running)") {
			t.Fatalf("detail=%q", got.Detail)
		}
	})

	t.Run("203 exec missing binary shows diagnostics", func(t *testing.T) {
		run := func(name string, args ...string) ([]byte, error) {
			switch name {
			case "systemctl":
				if containsArgs(args, "is-active") {
					return []byte("activating\n"), nil
				}
				if containsArgs(args, "show") {
					return []byte("ExecStart={ path=/home/atif/.local/bin/gitts ; argv[]=/home/atif/.local/bin/gitts daemon ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nActiveState=activating\nSubState=auto-restart\nResult=exit-code\nExecMainStatus=203\nNRestarts=5\n"), nil
				}
			case "journalctl":
				return []byte("gitts.service: Failed to execute /home/atif/.local/bin/gitts: No such file or directory\n"), nil
			}
			return nil, errors.New("unexpected: " + name)
		}
		got := checkServiceWith(lookSystemctl, run, func() (string, error) { return home, nil })
		if got.Status != "warn" {
			t.Fatalf("status=%s detail=%q hint=%q", got.Status, got.Detail, got.Hint)
		}
		for _, want := range []string{
			"ExecStart=",
			"/home/atif/.local/bin/gitts",
			"ActiveState=activating",
			"SubState=auto-restart",
			"Result=exit-code",
			"203",
			"EXEC",
			"NRestarts=5",
			"journal(last 5):",
			"Failed to execute",
		} {
			if !strings.Contains(got.Detail, want) {
				t.Fatalf("detail missing %q: %s", want, got.Detail)
			}
		}
		if !strings.Contains(got.Hint, "gitts install") {
			t.Fatalf("hint=%q", got.Hint)
		}
	})

	t.Run("no systemctl uses autostart check", func(t *testing.T) {
		lookNo := func(string) (string, error) { return "", errors.New("missing") }
		h := t.TempDir()
		auto := filepath.Join(h, ".config", "autostart")
		if err := os.MkdirAll(auto, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(auto, "gitts.desktop"), []byte("[Desktop Entry]"), 0o644); err != nil {
			t.Fatal(err)
		}
		got := checkServiceWith(lookNo, nil, func() (string, error) { return h, nil })
		if got.Status != "pass" || !strings.Contains(got.Detail, "autostart") {
			t.Fatalf("got=%+v", got)
		}
	})
}

func containsArgs(args []string, want string) bool {
	for _, a := range args {
		if a == want || strings.Contains(a, want) {
			return true
		}
	}
	return false
}
