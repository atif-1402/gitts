package poller

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
	"github.com/atif-1402/gitts/internal/transitions"
)

// SourceClient fetches watched items for a source.
type SourceClient interface {
	Fetch(ctx context.Context) ([]ghapi.WatchedItem, error)
}

// SourceFunc adapts a function to SourceClient.
type SourceFunc func(context.Context) ([]ghapi.WatchedItem, error)

// Fetch calls f.
func (f SourceFunc) Fetch(ctx context.Context) ([]ghapi.WatchedItem, error) { return f(ctx) }

// RefetchOne fetches a single watched item by repo and number when it is
// missing from a list result but exists in local snapshots.
type RefetchOne func(ctx context.Context, repo string, number int) (ghapi.WatchedItem, bool, error)

// SourcePoller polls a non-inbox source and detects transitions.
type SourcePoller struct {
	source  model.Source
	client  SourceClient
	store   *store.Store
	log     *slog.Logger
	refetch RefetchOne
}

// NewSourcePoller builds a poller for one M3 watched source.
func NewSourcePoller(source model.Source, client SourceClient, st *store.Store, log *slog.Logger) *SourcePoller {
	if log == nil {
		log = slog.Default()
	}
	return &SourcePoller{source: source, client: client, store: st, log: log}
}

// WithRefetch sets a refetcher for items missing from list results.
func (p *SourcePoller) WithRefetch(fn RefetchOne) *SourcePoller {
	p.refetch = fn
	return p
}

// SourceResult reports one source poll.
type SourceResult struct {
	Fetched    int
	New        []model.Item // items to notify about
	FirstFetch bool
}

// Poll fetches the source once, stores snapshots, and returns transitions.
// The first successful fetch is a quiet baseline (no events).
func (p *SourcePoller) Poll(ctx context.Context) (*SourceResult, error) {
	base, err := p.store.GetBaseline(ctx, p.source)
	if err != nil {
		return nil, fmt.Errorf("read baseline: %w", err)
	}
	items, err := p.client.Fetch(ctx)
	if err != nil {
		return nil, err
	}

	res := &SourceResult{Fetched: len(items), FirstFetch: !base.Initialised()}

	seen := map[string]bool{}
	for _, w := range items {
		seen[w.Item.Key] = true
		snap := transitions.Snapshot{State: w.State, ReviewDecision: w.ReviewDecision, CIStatus: w.CIStatus, CommentCount: w.CommentCount, AnswerID: w.AnswerID}
		oldRaw, had, err := p.store.GetSnapshot(ctx, w.Item.Key)
		if err != nil {
			return nil, err
		}
		if !res.FirstFetch {
			if had {
				old := transitions.ParseSnapshot(oldRaw)
				for _, ev := range transitions.Detect(old, snap, w.Item) {
					res.New = append(res.New, ev.Item)
				}
			} else {
				// New appearance after baseline.
				if p.source == model.SourceReviewRequest {
					it := w.Item
					it.Reason = "review_requested"
					res.New = append(res.New, it)
				}
				// For authored PRs/issues/discussions, a new appearance is not
				// itself a "meaningful transition" in the M3 list except being
				// newly watched; skip noisy first-seen events.
			}
		}
		if err := p.store.SetSnapshot(ctx, w.Item.Key, snap.String()); err != nil {
			return nil, err
		}
	}

	// Items previously seen but missing from this result: refetch real final state.
	// Never infer merged/closed from absence alone.
	if !res.FirstFetch && p.refetch != nil {
		keys, err := p.store.ListSnapshotKeys(ctx, string(p.source)+":")
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			if seen[key] {
				continue
			}
			repo, number, ok := parseSourceKey(key)
			if !ok {
				continue
			}
			w, found, err := p.refetch(ctx, repo, number)
			if err != nil {
				p.log.Warn("refetch missing watched item failed", "key", key, "err", err)
				continue
			}
			if !found {
				continue
			}
			snap := transitions.Snapshot{State: w.State, ReviewDecision: w.ReviewDecision, CIStatus: w.CIStatus, CommentCount: w.CommentCount, AnswerID: w.AnswerID}
			oldRaw, had, err := p.store.GetSnapshot(ctx, key)
			if err != nil {
				return nil, err
			}
			if had {
				old := transitions.ParseSnapshot(oldRaw)
				for _, ev := range transitions.Detect(old, snap, w.Item) {
					res.New = append(res.New, ev.Item)
				}
			}
			if err := p.store.SetSnapshot(ctx, key, snap.String()); err != nil {
				return nil, err
			}
			items = append(items, w)
		}
	}

	if err := p.store.UpsertItems(ctx, itemsAsModel(items)); err != nil {
		return nil, err
	}
	if err := p.store.SetBaseline(ctx, store.Baseline{Source: p.source, InitialisedAt: time.Now().UTC(), PollInterval: 5 * time.Minute}); err != nil {
		return nil, err
	}
	return res, nil
}

func itemsAsModel(ws []ghapi.WatchedItem) []model.Item {
	out := make([]model.Item, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.Item)
	}
	return out
}

func parseSourceKey(key string) (repo string, number int, ok bool) {
	// format: <source>:<owner/repo>#<number>
	i := strings.Index(key, ":")
	if i < 0 {
		return "", 0, false
	}
	rest := key[i+1:]
	j := strings.LastIndex(rest, "#")
	if j < 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[j+1:])
	if err != nil {
		return "", 0, false
	}
	return rest[:j], n, true
}
