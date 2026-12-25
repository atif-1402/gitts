package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/actions"
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/notify"
	"github.com/atif-1402/gitts/internal/poller"
	"github.com/atif-1402/gitts/internal/store"
	"github.com/atif-1402/gitts/internal/testutil"
)

type fakeNotifier struct {
	mu          sync.Mutex
	calls       [][]model.Item
	snoozeOvers []model.Item
	err         error
}

func (f *fakeNotifier) Notify(_ context.Context, _ config.Config, items []model.Item) (notify.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]model.Item, len(items))
	copy(cp, items)
	f.calls = append(f.calls, cp)
	if f.err != nil {
		return notify.Result{}, f.err
	}
	return notify.Result{Sent: len(items)}, nil
}

func (f *fakeNotifier) NotifySnoozeOver(_ context.Context, _ config.Config, it model.Item) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snoozeOvers = append(f.snoozeOvers, it)
	return f.err
}

func (f *fakeNotifier) SnoozeOvers() []model.Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.Item, len(f.snoozeOvers))
	copy(out, f.snoozeOvers)
	return out
}

func (f *fakeNotifier) Calls() [][]model.Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]model.Item, len(f.calls))
	copy(out, f.calls)
	return out
}

func TestSweepSnoozesNotifiesOnceAfterExpiry(t *testing.T) {
	testutil.Isolate(t)
	// Fake clock: no sleeps, deterministic expiry.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	it := model.Item{
		Key: "k1", Source: model.SourceInbox, ThreadID: "t1", Kind: model.KindIssue,
		Repo: "o/r", Number: 1, Title: "Bug", Reason: "mention", State: "open",
		WebURL: "https://github.com/o/r/issues/1", UpdatedAt: now, Unread: true,
	}
	if err := st.UpsertItems(ctx, []model.Item{it}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := st.Snooze(ctx, "k1", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("snooze: %v", err)
	}

	fn := &fakeNotifier{}
	cfg := config.Defaults()
	d := &Daemon{
		store:    st,
		notifier: fn,
		cfg:      cfg,
		log:      slog.Default(),
		nowFn:    func() time.Time { return now },
	}

	// Before expiry: no notification, timer would be armed to the future.
	d.sweepSnoozes(ctx)
	if got := fn.SnoozeOvers(); len(got) != 0 {
		t.Fatalf("early snooze overs = %d, want 0", len(got))
	}
	dur, ok := d.nextSnoozeDuration(ctx)
	if !ok || dur != 10*time.Minute {
		t.Fatalf("next snooze = (%v, %v), want (10m, true)", dur, ok)
	}

	// Advance past expiry: one "Snooze over" notification, then snooze cleared.
	now = now.Add(11 * time.Minute)
	d.sweepSnoozes(ctx)
	got := fn.SnoozeOvers()
	if len(got) != 1 {
		t.Fatalf("snooze overs = %d, want 1", len(got))
	}
	if got[0].Key != "k1" || got[0].Title != "Bug" {
		t.Fatalf("snooze over item = %+v", got[0])
	}

	// Re-arm after clear: nothing left to schedule.
	if _, ok := d.nextSnoozeDuration(ctx); ok {
		t.Fatalf("expected no next snooze after clear")
	}

	// No duplicate notification on subsequent sweeps.
	d.sweepSnoozes(ctx)
	if got2 := fn.SnoozeOvers(); len(got2) != 1 {
		t.Fatalf("duplicate snooze overs = %d, want 1", len(got2))
	}
}

func TestSweepSnoozesRestartRearmsFromStore(t *testing.T) {
	testutil.Isolate(t)
	// Simulate: snooze was set, daemon stopped, time passed, new daemon starts.
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	it := model.Item{
		Key: "k2", Source: model.SourceInbox, ThreadID: "t2", Kind: model.KindIssue,
		Repo: "o/r", Number: 2, Title: "Restart bug", Reason: "mention", State: "open",
		WebURL: "https://github.com/o/r/issues/2", UpdatedAt: start, Unread: true,
	}
	if err := st.UpsertItems(ctx, []model.Item{it}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := st.Snooze(ctx, "k2", start.Add(10*time.Minute)); err != nil {
		t.Fatalf("snooze: %v", err)
	}

	// "Restart": new daemon instance, clock is now after expiry.
	fn := &fakeNotifier{}
	d := &Daemon{
		store:    st,
		notifier: fn,
		cfg:      config.Defaults(),
		log:      slog.Default(),
		nowFn:    func() time.Time { return start.Add(15 * time.Minute) },
	}
	d.sweepSnoozes(ctx) // startup sweep
	got := fn.SnoozeOvers()
	if len(got) != 1 || got[0].Key != "k2" {
		t.Fatalf("restart snooze overs = %+v, want k2 once", got)
	}
}

func notificationJSON(id, repo string, number int, title, reason string) string {
	now := time.Now().UTC().Format(time.RFC3339)
	return `{
  "id": "` + id + `",
  "unread": true,
  "reason": "` + reason + `",
  "updated_at": "` + now + `",
  "subject": {"title": "` + title + `", "url": "https://api.github.com/repos/` + repo + `/issues/` + fmt.Sprintf("%d", number) + `", "type": "Issue"},
  "repository": {"full_name": "` + repo + `"}
}`
}

func TestPollEmitsAndNotifierCalled(t *testing.T) {
	testutil.Isolate(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	var (
		mu    sync.Mutex
		calls int
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		w.Header().Set("X-Poll-Interval", "60")
		if c == 1 {
			_, _ = w.Write([]byte("[]")) // baseline
			return
		}
		_, _ = w.Write([]byte("[" + notificationJSON("100", "o/r", 1, "Hello", "mention") + "]"))
	}))
	defer srv.Close()

	gh, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("ghapi.New: %v", err)
	}
	fn := &fakeNotifier{}
	cfg := config.Defaults()
	d := &Daemon{
		log:      testLogger(),
		cfg:      cfg,
		cfgPath:  "/tmp/nope.toml",
		store:    st,
		poller:   poller.New(gh, st, testLogger()),
		notifier: fn,
		urlCache: ghapi.NewURLCache(time.Minute),
	}

	d.pollOnce(context.Background(), "test-baseline")
	if got := fn.Calls(); len(got) != 0 {
		t.Fatalf("baseline should not notify, got %d calls", len(got))
	}

	d.pollOnce(context.Background(), "test-new")
	got := fn.Calls()
	if len(got) != 1 || len(got[0]) != 1 {
		t.Fatalf("notify calls = %+v", got)
	}
	if got[0][0].Repo != "o/r" || got[0][0].Title != "Hello" {
		t.Fatalf("item = %+v", got[0][0])
	}
}

func TestDBusUnavailableKeepsPolling(t *testing.T) {
	testutil.Isolate(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	var (
		mu    sync.Mutex
		calls int
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		w.Header().Set("X-Poll-Interval", "60")
		switch c {
		case 1:
			_, _ = w.Write([]byte("[]")) // baseline
		case 2:
			_, _ = w.Write([]byte("[" + notificationJSON("200", "o/r", 2, "Hi", "mention") + "]"))
		default:
			_, _ = w.Write([]byte("[" + notificationJSON("200", "o/r", 2, "Hi", "mention") + "," + notificationJSON("201", "o/r", 3, "Yo", "mention") + "]"))
		}
	}))
	defer srv.Close()

	gh, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("ghapi.New: %v", err)
	}
	// notifier errors like a missing server: daemon should keep polling/storing.
	fn := &fakeNotifier{err: context.DeadlineExceeded}
	cfg := config.Defaults()
	d := &Daemon{
		log:      testLogger(),
		cfg:      cfg,
		cfgPath:  "/tmp/nope.toml",
		store:    st,
		poller:   poller.New(gh, st, testLogger()),
		notifier: fn,
		urlCache: ghapi.NewURLCache(time.Minute),
		// dbus is nil: unavailable
	}

	d.pollOnce(context.Background(), "baseline")
	d.pollOnce(context.Background(), "new-1")
	d.pollOnce(context.Background(), "new-2")

	items, err := st.ListItems(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("stored items = %d, want 2 (polling continued despite notify errors)", len(items))
	}
}

func TestActionRoutesToHandler(t *testing.T) {
	testutil.Isolate(t)
	// Real store + fake GitHub API: "read" action must PATCH and update store.
	var (
		mu     sync.Mutex
		method string
		path   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusResetContent)
	}))
	defer srv.Close()
	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	item := model.Item{Key: "kact@t", Source: model.SourceInbox, ThreadID: "T900", Kind: model.KindIssue, Repo: "o/r", Number: 9, Title: "x", Unread: true, UpdatedAt: time.Now().UTC(), WebURL: "https://github.com/o/r/issues/9"}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	cfg := config.Defaults()
	d := &Daemon{
		log:      testLogger(),
		cfg:      cfg,
		store:    st,
		client:   api,
		urlCache: ghapi.NewURLCache(time.Minute),
	}

	d.handleEvent(context.Background(), notify.Event{ID: 1, Key: item.Key, Action: notify.ActionRead})

	mu.Lock()
	gotM, gotP := method, path
	mu.Unlock()
	if gotM != http.MethodPatch || gotP != "/notifications/threads/T900" {
		t.Fatalf("api call = %s %s", gotM, gotP)
	}
	got, err := st.GetItem(context.Background(), item.Key)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if got.Unread {
		t.Fatalf("item still unread after read action")
	}
	_ = actions.Handler{} // ensure actions import is meaningful
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(ioDiscard{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
