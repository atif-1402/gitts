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

func TestNotifySendBackendReplaceID(t *testing.T) {
	testutil.Isolate(t)
	out := filepath.Join(t.TempDir(), "args.txt")
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.8.3'; exit 0; fi\nprintf '%s\\n' \"$@\" > "+out+"\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	b.timeout = 2 * time.Second
	_, err = b.Show(context.Background(), Card{Summary: "s", Body: "b", Replaces: 42})
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(out)
		if strings.Contains(string(data), "--replace-id") {
			if !strings.Contains(string(data), "42") {
				t.Fatalf("replace id value missing: %s", string(data))
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _ := os.ReadFile(out)
	t.Fatalf("expected --replace-id in args, got: %s", string(data))
}

func TestNotifySendBackendReplaceIDSkippedWhenUnsupported(t *testing.T) {
	testutil.Isolate(t)
	out := filepath.Join(t.TempDir(), "args.txt")
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.7.9'; exit 0; fi\nprintf '%s\\n' \"$@\" > "+out+"\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	b.timeout = 2 * time.Second
	_, err = b.Show(context.Background(), Card{Summary: "s", Body: "b", Replaces: 42})
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	data, _ := os.ReadFile(out)
	if strings.Contains(string(data), "--replace-id") {
		t.Fatalf("replace-id should be skipped for old version: %s", string(data))
	}
}

func TestNotifySendSemaphoreBound(t *testing.T) {
	testutil.Isolate(t)
	// Script blocks until gate file exists.
	gate := filepath.Join(t.TempDir(), "gate")
	writeFakeNotifySend(t, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'notify-send 0.8.3'; exit 0; fi\nwhile [ ! -f "+gate+" ]; do sleep 0.05; done\nexit 0\n")
	b, err := NewNotifySendBackend(testLogger())
	if err != nil {
		t.Fatalf("NewNotifySendBackend: %v", err)
	}
	b.timeout = 5 * time.Second
	for i := 0; i < 16; i++ {
		if _, err := b.Show(context.Background(), Card{Summary: "s", Body: "b"}); err != nil {
			t.Fatalf("show %d: %v", i, err)
		}
	}
	// 17th should block until one slot is released.
	done := make(chan error, 1)
	go func() {
		_, err := b.Show(context.Background(), Card{Summary: "s", Body: "b"})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("17th should have blocked, but returned err=%v", err)
	case <-time.After(200 * time.Millisecond):
		// still blocked — good
	}
	// Release one slot by letting running scripts finish.
	if err := os.WriteFile(gate, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("17th returned err: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("17th did not unblock after release")
	}
}
