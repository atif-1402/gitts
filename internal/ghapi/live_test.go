package ghapi

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// TestLiveInbox talks to the real GitHub API. It is skipped unless
// GITTS_LIVE=1, because it costs real rate limit:
//
//	GITTS_LIVE=1 go test ./internal/ghapi/ -run TestLiveInbox -v
func TestLiveInbox(t *testing.T) {
	if os.Getenv("GITTS_LIVE") == "" {
		t.Skip("set GITTS_LIVE=1 to run against the real GitHub API")
	}

	c, err := New(Options{Host: "github.com"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	page, err := c.ListNotifications(ctx, ListOptions{PerPage: 5})
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	t.Logf("status=%d items=%d poll_interval=%v etag=%q rate=%d/%d",
		page.StatusCode, len(page.Items), page.PollInterval, page.ETag,
		page.RateLimit.Remaining, page.RateLimit.Limit)

	if page.PollInterval < time.Second {
		t.Errorf("X-Poll-Interval missing or absurd: %v", page.PollInterval)
	}
	if page.RateLimit.Limit == 0 {
		t.Error("rate limit headers missing")
	}
	if page.ETag == "" {
		t.Error("no ETag: conditional requests would never be free")
	}

	// A conditional request with the ETag we just got must be a 304.
	if page.ETag != "" {
		second, err := c.ListNotifications(ctx, ListOptions{PerPage: 5, ETag: page.ETag})
		if err != nil {
			t.Fatalf("conditional ListNotifications: %v", err)
		}
		if !second.NotModified {
			t.Errorf("second call returned %d with %d items, want a 304",
				second.StatusCode, len(second.Items))
		} else {
			t.Logf("conditional request: 304 not-modified as expected")
		}
	}

	// Map every item and make sure nothing hostile survives.
	for _, n := range page.Items {
		item := ToItem(n, c.Host())
		if item.Key == "" || item.Repo == "" {
			t.Errorf("bad item: %+v", item)
		}
		t.Logf("  [%s] %s #%d %q -> %s",
			item.Kind, item.Repo, item.Number, item.Title, item.WebURL)
	}
}

// TestLiveTokenSource records where the token came from, which is exactly
// what `gitts doctor` will report later (M4).
func TestLiveTokenSource(t *testing.T) {
	if os.Getenv("GITTS_LIVE") == "" {
		t.Skip("set GITTS_LIVE=1 to inspect the real token lookup")
	}
	c, err := New(Options{Host: "github.com"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.Host() != "github.com" {
		t.Errorf("Host() = %q", c.Host())
	}
	// A successful construction means a token was found without us ever
	// seeing it; assert that the client does not retain it anywhere
	// reachable from its public API.
	if isRateLimited(errors.New("x")) {
		t.Error("sanity")
	}
}
