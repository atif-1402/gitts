// Package poller fetches notifications on a schedule and diffs them against
// what is already stored. The rule that matters most: only a completely
// successful fetch may change the baseline, so a failed first fetch can never
// make the first batch of notifications look like quiet background (section 5).
package poller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

// Client is what the poller needs from the GitHub API; *ghapi.Client
// satisfies it, and tests use a fake.
type Client interface {
	ListNotifications(ctx context.Context, opts ghapi.ListOptions) (*ghapi.NotificationsPage, error)
	Host() string
}

// Result reports what one poll did, for logging and for tests.
type Result struct {
	Fetched     int           // items on the page
	New         []model.Item  // keys we had never seen (after a successful baseline)
	Updated     []model.Item  // existing keys whose updated_at moved
	NotModified bool          // GitHub said 304
	FirstFetch  bool          // this was the quiet baseline, nothing should notify
	Interval    time.Duration // how long to wait before the next poll
	RateLimit   ghapi.RateLimit
}

// Poller polls one source.
type Poller struct {
	client Client
	store  *store.Store
	log    *slog.Logger
	failed bool // the previous attempt failed; the next success is not new
}

// New builds a Poller.
func New(client Client, s *store.Store, log *slog.Logger) *Poller {
	if log == nil {
		log = slog.Default()
	}
	return &Poller{client: client, store: s, log: log}
}

// Poll fetches the inbox once, stores it on success and returns what changed.
// The context carries the caller's timeout; the poller does not set one.
func (p *Poller) Poll(ctx context.Context) (*Result, error) {
	baseline, err := p.store.GetBaseline(ctx, model.SourceInbox)
	if err != nil {
		return nil, fmt.Errorf("read baseline: %w", err)
	}

	page, err := p.client.ListNotifications(ctx, ghapi.ListOptions{
		All:          true, // history view needs read items too
		PerPage:      50,
		ETag:         baseline.ETag,
		LastModified: baseline.LastModified,
	})
	if err != nil {
		// The baseline is deliberately untouched: a failed fetch must never
		// look like "nothing new" (section 5).
		p.failed = true
		return nil, err
	}

	// wasFailed is true when the previous attempt failed: the caller may have
	// been blind to changes, so this fetch reports everything as new.
	wasFailed := p.failed

	result := &Result{
		NotModified: page.NotModified,
		Interval:    page.PollInterval,
		RateLimit:   page.RateLimit,
	}
	if page.NotModified {
		// 304: nothing changed. The baseline's validators stay as they are,
		// and a 304 after a failure still does not establish the quiet
		// baseline: we never saw the items.
		p.failed = false
		return result, nil
	}

	items := make([]model.Item, 0, len(page.Items))
	for _, n := range page.Items {
		items = append(items, ghapi.ToItem(n, p.client.Host()))
	}
	result.Fetched = len(items)

	// Diff against what we already know, so the caller can decide what to
	// notify about.
	existing, err := p.store.KeySet(ctx, model.SourceInbox)
	if err != nil {
		p.failed = true
		return nil, fmt.Errorf("read existing keys: %w", err)
	}
	for _, it := range items {
		if !existing[it.Key] || wasFailed {
			result.New = append(result.New, it)
		}
		// Same key without a preceding failure: the upsert refreshes the
		// mutable fields only.
	}

	if err := p.store.UpsertItems(ctx, items); err != nil {
		p.failed = true
		return nil, fmt.Errorf("store inbox: %w", err)
	}

	// The quiet baseline: the first successful fetch marks "what was already
	// here" and must not notify about any of it.
	if !baseline.Initialised() {
		result.FirstFetch = true
		result.New = nil
		result.Updated = nil
		p.log.Info("inbox baseline established",
			"items", len(items),
			"poll_interval", page.PollInterval)
	} else if wasFailed {
		p.log.Info("recovering after a failed fetch", "items", len(items))
	}
	p.failed = false

	baseline.ETag = page.ETag
	baseline.LastModified = page.LastModified
	if page.PollInterval > 0 {
		baseline.PollInterval = page.PollInterval
	}
	if !baseline.Initialised() {
		baseline.InitialisedAt = time.Now().UTC()
	}
	if err := p.store.SetBaseline(ctx, baseline); err != nil {
		return nil, fmt.Errorf("write baseline: %w", err)
	}
	return result, nil
}

// Backoff exposes the shared backoff policy so the daemon and tests agree.
func Backoff(attempt int, rl ghapi.RateLimit) time.Duration {
	return ghapi.Backoff(attempt, rl, time.Now())
}

// IsRateLimited reports whether err is GitHub telling us to stop.
func IsRateLimited(err error) bool {
	var rlErr *ghapi.RateLimitError
	return errors.As(err, &rlErr)
}
