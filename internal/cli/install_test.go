package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateOldBashScript(t *testing.T) {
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
