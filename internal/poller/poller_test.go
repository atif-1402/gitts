package poller

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

// fakeAPI serves a canned inbox and records the requests it saw. The handler
// runs on the server's goroutine, so every field is guarded by mu.
type fakeAPI struct {
	mu     sync.Mutex
	srv    *httptest.Server
	status int
	body   string
	etag   string
	polls  int
	fail   bool // when true, every request fails at the transport level
}

// serve sets what the fake returns from now on.
func (f *fakeAPI) serve(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

// setFail makes every subsequent request die at the transport level.
func (f *fakeAPI) setFail(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = fail
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{status: http.StatusOK, body: `[]`, etag: `"v1"`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.polls++
		status, body, fail, etag := f.status, f.body, f.fail, f.etag
		f.mu.Unlock()

		if fail {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer is not a hijacker")
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close() // drop the connection: a transport-level failure
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("X-Poll-Interval", "60")
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4900")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// client points a real ghapi.Client at the fake server. go-gh builds its
// base URL from the host, so the transport rewrites only the scheme and
// host, leaving the path and query exactly as the live API would see them.
func (f *fakeAPI) client(t *testing.T) *ghapi.Client {
	t.Helper()
	base := http.DefaultTransport
	rewrite := &rewriteTransport{to: f.srv.URL, base: base}
	c, err := ghapi.New(ghapi.Options{
		Host:      "github.com",
		Token:     "test-token",
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Transport: rewrite,
	})
	if err != nil {
		t.Fatalf("ghapi.New: %v", err)
	}
	return c
}

// rewriteTransport redirects every request to the fake server.
type rewriteTransport struct {
	to   string
	base http.RoundTripper
}

func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u, err := http.NewRequestWithContext(req.Context(), req.Method, rt.to+req.URL.Path+"?"+req.URL.RawQuery, req.Body)
	if err != nil {
		return nil, err
	}
	u.Header = req.Clone(req.Context()).Header
	u.ContentLength = req.ContentLength
	return rt.base.RoundTrip(u)
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

const inboxTwo = `[
  {
    "id": "111",
    "unread": true,
    "reason": "mention",
    "updated_at": "2026-12-24T07:00:00Z",
    "subject": {"title": "Fix the flaky test", "url": "https://api.github.com/repos/o/r/issues/7", "type": "Issue"},
    "repository": {"full_name": "o/r"}
  },
  {
    "id": "222",
    "unread": true,
    "reason": "review_requested",
    "updated_at": "2026-12-24T06:50:00Z",
    "subject": {"title": "Add the widget", "url": "https://api.github.com/repos/o/r/pulls/42", "type": "PullRequest"},
    "repository": {"full_name": "o/r"}
  }
]`

// TestFirstFetchIsQuiet is the core rule: the first successful fetch stores
// everything but must not produce a single notification.
func TestFirstFetchIsQuiet(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, inboxTwo)

	p := New(f.client(t), newStore(t), quietLog())
	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if !res.FirstFetch {
		t.Error("FirstFetch = false, want true")
	}
	if len(res.New) != 0 {
		t.Errorf("first fetch reported %d new items, want 0: %+v", len(res.New), res.New)
	}
	if res.Fetched != 2 {
		t.Errorf("Fetched = %d, want 2", res.Fetched)
	}
	if res.Interval != 60*time.Second {
		t.Errorf("Interval = %v, want 60s", res.Interval)
	}

	// The items really are stored, and the baseline is initialised.
	s := newStoreWith(t, p)
	n, err := s.Count(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if n != 2 {
		t.Errorf("stored %d items, want 2", n)
	}
	b, err := s.GetBaseline(context.Background(), model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if !b.Initialised() {
		t.Error("baseline not initialised after a successful fetch")
	}
	if b.ETag != `"v1"` {
		t.Errorf("baseline ETag = %q, want %q", b.ETag, `"v1"`)
	}
}

// TestFailedFirstFetchDoesNotBaseline is the acceptance test from section 14:
// a failed first fetch must not mark the baseline, so nothing is lost.
func TestFailedFirstFetchDoesNotBaseline(t *testing.T) {
	f := newFakeAPI(t)
	f.setFail(true)

	s := newStore(t)
	p := New(f.client(t), s, quietLog())

	if _, err := p.Poll(context.Background()); err == nil {
		t.Fatal("Poll succeeded against a dead server, want an error")
	}

	b, err := s.GetBaseline(context.Background(), model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if b.Initialised() {
		t.Fatal("a failed first fetch initialised the baseline: the first batch would be silenced forever")
	}
	if b.ETag != "" {
		t.Errorf("a failed fetch stored an ETag: %q", b.ETag)
	}
	n, err := s.Count(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if n != 0 {
		t.Errorf("a failed fetch stored %d items, want 0", n)
	}

	// The retry must then behave like a first fetch: quiet, but stored.
	f.setFail(false)
	f.serve(http.StatusOK, inboxTwo)
	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("retry Poll: %v", err)
	}
	if !res.FirstFetch {
		t.Error("retry FirstFetch = false, want true")
	}
	if len(res.New) != 0 {
		t.Errorf("retry reported %d new items, want 0", len(res.New))
	}
	n, _ = s.Count(context.Background(), store.Filter{})
	if n != 2 {
		t.Errorf("retry stored %d items, want 2", n)
	}
	b, _ = s.GetBaseline(context.Background(), model.SourceInbox)
	if !b.Initialised() {
		t.Error("retry did not initialise the baseline")
	}
}

// TestFailedFetchDoesNotAdvanceBaseline: after the baseline exists, a failed
// fetch must leave the validators alone so the next success is a full 200.
func TestFailedFetchDoesNotAdvanceBaseline(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, inboxTwo)
	s := newStore(t)
	p := New(f.client(t), s, quietLog())

	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}
	before, err := s.GetBaseline(context.Background(), model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}

	f.setFail(true)
	if _, err := p.Poll(context.Background()); err == nil {
		t.Fatal("Poll succeeded against a dead server")
	}
	after, err := s.GetBaseline(context.Background(), model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if after.ETag != before.ETag || after.LastModified != before.LastModified {
		t.Errorf("baseline moved on failure: %+v -> %+v", before, after)
	}
	if !after.InitialisedAt.Equal(before.InitialisedAt) {
		t.Errorf("initialised_at moved on failure: %v -> %v", before.InitialisedAt, after.InitialisedAt)
	}
}

// TestNotModifiedProducesNoChanges: a 304 after the baseline must report no
// changes and must not rewrite the baseline.
func TestNotModifiedProducesNoChanges(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, inboxTwo)
	s := newStore(t)
	p := New(f.client(t), s, quietLog())

	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}
	before, _ := s.GetBaseline(context.Background(), model.SourceInbox)

	f.serve(http.StatusNotModified, "")

	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("304 Poll: %v", err)
	}
	if !res.NotModified {
		t.Error("NotModified = false, want true")
	}
	if len(res.New) != 0 || res.Fetched != 0 {
		t.Errorf("304 reported changes: %+v", res)
	}
	if res.FirstFetch {
		t.Error("a 304 must not be treated as a first fetch")
	}
	after, _ := s.GetBaseline(context.Background(), model.SourceInbox)
	if after.ETag != before.ETag {
		t.Errorf("baseline ETag moved on a 304: %q -> %q", before.ETag, after.ETag)
	}
}

// TestNewActivityAfterBaselineIsReported: once the baseline exists, genuinely
// new keys must be reported (this is what the notifier acts on).
func TestNewActivityAfterBaselineIsReported(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, `[
      {"id":"111","unread":true,"reason":"mention","updated_at":"2026-12-24T07:00:00Z",
       "subject":{"title":"Old","url":"https://api.github.com/repos/o/r/issues/7","type":"Issue"},
       "repository":{"full_name":"o/r"}}
    ]`)
	s := newStore(t)
	p := New(f.client(t), s, quietLog())

	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}

	// A new notification arrives: new id, so a new key.
	f.serve(http.StatusOK, `[
      {"id":"111","unread":true,"reason":"mention","updated_at":"2026-12-24T07:00:00Z",
       "subject":{"title":"Old","url":"https://api.github.com/repos/o/r/issues/7","type":"Issue"},
       "repository":{"full_name":"o/r"}},
      {"id":"333","unread":true,"reason":"mention","updated_at":"2026-12-24T07:05:00Z",
       "subject":{"title":"Fresh","url":"https://api.github.com/repos/o/r/issues/9","type":"Issue"},
       "repository":{"full_name":"o/r"}}
    ]`)
	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("second Poll: %v", err)
	}
	if res.FirstFetch {
		t.Error("second fetch was treated as the first")
	}
	if len(res.New) != 1 {
		t.Fatalf("New = %+v, want exactly the one new item", res.New)
	}
	if res.New[0].ThreadID != "333" {
		t.Errorf("new item = %+v, want thread 333", res.New[0])
	}

	// One row per thread: 111 must still be there exactly once.
	n, err := s.Count(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if n != 2 {
		t.Errorf("stored %d items, want 2 (one per thread)", n)
	}
}

// TestUpdatedThreadKeepsOneRow: a thread whose updated_at moves must produce
// a new key, and the old row must be gone (section 5).
func TestUpdatedThreadKeepsOneRow(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, `[
      {"id":"111","unread":true,"reason":"mention","updated_at":"2026-12-24T07:00:00Z",
       "subject":{"title":"v1","url":"https://api.github.com/repos/o/r/issues/7","type":"Issue"},
       "repository":{"full_name":"o/r"}}
    ]`)
	s := newStore(t)
	p := New(f.client(t), s, quietLog())
	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}

	f.serve(http.StatusOK, `[
      {"id":"111","unread":true,"reason":"comment","updated_at":"2026-12-24T07:20:00Z",
       "subject":{"title":"v2","url":"https://api.github.com/repos/o/r/issues/7","type":"Issue"},
       "repository":{"full_name":"o/r"}}
    ]`)
	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatalf("second Poll: %v", err)
	}

	items, err := s.ListItems(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d rows for one thread, want 1", len(items))
	}
	if items[0].Title != "v2" {
		t.Errorf("Title = %q, want the updated title", items[0].Title)
	}
	if items[0].Reason != "comment" {
		t.Errorf("Reason = %q, want comment", items[0].Reason)
	}
	if got := model.InboxKey("111", mustParse(t, "2026-12-24T07:20:00Z")); items[0].Key != got {
		t.Errorf("Key = %q, want %q (the new key, not the old)", items[0].Key, got)
	}
}

// TestRateLimitedErrorPropagates: a 403 must arrive as a *RateLimitError so
// the daemon can sleep until the reset instead of retrying hard.
func TestRateLimitedErrorPropagates(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusForbidden, `{"message":"API rate limit exceeded"}`)

	p := New(f.client(t), newStore(t), quietLog())
	_, err := p.Poll(context.Background())
	if !IsRateLimited(err) {
		t.Fatalf("err = %v (%T), want a rate limit error", err, err)
	}
}

// TestPollFailsWhenStoreIsClosed proves the store error is not swallowed.
func TestPollFailsWhenStoreIsClosed(t *testing.T) {
	f := newFakeAPI(t)
	f.serve(http.StatusOK, inboxTwo)
	s := newStore(t)
	p := New(f.client(t), s, quietLog())
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := p.Poll(context.Background()); err == nil {
		t.Fatal("Poll with a closed store succeeded, want an error")
	}
}

// helpers.

// newStoreWith returns the store a poller was built with; Poller keeps it
// private, so tests that need it build both from one store.
func newStoreWith(t *testing.T, p *Poller) *store.Store {
	t.Helper()
	if p.store == nil {
		t.Fatal("poller has no store")
	}
	return p.store
}

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return ts
}
