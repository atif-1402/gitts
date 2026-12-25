package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/testutil"
)

func TestMigrateOldBashScript(t *testing.T) {
	testutil.Isolate(t)
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(binDir, "gitts")
	if err := os.WriteFile(old, []byte("#!/bin/bash\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	newExe := filepath.Join(t.TempDir(), "gitts-new")
	if err := os.WriteFile(newExe, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := migrateOldBashScript(home, newExe); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	backup := old + ".bash.bak"
	b, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if string(b) != "#!/bin/bash\necho old\n" {
		t.Fatalf("backup content=%q", string(b))
	}
	got, err := os.ReadFile(old)
	if err != nil {
		t.Fatalf("replaced missing: %v", err)
	}
	if string(got) != "new-binary" {
		t.Fatalf("replaced content=%q", string(got))
	}
}

func TestMigrateOldBashScriptNoopWhenNotBash(t *testing.T) {
	testutil.Isolate(t)
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(binDir, "gitts")
	orig := []byte("#!/bin/sh\nexec /usr/bin/gitts\n")
	if err := os.WriteFile(old, orig, 0o755); err != nil {
		t.Fatal(err)
	}

	newExe := filepath.Join(t.TempDir(), "gitts-new")
	_ = os.WriteFile(newExe, []byte("new-binary"), 0o755)
	if err := migrateOldBashScript(home, newExe); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	got, _ := os.ReadFile(old)
	if string(got) != string(orig) {
		t.Fatalf("should not replace non-bash script: %q", string(got))
	}
	if _, err := os.Stat(old + ".bash.bak"); err == nil {
		t.Fatalf("backup should not exist")
	}
}

func TestMigrateOldBashScriptPreservesOldStateAndStorePath(t *testing.T) {
	testutil.Isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, ".run"))

	// Old Bash-era state that must never be deleted by migration/install.
	stateDir := filepath.Join(home, ".local", "state", "gitts")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stateFiles := map[string]string{
		"seen":      "12345\n67890\n",
		"notif.tsv": "12345\t2026-01-01T00:00:00Z\n",
	}
	for name, content := range stateFiles {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(binDir, "gitts")
	if err := os.WriteFile(old, []byte("#!/bin/bash\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	newExe := filepath.Join(t.TempDir(), "gitts-new")
	if err := os.WriteFile(newExe, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := migrateOldBashScript(home, newExe); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Old Bash state dir must survive untouched.
	for name, want := range stateFiles {
		got, err := os.ReadFile(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatalf("old state file %s missing after migration: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("old state file %s changed: got %q want %q", name, string(got), want)
		}
	}

	// Go store uses its own XDG data file, never the old state dir.
	store := config.StorePath()
	wantStore := filepath.Join(home, ".local", "share", "gitts", "gitts.db")
	if store != wantStore {
		t.Fatalf("store path = %q, want %q", store, wantStore)
	}
	if filepath.Dir(store) == stateDir {
		t.Fatalf("store dir must not be old bash state dir: %s", filepath.Dir(store))
	}
}
