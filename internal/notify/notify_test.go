package notify

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/model"
)

type fakeNotifServer struct {
	mu    sync.Mutex
	calls []notifyCall
	next  uint32
	conn  *dbus.Conn
}

type notifyCall struct {
	AppName    string
	AppIcon    string
	ReplacesID uint32
	Summary    string
	Body       string
	Actions    []string
	Hints      map[string]dbus.Variant
	Expire     int32
}

func (f *fakeNotifServer) Notify(appName string, replacesID uint32, appIcon, summary, body string, actions []string, hints map[string]dbus.Variant, expireTimeout int32) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	f.calls = append(f.calls, notifyCall{
		AppName:    appName,
		AppIcon:    appIcon,
		ReplacesID: replacesID,
		Summary:    summary,
		Body:       body,
		Actions:    append([]string{}, actions...),
		Hints:      hints,
		Expire:     expireTimeout,
	})
	return f.next, nil
}

func (f *fakeNotifServer) CloseNotification(_ uint32) *dbus.Error { return nil }

func (f *fakeNotifServer) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"persistence", "body", "actions", "icon-static"}, nil
}

func (f *fakeNotifServer) GetServerInformation() (string, string, string, string, *dbus.Error) {
	return "fake-notify", "gitts-test", "1.0", "1.2", nil
}

func (f *fakeNotifServer) Calls() []notifyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]notifyCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeNotifServer) EmitAction(id uint32, action string) error {
	f.mu.Lock()
	conn := f.conn
	f.mu.Unlock()
	return conn.Emit(notifPath, notifIface+".ActionInvoked", id, action)
}

func (f *fakeNotifServer) EmitClosed(id uint32, reason uint32) error {
	f.mu.Lock()
	conn := f.conn
	f.mu.Unlock()
	return conn.Emit(notifPath, notifIface+".NotificationClosed", id, reason)
}

func startPrivateBus(t *testing.T) (addr string, cleanup func()) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not installed")
	}
	dir := t.TempDir()
	cmd := exec.Command("dbus-daemon", "--session", "--print-address=1", "--nofork", "--address=unix:path="+filepath.Join(dir, "bus"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dbus-daemon: %v", err)
	}
	// Read the first line (address).
	buf := make([]byte, 4096)
	n, err := stdout.Read(buf)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("read dbus address: %v", err)
	}
	addr = strings.TrimSpace(string(buf[:n]))
	// Wait until the socket is connectable.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", strings.TrimPrefix(addr, "unix:path="), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cleanup = func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	return addr, cleanup
}

func startFakeServer(t *testing.T, addr string) *fakeNotifServer {
	t.Helper()
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatalf("connect fake server: %v", err)
	}
	f := &fakeNotifServer{conn: conn}
	if err := conn.Export(f, notifPath, notifIface); err != nil {
		t.Fatalf("export: %v", err)
	}
	// Also export Introspectable? not needed.
	reply, err := conn.RequestName(notifDest, dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Fatalf("request name: %v", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name reply = %v", reply)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return f
}

func TestNotifySendsExpectedDBusMessage(t *testing.T) {
	addr, stop := startPrivateBus(t)
	defer stop()
	fake := startFakeServer(t, addr)

	client, err := ConnectAddress(addr, testLogger())
	if err != nil {
		t.Fatalf("ConnectAddress: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Capabilities must reflect the fake server.
	caps := client.Capabilities()
	gotCaps := strings.Join(caps, ",")
	for _, want := range []string{"actions", "body", "icon-static", "persistence"} {
		if !client.Has(want) {
			t.Fatalf("missing capability %q, got [%s]", want, gotCaps)
		}
	}
	if info := client.Server(); info.Name != "fake-notify" {
		t.Fatalf("server name = %q, want fake-notify", info.Name)
	}

	iconPath := filepath.Join(t.TempDir(), "icon-abc.svg")
	if err := os.WriteFile(iconPath, []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	n := NewNotifier(client, &Sound{Enabled: false}, t.TempDir(), testLogger())
	cfg := config.Defaults()
	cfg.Notify.TimeoutMS = 15000
	cfg.Notify.MaxIndividual = 4
	cfg.Notify.OpenMarksRead = true
	cfg.Icons.Mode = "image"
	cfg.Sound.Enabled = false

	item := model.Item{
		Key:      "inbox:1:2026-01-01T00:00:00Z",
		Source:   model.SourceInbox,
		ThreadID: "T1",
		Kind:     model.KindIssue,
		Repo:     "atif-1402/gitts",
		Number:   1,
		Title:    "Glyph overlaps repo name",
		Reason:   "mention",
		WebURL:   "https://github.com/atif-1402/gitts/issues/1",
		Unread:   true,
	}
	res, err := n.Notify(context.Background(), *cfg, []model.Item{item})
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if res.Sent != 1 || res.Summarised {
		t.Fatalf("result = %+v", res)
	}

	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("got %d notify calls, want 1", len(calls))
	}
	c := calls[0]
	if c.AppName != "gitts" {
		t.Errorf("app_name = %q", c.AppName)
	}
	if c.Summary != "atif-1402/gitts" {
		t.Errorf("summary = %q", c.Summary)
	}
	wantBody := "issue · mention: Glyph overlaps repo name"
	if c.Body != wantBody {
		t.Errorf("body = %q, want %q", c.Body, wantBody)
	}
	// Actions: default/Open + read/Mark read + done/Done.
	wantActions := []string{"default", "Open", "read", "Mark read", "done", "Done"}
	if strings.Join(c.Actions, "|") != strings.Join(wantActions, "|") {
		t.Errorf("actions = %v, want %v", c.Actions, wantActions)
	}
	// mention is a priority reason by default, so the notifier uses the
	// longer priority timeout (section 6: "high priority ... longer timeout").
	if c.Expire != 60000 {
		t.Errorf("expire = %d, want 60000 (priority reason)", c.Expire)
	}
	if c.Hints["desktop-entry"].Value().(string) != "gitts" {
		t.Errorf("desktop-entry = %v", c.Hints["desktop-entry"].Value())
	}
	if c.Hints["x-gitts-key"].Value().(string) != item.Key {
		t.Errorf("x-gitts-key = %v", c.Hints["x-gitts-key"].Value())
	}
	if c.Hints["image-path"].Value().(string) == "" {
		t.Errorf("image-path missing: %v", c.Hints["image-path"].Value())
	}
	// body-markup is NOT in caps? our fake has "body" only, not "body-markup"
	// (matches this machine: "body" means body supported; body-markup absent).
	// The body we sent is plain text with no markup tags, which is correct.
	if strings.Contains(c.Body, "<") {
		t.Errorf("body contains markup but server lacks body-markup: %q", c.Body)
	}
}

func TestActionInvokedRoutesToHandler(t *testing.T) {
	addr, stop := startPrivateBus(t)
	defer stop()
	fake := startFakeServer(t, addr)

	client, err := ConnectAddress(addr, testLogger())
	if err != nil {
		t.Fatalf("ConnectAddress: %v", err)
	}
	defer func() { _ = client.Close() }()

	events := make(chan Event, 4)
	client.OnEvent(func(ev Event) { events <- ev })

	// Show a card so the client has an id->key mapping.
	id, err := client.Show(context.Background(), Card{
		Key:     "k1",
		Summary: "s",
		Body:    "b",
		Actions: []string{"default", "Open", "read", "Mark read"},
		Hints:   map[string]dbus.Variant{"x-gitts-key": dbus.MakeVariant("k1")},
	})
	if err != nil {
		t.Fatalf("Show: %v", err)
	}

	// Simulate a click (default action) and then Mark read.
	if err := fake.EmitAction(id, "default"); err != nil {
		t.Fatalf("EmitAction: %v", err)
	}
	ev := waitEvent(t, events)
	if ev.Action != "default" || ev.Key != "k1" || ev.ID != id {
		t.Fatalf("event = %+v", ev)
	}

	if err := fake.EmitAction(id, "read"); err != nil {
		t.Fatalf("EmitAction read: %v", err)
	}
	ev2 := waitEvent(t, events)
	if ev2.Action != "read" || ev2.Key != "k1" {
		t.Fatalf("event2 = %+v", ev2)
	}
}

func TestBurstSummarises(t *testing.T) {
	addr, stop := startPrivateBus(t)
	defer stop()
	fake := startFakeServer(t, addr)
	client, err := ConnectAddress(addr, testLogger())
	if err != nil {
		t.Fatalf("ConnectAddress: %v", err)
	}
	defer func() { _ = client.Close() }()

	n := NewNotifier(client, &Sound{Enabled: false}, t.TempDir(), testLogger())
	cfg := config.Defaults()
	cfg.Notify.MaxIndividual = 4
	cfg.Sound.Enabled = false
	cfg.Icons.Mode = "image"

	items := make([]model.Item, 0, 5)
	for i := 1; i <= 5; i++ {
		items = append(items, model.Item{
			Key:    fmt.Sprintf("k%d", i),
			Source: model.SourceInbox,
			Kind:   model.KindIssue,
			Repo:   "o/r",
			Number: i,
			Title:  fmt.Sprintf("Issue %d", i),
			Reason: "mention",
			Unread: true,
		})
	}
	res, err := n.Notify(context.Background(), *cfg, items)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if !res.Summarised || res.Sent != 1 {
		t.Fatalf("result = %+v, want summarised Sent=1", res)
	}

	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("got %d calls, want 1 summary", len(calls))
	}
	c := calls[0]
	if c.Summary != "gitts" {
		t.Errorf("summary = %q, want gitts", c.Summary)
	}
	if !strings.Contains(c.Body, "5 new GitHub notifications") {
		t.Errorf("body missing count: %q", c.Body)
	}
	// Summary actions: Open gitts + Open inbox.
	joined := strings.Join(c.Actions, "|")
	if !strings.Contains(joined, "default|Open gitts") || !strings.Contains(joined, "open_inbox|Open inbox") {
		t.Errorf("summary actions = %v", c.Actions)
	}
}

func TestFailedDBusFallsBackCleanly(t *testing.T) {
	// Nil client means no notification server: Notify must return an error,
	// not panic, and must not pretend it sent anything.
	n := NewNotifier(nil, &Sound{Enabled: false}, t.TempDir(), testLogger())
	cfg := config.Defaults()
	_, err := n.Notify(context.Background(), *cfg, []model.Item{{Key: "k1", Repo: "o/r", Kind: model.KindIssue, Title: "t", Reason: "mention"}})
	if err == nil {
		t.Fatal("expected error when D-Bus is unavailable")
	}
	if !strings.Contains(err.Error(), "D-Bus") && !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("error = %v", err)
	}

	// A bad address should fail ConnectAddress cleanly (error, no panic).
	_, err = ConnectAddress("unix:path=/tmp/definitely-not-a-gitts-bus", testLogger())
	if err == nil {
		t.Fatal("expected connect error")
	}
}

func TestChimeSynthesisesValidWAV(t *testing.T) {
	data, err := Chime(25)
	if err != nil {
		t.Fatalf("Chime: %v", err)
	}
	if string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("not a WAV header: %q %q", data[:4], data[8:12])
	}
	// 16-bit mono 44100Hz: bytes per second = 88200. 3 notes * 0.30s = 0.9s.
	pcmBytes := len(data) - 44
	if pcmBytes <= 0 {
		t.Fatalf("no pcm data")
	}
	// Sanity: duration around 0.9s.
	dur := float64(pcmBytes) / float64(sampleRate*channels*2)
	if dur < 0.8 || dur > 1.0 {
		t.Fatalf("duration = %.3fs, want ~0.9s", dur)
	}
	// Volume 25 => peak amplitude is 10% of full scale (0.4 * 25/100 = 0.1).
	// Find peak sample.
	peak := 0
	for i := 44; i+2 <= len(data); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(data[i:])))
		if v < 0 {
			v = -v
		}
		if v > peak {
			peak = v
		}
	}
	// Full scale is 32767. 10% with harmonics should land roughly 2000-5000.
	if peak < 1500 || peak > 7000 {
		t.Fatalf("peak sample = %d, want roughly 2000-5000 for volume 25", peak)
	}

	// Volume 0 => silent.
	silent, err := Chime(0)
	if err != nil {
		t.Fatalf("Chime(0): %v", err)
	}
	for i := 44; i+2 <= len(silent); i += 2 {
		if binary.LittleEndian.Uint16(silent[i:]) != 0 {
			t.Fatalf("volume 0 produced non-zero sample at %d", i)
		}
	}
}

func TestDNDDetectsOn(t *testing.T) {
	d := DND{
		LookPath: func(string) (string, error) { return "/usr/bin/omarchy-shell", nil },
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) == 2 && args[0] == "notifications" && args[1] == "isDnd" {
				return []byte("on\n"), nil
			}
			return nil, errors.New("unexpected")
		},
		Timeout: time.Second,
	}
	if !d.On(context.Background()) {
		t.Fatal("expected DND on")
	}

	d.Run = func(_ context.Context, _ string, _ ...string) ([]byte, error) { return []byte("off\n"), nil }
	if d.On(context.Background()) {
		t.Fatal("expected DND off")
	}

	d.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	if d.On(context.Background()) {
		t.Fatal("missing omarchy-shell should mean not DND")
	}
}

func TestDNDDetectsEachPath(t *testing.T) {
	t.Run("omarchy-shell on", func(t *testing.T) {
		d := DND{
			LookPath: func(string) (string, error) { return "/usr/bin/omarchy-shell", nil },
			Run:      func(context.Context, string, ...string) ([]byte, error) { return []byte("on\n"), nil },
			Timeout:  time.Second,
		}
		st := d.Detect(context.Background())
		if !st.On || st.Source != "omarchy-quickshell" || st.Warning != "" {
			t.Fatalf("status = %+v", st)
		}
	})

	t.Run("omarchy-shell off", func(t *testing.T) {
		d := DND{
			LookPath: func(string) (string, error) { return "/usr/bin/omarchy-shell", nil },
			Run:      func(context.Context, string, ...string) ([]byte, error) { return []byte("off\n"), nil },
			Timeout:  time.Second,
		}
		st := d.Detect(context.Background())
		if st.On || st.Source != "omarchy-quickshell" {
			t.Fatalf("status = %+v", st)
		}
	})

	t.Run("target not found falls back to quiet.json", func(t *testing.T) {
		dir := t.TempDir()
		q := filepath.Join(dir, "quiet.json")
		if err := os.WriteFile(q, []byte(`{"dnd":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		d := DND{
			LookPath:  func(string) (string, error) { return "/usr/bin/omarchy-shell", nil },
			Run:       func(context.Context, string, ...string) ([]byte, error) { return []byte("Target not found.\n"), nil },
			QuietPath: q,
			Timeout:   time.Second,
		}
		st := d.Detect(context.Background())
		if !st.On || st.Source != "omarchy-quickshell" {
			t.Fatalf("status = %+v", st)
		}
	})

	t.Run("shell missing falls back to quiet.json", func(t *testing.T) {
		dir := t.TempDir()
		q := filepath.Join(dir, "quiet.json")
		if err := os.WriteFile(q, []byte(`{"dnd":false}`), 0o644); err != nil {
			t.Fatal(err)
		}
		d := DND{
			LookPath:  func(string) (string, error) { return "", errors.New("missing") },
			QuietPath: q,
		}
		st := d.Detect(context.Background())
		if st.On || st.Source != "omarchy-quickshell" || st.Warning != "" {
			t.Fatalf("status = %+v", st)
		}
	})

	t.Run("nothing works warns and treats as off", func(t *testing.T) {
		d := DND{
			LookPath:  func(string) (string, error) { return "", errors.New("missing") },
			QuietPath: filepath.Join(t.TempDir(), "nope.json"),
		}
		st := d.Detect(context.Background())
		if st.On || st.Source != "none" || st.Warning == "" {
			t.Fatalf("status = %+v", st)
		}
	})
}

func TestDNDDetectorsWithFakeBinaries(t *testing.T) {
	// Table tests using fake command runners (no real binaries needed).
	lookYes := func(string) (string, error) { return "/bin/fake", nil }
	lookNo := func(string) (string, error) { return "", errors.New("missing") }
	timeout := time.Second

	t.Run("freedesktop inhibited true", func(t *testing.T) {
		on, ok := detectFreedesktopInhibited(context.Background(), lookYes, func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("(<'true'>,)"), nil
		}, timeout)
		if !ok || !on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("freedesktop inhibited false", func(t *testing.T) {
		on, ok := detectFreedesktopInhibited(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("(<'false'>,)"), nil
		}, timeout)
		if !ok || on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("freedesktop missing", func(t *testing.T) {
		_, ok := detectFreedesktopInhibited(context.Background(), lookNo, nil, timeout)
		if ok {
			t.Fatal("expected not ok")
		}
	})
	t.Run("mako dnd", func(t *testing.T) {
		on, ok := detectMako(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("default\ndo-not-disturb\n"), nil
		}, timeout)
		if !ok || !on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("mako no dnd", func(t *testing.T) {
		on, ok := detectMako(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("default\n"), nil
		}, timeout)
		if !ok || on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("dunst paused", func(t *testing.T) {
		on, ok := detectDunst(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("true\n"), nil
		}, timeout)
		if !ok || !on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("dunst not paused", func(t *testing.T) {
		on, ok := detectDunst(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("false\n"), nil
		}, timeout)
		if !ok || on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("swaync dnd", func(t *testing.T) {
		on, ok := detectSwayNC(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("true\n"), nil
		}, timeout)
		if !ok || !on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("swaync not dnd", func(t *testing.T) {
		on, ok := detectSwayNC(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("false\n"), nil
		}, timeout)
		if !ok || on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("gnome banners off means dnd", func(t *testing.T) {
		on, ok := detectGNOME(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("false\n"), nil
		}, timeout)
		if !ok || !on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
	t.Run("gnome banners on", func(t *testing.T) {
		on, ok := detectGNOME(context.Background(), lookYes, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("true\n"), nil
		}, timeout)
		if !ok || on {
			t.Fatalf("on=%v ok=%v", on, ok)
		}
	})
}

func waitEvent(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event")
		return Event{}
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
}
