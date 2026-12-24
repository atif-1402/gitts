package config

import (
	"os"
	"path/filepath"
)

// Dir returns the configuration directory, honouring XDG.
func Dir() string {
	return xdgDir("XDG_CONFIG_HOME", ".config")
}

// File returns the default path of config.toml. The --config flag and the
// GITTS_CONFIG environment variable override this at the CLI layer.
func File() string {
	return filepath.Join(Dir(), "config.toml")
}

// StateDir returns the state directory (icon, caches, transient files).
func StateDir() string {
	return xdgDir("XDG_STATE_HOME", ".local/state")
}

// DataDir returns the data directory; the SQLite store lives here.
func DataDir() string {
	return xdgDir("XDG_DATA_HOME", ".local/share")
}

// StorePath returns the SQLite database file path.
func StorePath() string {
	return filepath.Join(DataDir(), "gitts.db")
}

// SocketPath returns the daemon's unix socket. XDG_RUNTIME_DIR is the right
// home for it; the state directory is the fallback for sessions without one.
func SocketPath() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" && d != "/" {
		return filepath.Join(d, "gitts.sock")
	}
	return filepath.Join(StateDir(), "gitts.sock")
}

// xdgDir resolves an XDG base directory for gitts: $<env>/gitts when set,
// otherwise $HOME/<fallback>/gitts.
func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" && d != "/" {
		return filepath.Join(d, "gitts")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, fallback, "gitts")
}
