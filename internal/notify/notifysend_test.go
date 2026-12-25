package notify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/testutil"
)

func writeFakeNotifySend(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "notify-send")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := os.Getenv("PATH")
	t.Setenv("PATH", dir+":"+old)
	return path
}

func TestNotifySendBackendOldVersionNoActions(t *testing.T) {
	testutil.Isolate(t)
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.7.9'; exit 0; fi\necho ok\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	if b.actions {
		t.Fatal("expected actions disabled for old version")
	}
}

func TestNotifySendBackendActionParsingAndHostileText(t *testing.T) {
	testutil.Isolate(t)
	out := filepath.Join(t.TempDir(), "args.txt")
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.8.3'; exit 0; fi\nprintf '%s\\n' \"$@\" > "+out+"\necho default\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	b.timeout = 2 * time.Second
	events := make(chan Event, 1)
	b.OnEvent(func(ev Event) { events <- ev })
	title := "--evil\n-title"
	body := "line1\nline2 --action=oops"
	_, err = b.Show(context.Background(), Card{Key: "k1", Summary: title, Body: body, Actions: []string{"default", "Open", "read", "Mark read"}, Icon: "", TimeoutMS: 1000})
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	select {
	case ev := <-events:
		if ev.Action != "default" || ev.Key != "k1" {
			t.Fatalf("event=%+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for action")
	}
	data, _ := os.ReadFile(out)
	args := string(data)
	// hostile title/body must appear only after --
	idx := strings.Index(args, "--\n")
	if idx < 0 {
		t.Fatalf("missing -- separator: %q", args)
	}
	before := args[:idx]
	after := args[idx:]
	if strings.Contains(before, "--evil") || strings.Contains(before, "line2") {
		t.Fatalf("hostile text leaked before --: %q", args)
	}
	if !strings.Contains(after, "--evil") || !strings.Contains(after, "line2 --action=oops") {
		t.Fatalf("text missing after --: %q", args)
	}
}

func TestNotifySendBackendTimeout(t *testing.T) {
	testutil.Isolate(t)
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.8.3'; exit 0; fi\nsleep 5\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	b.timeout = 100 * time.Millisecond
	_, err = b.Show(context.Background(), Card{Summary: "s", Body: "b"})
	if err != nil {
		t.Fatalf("Show should return immediately: %v", err)
	}
	// give goroutine time to hit timeout
	time.Sleep(300 * time.Millisecond)
}
