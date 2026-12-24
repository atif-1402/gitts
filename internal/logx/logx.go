// Package logx sets up gitts' structured logging: stdlib log/slog writing
// text to stderr, so journald captures it when the daemon runs as a systemd
// user service.
package logx

import (
	"log/slog"
	"os"
)

// New returns the process logger. Verbose switches the level to debug, which
// is what -v/--verbose turns on. Nothing here is global: the caller owns the
// returned logger and passes it around.
func New(verbose bool) *slog.Logger {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	handler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	return slog.New(handler)
}
