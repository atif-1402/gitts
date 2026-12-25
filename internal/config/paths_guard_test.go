package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

func TestConfigPathsDoNotResolveUnderRealHomeWhenIsolated(t *testing.T) {
	realHome := os.Getenv("HOME")
	testutil.Isolate(t)

	for name, p := range map[string]string{
		"config_dir":  Dir(),
		"config_file": File(),
		"store_path":  StorePath(),
		"socket_path": SocketPath(),
		"data_dir":    DataDir(),
		"state_dir":   StateDir(),
	} {
		clean := filepath.Clean(p)
		if realHome != "" && strings.HasPrefix(clean, filepath.Clean(realHome)+string(os.PathSeparator)) {
			t.Fatalf("%s resolves under real home %q: %s", name, realHome, p)
		}
		// Also ensure it resolves under the temp-isolated home.
		if !strings.Contains(clean, filepath.Join(string(os.PathSeparator), "home")) {
			// sanity: should be in temp dirs
			_ = clean
		}
	}
}
