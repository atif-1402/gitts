package poller

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

func TestSourcePollerQuietBaselineThenTransitions(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// First fetch: PR is open / CI pending. Must NOT notify.
	step := 0
	p := NewSourcePoller(model.SourceMyPR, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step++
		switch step {
		case 1:
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#1", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T", WebURL: "u", UpdatedAt: time.Now().UTC(), Unread: true}, State: "open", CIStatus: "pending", CommentCount: 0}}, nil
		case 2:
			// CI failed transition
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#1", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T", WebURL: "u", UpdatedAt: time.Now().UTC(), Unread: true}, State: "open", CIStatus: "failure", CommentCount: 0}}, nil
		default:
			// merged transition
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#1", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T", WebURL: "u", UpdatedAt: time.Now().UTC(), Unread: true}, State: "merged", CIStatus: "failure", CommentCount: 0}}, nil
		}
	}), st, slog.New(slog.DiscardHandler))

	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll1: %v", err)
	}
	if !res.FirstFetch || len(res.New) != 0 {
		t.Fatalf("first fetch should be quiet baseline, got first=%v new=%d", res.FirstFetch, len(res.New))
	}

	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll2: %v", err)
	}
	if res.FirstFetch || len(res.New) != 1 || res.New[0].Reason != "ci_failed" {
		t.Fatalf("expected ci_failed, got %+v", res.New)
	}

	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll3: %v", err)
	}
	if len(res.New) != 1 || res.New[0].Reason != "merged" {
		t.Fatalf("expected merged, got %+v", res.New)
	}
}

func TestReviewRequestAppearanceAfterBaseline(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	step := 0
	p := NewSourcePoller(model.SourceReviewRequest, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step++
		if step == 1 {
			return []ghapi.WatchedItem{}, nil // baseline: no requests
		}
		return []ghapi.WatchedItem{{Item: model.Item{Key: "review_request:o/r#9", Source: model.SourceReviewRequest, Kind: model.KindPullRequest, Repo: "o/r", Number: 9, Title: "Review me", WebURL: "u", UpdatedAt: time.Now().UTC(), Unread: true}, State: "open"}}, nil
	}), st, slog.New(slog.DiscardHandler))

	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll1: %v", err)
	}
	if !res.FirstFetch || len(res.New) != 0 {
		t.Fatalf("first fetch should be quiet, got %+v", res)
	}
	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll2: %v", err)
	}
	if len(res.New) != 1 || res.New[0].Reason != "review_requested" {
		t.Fatalf("expected review_requested, got %+v", res.New)
	}
}
