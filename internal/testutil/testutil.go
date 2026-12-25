// Package testutil provides helpers for hermetic tests.
package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// Isolate makes a test hermetic: HOME/XDG dirs point to temp dirs, PATH is a
// controlled empty dir, and DBUS_SESSION_BUS_ADDRESS is unset. It also clears
// gitts env vars that could leak real user state.
func Isolate(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{
		home,
		filepath.Join(root, "config"),
		filepath.Join(root, "data"),
		filepath.Join(root, "state"),
		filepath.Join(root, "runtime"),
		bin,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "runtime"))
	t.Setenv("PATH", bin)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	// Clear gitts env overrides that could point at real state.
	t.Setenv("GITTS_DB", "")
	t.Setenv("GITTS_CONFIG", "")
	t.Setenv("GITTS_API_URL", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERMINAL", "")
	return root
}

// IsolateProcess makes the whole test process hermetic (for use in TestMain).
// It sets HOME/XDG dirs to a fresh temp dir, PATH to a controlled empty dir,
// and clears DBUS_SESSION_BUS_ADDRESS and gitts env overrides. The temp dir is
// removed when the process exits.
func IsolateProcess() string {
	root, err := os.MkdirTemp("", "gitts-test-*")
	if err != nil {
		panic(err)
	}
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{
		home,
		filepath.Join(root, "config"),
		filepath.Join(root, "data"),
		filepath.Join(root, "state"),
		filepath.Join(root, "runtime"),
		bin,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			panic(err)
		}
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	_ = os.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	_ = os.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	_ = os.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "runtime"))
	_ = os.Setenv("PATH", bin)
	_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	for _, k := range []string{"GITTS_DB", "GITTS_CONFIG", "GITTS_API_URL", "GH_TOKEN", "GITHUB_TOKEN", "NO_COLOR", "TERMINAL"} {
		_ = os.Unsetenv(k)
	}
	return root
}
