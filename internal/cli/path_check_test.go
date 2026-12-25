package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

func TestDirOnPATH(t *testing.T) {
	testutil.Isolate(t)
	dir := "/home/me/.local/bin"
	if !dirOnPATH(dir, "/usr/bin:/home/me/.local/bin:/bin") {
		t.Fatal("expected dir to be on PATH")
	}
	if dirOnPATH(dir, "/usr/bin:/bin") {
		t.Fatal("expected dir not to be on PATH")
	}
}

func TestWarnPATH(t *testing.T) {
	testutil.Isolate(t)
	var out bytes.Buffer
	warnPATH(&out, "/home/me/.local/bin", func(string) string { return "/usr/bin:/bin" })
	got := out.String()
	for _, want := range []string{
		"not on $PATH",
		"bash/zsh:",
		"export PATH=\"/home/me/.local/bin\":$PATH",
		"fish:",
		"fish_add_path /home/me/.local/bin",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
}

func TestWarnPATHSilentWhenOnPATH(t *testing.T) {
	testutil.Isolate(t)
	var out bytes.Buffer
	warnPATH(&out, "/home/me/.local/bin", func(string) string { return "/usr/bin:/home/me/.local/bin:/bin" })
	if out.String() != "" {
		t.Fatalf("expected no warning, got %q", out.String())
	}
}

func TestCheckPathWith(t *testing.T) {
	testutil.Isolate(t)
	t.Run("found on PATH", func(t *testing.T) {
		got := checkPathWith(func(name string) (string, error) {
			if name == "gitts" {
				return "/home/me/.local/bin/gitts", nil
			}
			return "", errors.New("missing")
		}, func() (string, error) { return "/home/me/.local/bin/gitts", nil })
		if got.Status != "pass" || !strings.Contains(got.Detail, "/home/me/.local/bin/gitts") {
			t.Fatalf("got=%+v", got)
		}
	})

	t.Run("not found on PATH warns with fix", func(t *testing.T) {
		got := checkPathWith(func(string) (string, error) { return "", errors.New("missing") }, func() (string, error) { return "/opt/gitts/bin/gitts", nil })
		if got.Status != "warn" {
			t.Fatalf("status=%s detail=%q hint=%q", got.Status, got.Detail, got.Hint)
		}
		if !strings.Contains(got.Detail, "not found on $PATH") {
			t.Fatalf("detail=%q", got.Detail)
		}
		for _, want := range []string{"bash/zsh:", "fish_add_path /opt/gitts/bin", "export PATH=\"/opt/gitts/bin\":$PATH"} {
			if !strings.Contains(got.Hint, want) {
				t.Fatalf("hint missing %q: %q", want, got.Hint)
			}
		}
	})
}
