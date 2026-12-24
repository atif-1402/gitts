package ghapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// newTestClient builds a Client pointed at a fake server via absolute URLs
// (go-gh requests absolute http(s) URLs as given).
func newTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	c, err := New(Options{
		Host:  "github.com",
		Token: "test-token",
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, srv
}

// notificationsJSON is a two-item inbox page.
const notificationsJSON = `[
  {
    "id": "111",
    "unread": true,
    "reason": "mention",
    "updated_at": "2026-12-24T07:00:00Z",
    "subject": {"title": "Fix the flaky test", "url": "https://api.github.com/repos/o/r/issues/7", "type": "Issue"},
    "repository": {"full_name": "o/r", "name": "r", "owner": {"login": "o"}}
  },
  {
    "id": "222",
    "unread": true,
    "reason": "review_requested",
    "updated_at": "2026-12-24T06:50:00Z",
    "subject": {"title": "Add the widget", "url": "https://api.github.com/repos/o/r/pulls/42", "type": "PullRequest"},
    "repository": {"full_name": "o/r", "name": "r", "owner": {"login": "o"}}
  }
]`

func TestListNotificationsSendsConditionalHeadersAndParses(t *testing.T) {
	var gotIfNoneMatch, gotIfModifiedSince string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		gotIfModifiedSince = r.Header.Get("If-Modified-Since")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-v2"`)
		w.Header().Set("Last-Modified", "Wed, 24 Dec 2026 06:25:53 GMT")
		w.Header().Set("X-Poll-Interval", "60")
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4996")
		w.Header().Set("X-RateLimit-Reset", "1798160000")
		w.Header().Set("Link", `<https://api.github.com/notifications?page=2>; rel="next", <https://api.github.com/notifications?page=9>; rel="last"`)
		_, _ = io.WriteString(w, notificationsJSON)
	})
	c, srv := newTestClient(t, handler)

	page, err := c.ListNotifications(context.Background(), ListOptions{
		Page:         srv.URL + "/notifications",
		ETag:         `"etag-v1"`,
		LastModified: "Wed, 24 Dec 2026 06:25:53 GMT",
	})
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if gotIfNoneMatch != `"etag-v1"` {
		t.Errorf("If-None-Match = %q, want %q", gotIfNoneMatch, `"etag-v1"`)
	}
	if gotIfModifiedSince != "Wed, 24 Dec 2026 06:25:53 GMT" {
		t.Errorf("If-Modified-Since = %q", gotIfModifiedSince)
	}
	if page.NotModified {
		t.Error("NotModified = true for a 200")
	}
	if page.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d", page.StatusCode)
	}
	if page.PollInterval != 60*time.Second {
		t.Errorf("PollInterval = %v, want 60s", page.PollInterval)
	}
	if page.ETag != `"etag-v2"` {
		t.Errorf("ETag = %q", page.ETag)
	}
	if page.LastModified != "Wed, 24 Dec 2026 06:25:53 GMT" {
		t.Errorf("LastModified = %q", page.LastModified)
	}
	if page.RateLimit.Remaining != 4996 || page.RateLimit.Limit != 5000 {
		t.Errorf("RateLimit = %+v", page.RateLimit)
	}
	if want := "https://api.github.com/notifications?page=2"; page.NextPage != want {
		t.Errorf("NextPage = %q, want %q", page.NextPage, want)
	}
	if len(page.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(page.Items))
	}
	if page.Items[0].ID != "111" || page.Items[0].Reason != "mention" || !page.Items[0].Unread {
		t.Errorf("item 0 = %+v", page.Items[0])
	}
	if page.Items[1].Subject.Type != "PullRequest" {
		t.Errorf("item 1 subject type = %q", page.Items[1].Subject.Type)
	}
}

func TestListNotificationsNotModified(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"etag-v2"` {
			w.Header().Set("X-Poll-Interval", "45")
			w.Header().Set("X-RateLimit-Remaining", "4995")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-v2"`)
		_, _ = io.WriteString(w, `[]`)
	})
	c, srv := newTestClient(t, handler)

	page, err := c.ListNotifications(context.Background(), ListOptions{
		Page: srv.URL + "/notifications",
		ETag: `"etag-v2"`,
	})
	if err != nil {
		t.Fatalf("ListNotifications(304): %v", err)
	}
	if !page.NotModified {
		t.Error("NotModified = false, want true")
	}
	if page.PollInterval != 45*time.Second {
		t.Errorf("PollInterval = %v, want 45s (headers must survive the 304)", page.PollInterval)
	}
	if page.RateLimit.Remaining != 4995 {
		t.Errorf("RateLimit.Remaining = %d, want 4995", page.RateLimit.Remaining)
	}
	if len(page.Items) != 0 {
		t.Errorf("got %d items on a 304", len(page.Items))
	}
}

func TestListNotificationsFollowsPagination(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "2":
			_, _ = io.WriteString(w, `[{"id":"333","unread":false,"reason":"subscribed","updated_at":"2026-12-24T05:00:00Z","subject":{"title":"Old","type":"Issue"},"repository":{"full_name":"o/r"}}]`)
		default:
			w.Header().Set("Link", `<https://api.github.com/notifications?page=2>; rel="next"`)
			_, _ = io.WriteString(w, `[]`)
		}
	})
	c, srv := newTestClient(t, handler)

	first, err := c.ListNotifications(context.Background(), ListOptions{Page: srv.URL + "/notifications"})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if first.NextPage == "" {
		t.Fatal("page 1 did not advertise a next page")
	}
	// The Link header above is self-referential; rewrite it to the fake
	// server so page 2 is actually reachable.
	next := srv.URL + "/notifications?page=2"
	second, err := c.ListNotifications(context.Background(), ListOptions{Page: next})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].ID != "333" {
		t.Errorf("page 2 = %+v", second.Items)
	}
}

func TestListNotificationsRateLimited(t *testing.T) {
	reset := time.Now().Add(2 * time.Minute).Unix()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", itoa(reset))
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded"}`)
	})
	c, srv := newTestClient(t, handler)

	_, err := c.ListNotifications(context.Background(), ListOptions{Page: srv.URL + "/notifications"})
	if err == nil {
		t.Fatal("expected an error for a 403")
	}
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("error type = %T, want *RateLimitError: %v", err, err)
	}
	if rlErr.StatusCode != http.StatusForbidden {
		t.Errorf("StatusCode = %d", rlErr.StatusCode)
	}
	if rlErr.RateLimit.Remaining != 0 {
		t.Errorf("RateLimit.Remaining = %d", rlErr.RateLimit.Remaining)
	}
	if rlErr.RetryAt.IsZero() {
		t.Error("RetryAt is zero; the poller would spin")
	}
	if got := time.Until(rlErr.RetryAt); got < time.Minute || got > 3*time.Minute {
		t.Errorf("RetryAt is %v away, want about 2m", got)
	}
	if !isRateLimited(err) {
		t.Error("isRateLimited(err) = false")
	}
}

func TestListNotificationsRetryAfterWins(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "120")
		w.Header().Set("X-RateLimit-Reset", itoa(time.Now().Add(10*time.Minute).Unix()))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"message":"You have exceeded a secondary rate limit"}`)
	})
	c, srv := newTestClient(t, handler)

	_, err := c.ListNotifications(context.Background(), ListOptions{Page: srv.URL + "/notifications"})
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("error type = %T: %v", err, err)
	}
	if got := time.Until(rlErr.RetryAt); got < 110*time.Second || got > 125*time.Second {
		t.Errorf("RetryAt is %v away, want about 120s (Retry-After)", got)
	}
}

func TestListNotificationsServerError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"Server Error"}`)
	})
	c, srv := newTestClient(t, handler)

	_, err := c.ListNotifications(context.Background(), ListOptions{Page: srv.URL + "/notifications"})
	if err == nil {
		t.Fatal("expected an error for a 500")
	}
	if isRateLimited(err) {
		t.Error("a 500 must not be classified as rate limiting")
	}
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("error = %q, want it to mention HTTP 500", err)
	}
}

func TestListNotificationsBadToken(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
	})
	c, srv := newTestClient(t, handler)

	_, err := c.ListNotifications(context.Background(), ListOptions{Page: srv.URL + "/notifications"})
	var authErr *AuthError
	if !errors.As(err, &authErr) {
		t.Fatalf("error type = %T, want *AuthError: %v", err, err)
	}
	if !strings.Contains(authErr.Error(), "gh auth refresh") {
		t.Errorf("error = %q, want the fix command", authErr)
	}
}

func TestNotificationsPath(t *testing.T) {
	tests := []struct {
		name string
		opts ListOptions
		want string
	}{
		{"defaults", ListOptions{}, "notifications?per_page=50"},
		{"all", ListOptions{All: true}, "notifications?all=true&per_page=50"},
		{"per page capped at 50", ListOptions{PerPage: 200}, "notifications?per_page=50"},
		{"negative per page", ListOptions{PerPage: -3}, "notifications?per_page=50"},
		{
			name: "since is RFC3339 UTC",
			opts: ListOptions{Since: time.Date(2026, 12, 24, 7, 30, 0, 0, time.UTC)},
			want: "notifications?per_page=50&since=2026-12-24T07%3A30%3A00Z",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := notificationsPath(tt.opts); got != tt.want {
				t.Errorf("notificationsPath(%+v) = %q, want %q", tt.opts, got, tt.want)
			}
		})
	}
}

func TestNextLink(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{`<https://api.github.com/notifications?page=2>; rel="next"`, "https://api.github.com/notifications?page=2"},
		{`<https://api.github.com/notifications?page=1>; rel="prev", <https://api.github.com/notifications?page=2>; rel="next", <https://api.github.com/notifications?page=9>; rel="last"`, "https://api.github.com/notifications?page=2"},
		{`<https://api.github.com/notifications?page=9>; rel="last"`, ""},
		{`garbage`, ""},
	}
	for _, tt := range tests {
		if got := nextLink(tt.in); got != tt.want {
			t.Errorf("nextLink(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestBackoff(t *testing.T) {
	now := time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		attempt int
		rl      RateLimit
		want    time.Duration // 0 means "assert bounds instead"
	}{
		{
			name:    "Retry-After wins outright",
			attempt: 0,
			rl:      RateLimit{RetryAfter: 90 * time.Second},
			want:    90 * time.Second,
		},
		{
			name:    "rate limit reset in the future",
			attempt: 0,
			rl:      RateLimit{Reset: now.Add(2 * time.Minute)},
			want:    2 * time.Minute,
		},
		{
			name:    "reset in the past is ignored",
			attempt: 3,
			rl:      RateLimit{Reset: now.Add(-time.Minute)},
		},
		{
			name:    "exponential with jitter",
			attempt: 4,
			rl:      RateLimit{},
		},
		{
			name:    "absurd attempt is capped",
			attempt: 40,
			rl:      RateLimit{},
		},
		{
			name:    "negative attempt does not panic",
			attempt: -5,
			rl:      RateLimit{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Backoff(tt.attempt, tt.rl, now)
			if got <= 0 {
				t.Fatalf("Backoff = %v, want a positive duration", got)
			}
			if tt.want != 0 && got != tt.want {
				t.Errorf("Backoff = %v, want exactly %v", got, tt.want)
			}
			if got > maxBackoff {
				t.Errorf("Backoff = %v, want it capped at %v", got, maxBackoff)
			}
			if tt.name == "exponential with jitter" {
				// 2^4s = 16s, jittered into [1s, 16s]
				if got < time.Second || got > 16*time.Second {
					t.Errorf("Backoff = %v, want it in [1s, 16s]", got)
				}
			}
		})
	}
}

// TestBackoffJitterVaries proves the jitter is real: two identical attempts
// must not always produce the same wait (a synchronised fleet of clients
// would hammer GitHub together).
func TestBackoffJitterVaries(t *testing.T) {
	now := time.Now()
	seen := map[time.Duration]bool{}
	for i := 0; i < 20; i++ {
		seen[Backoff(6, RateLimit{}, now)] = true
	}
	if len(seen) < 2 {
		t.Errorf("20 attempts produced %d distinct waits; jitter is not working", len(seen))
	}
}

func TestPollIntervalFrom(t *testing.T) {
	fallback := 90 * time.Second
	tests := []struct {
		header string
		want   time.Duration
	}{
		{"60", 60 * time.Second},
		{"1", time.Second},
		{"", fallback},
		{"nonsense", fallback},
		{"-5", fallback},
		{"0", fallback},
	}
	for _, tt := range tests {
		h := http.Header{}
		if tt.header != "" {
			h.Set("X-Poll-Interval", tt.header)
		}
		if got := pollIntervalFrom(h, fallback); got != tt.want {
			t.Errorf("pollIntervalFrom(%q) = %v, want %v", tt.header, got, tt.want)
		}
	}
}

func TestRateLimitFrom(t *testing.T) {
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "5000")
	h.Set("X-RateLimit-Remaining", "42")
	h.Set("X-RateLimit-Reset", "1798160000")
	h.Set("Retry-After", "30")
	rl := rateLimitFrom(h)
	if rl.Limit != 5000 || rl.Remaining != 42 {
		t.Errorf("limit/remaining = %d/%d", rl.Limit, rl.Remaining)
	}
	if !rl.Reset.Equal(time.Unix(1798160000, 0)) {
		t.Errorf("Reset = %v", rl.Reset)
	}
	if rl.RetryAfter != 30*time.Second {
		t.Errorf("RetryAfter = %v", rl.RetryAfter)
	}
}

// TestNewRequiresToken scrubs the environment so no token can be found, then
// expects a clear error instead of a nil client.
func TestNewRequiresToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_PATH", "/nonexistent/gh")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	_, err := New(Options{Host: "github.com"})
	if err == nil {
		t.Fatal("New() with no token anywhere succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "gh auth login") {
		t.Errorf("error = %q, want the fix command", err)
	}
}

func TestNewRejectsEmptyHostGracefully(t *testing.T) {
	c, err := New(Options{Host: "", Token: "t"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.Host() != "github.com" {
		t.Errorf("Host() = %q, want github.com", c.Host())
	}
}

// itoa is a tiny helper so the tests do not pull in strconv for one call.
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
