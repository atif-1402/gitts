package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/testutil"
)

// Guard: when isolated, config paths must not resolve under the real home.
// This catches tests that forget to call testutil.Isolate(t).
func TestConfigPathsHermeticWhenIsolated(t *testing.T) {
	realHome := os.Getenv("HOME")
	testutil.Isolate(t)
	for name, p := range map[string]string{
		"config_dir":  config.Dir(),
		"config_file": config.File(),
		"store_path":  config.StorePath(),
		"socket_path": config.SocketPath(),
		"data_dir":    config.DataDir(),
		"state_dir":   config.StateDir(),
	} {
		clean := filepath.Clean(p)
		if realHome != "" && strings.HasPrefix(clean, filepath.Clean(realHome)+string(os.PathSeparator)) {
			t.Fatalf("%s resolves under real home %q: %s", name, realHome, p)
		}
		_ = name
	}
}
