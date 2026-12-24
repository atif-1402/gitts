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

func TestMissingFromResultsRefetchesRealState(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	step := 0
	p := NewSourcePoller(model.SourceMyPR, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step++
		if step == 1 {
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#12", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 12, Title: "Fix bug", WebURL: "u", UpdatedAt: time.Now().UTC()}, State: "open", CIStatus: "success"}}, nil
		}
		// Second poll: PR no longer in search results (vanished). Must refetch, not infer.
		return []ghapi.WatchedItem{}, nil
	}), st, slog.New(slog.DiscardHandler)).WithRefetch(func(_ context.Context, repo string, number int) (ghapi.WatchedItem, bool, error) {
		if repo != "o/r" || number != 12 {
			t.Fatalf("unexpected refetch %s#%d", repo, number)
		}
		return ghapi.WatchedItem{Item: model.Item{Key: "my_pr:o/r#12", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 12, Title: "Fix bug", WebURL: "u", UpdatedAt: time.Now().UTC()}, State: "merged", CIStatus: "success"}, true, nil
	})

	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll1: %v", err)
	}
	if !res.FirstFetch || len(res.New) != 0 {
		t.Fatalf("baseline should be quiet: %+v", res)
	}

	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll2: %v", err)
	}
	if len(res.New) != 1 || res.New[0].Reason != "merged" {
		t.Fatalf("expected merged transition, got %+v", res.New)
	}
}

func TestMissingFromResultsRefetchesClosedAndReopened(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	step := 0
	refetchState := "closed"
	p := NewSourcePoller(model.SourceMyIssue, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step++
		switch step {
		case 1:
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_issue:o/r#7", Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: "o/r", Number: 7, Title: "Bug", WebURL: "u", UpdatedAt: time.Now().UTC()}, State: "open", CommentCount: 1}}, nil
		default:
			return []ghapi.WatchedItem{}, nil // missing from list
		}
	}), st, slog.New(slog.DiscardHandler)).WithRefetch(func(_ context.Context, _ string, _ int) (ghapi.WatchedItem, bool, error) {
		return ghapi.WatchedItem{Item: model.Item{Key: "my_issue:o/r#7", Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: "o/r", Number: 7, Title: "Bug", WebURL: "u", UpdatedAt: time.Now().UTC()}, State: refetchState, CommentCount: 1}, true, nil
	})

	// baseline
	res, err := p.Poll(context.Background())
	if err != nil || !res.FirstFetch {
		t.Fatalf("poll1: res=%+v err=%v", res, err)
	}
	// missing -> refetch says closed
	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll2: %v", err)
	}
	if len(res.New) != 1 || res.New[0].Reason != "closed" {
		t.Fatalf("expected closed, got %+v", res.New)
	}
	// missing -> refetch says reopened
	refetchState = "open"
	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll3: %v", err)
	}
	if len(res.New) != 1 || res.New[0].Reason != "reopened" {
		t.Fatalf("expected reopened, got %+v", res.New)
	}
}
