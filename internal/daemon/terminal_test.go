package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

func TestTerminalCommandDiscovery(t *testing.T) {
	testutil.Isolate(t)
	look := func(dir string, names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			for _, n := range names {
				if n == name {
					p := filepath.Join(dir, name)
					_ = os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755)
					return p, nil
				}
			}
			return "", os.ErrNotExist
		}
	}

	t.Run("configured command wins", func(t *testing.T) {
		name, args, ok := TerminalCommand("kitty --hold -e gitts", "foot", look(t.TempDir(), "xdg-terminal-exec"))
		if !ok || name != "kitty" || len(args) != 3 || args[2] != "gitts" {
			t.Fatalf("name=%q args=%v ok=%v", name, args, ok)
		}
	})

	t.Run("TERMINAL env used", func(t *testing.T) {
		name, args, ok := TerminalCommand("", "alacritty", look(t.TempDir(), "xdg-terminal-exec"))
		if !ok || name != "alacritty" || len(args) != 2 || args[0] != "-e" || args[1] != "gitts" {
			t.Fatalf("name=%q args=%v ok=%v", name, args, ok)
		}
	})

	t.Run("xdg-terminal-exec preferred when present", func(t *testing.T) {
		dir := t.TempDir()
		name, args, ok := TerminalCommand("", "", look(dir, "xdg-terminal-exec", "kitty"))
		if !ok || name != "xdg-terminal-exec" || len(args) != 1 || args[0] != "gitts" {
			t.Fatalf("name=%q args=%v ok=%v", name, args, ok)
		}
	})

	t.Run("falls back to common terminal", func(t *testing.T) {
		dir := t.TempDir()
		name, args, ok := TerminalCommand("", "", look(dir, "foot"))
		if !ok || name != "foot" || len(args) != 1 || args[0] != "gitts" {
			t.Fatalf("name=%q args=%v ok=%v", name, args, ok)
		}
	})

	t.Run("none found", func(t *testing.T) {
		name, args, ok := TerminalCommand("", "", look(t.TempDir()))
		if ok {
			t.Fatalf("expected not ok, got name=%q args=%v", name, args)
		}
	})
}
