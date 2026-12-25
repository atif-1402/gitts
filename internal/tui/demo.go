package tui

import (
	"context"
	"time"

	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

// DemoStore returns a deterministic fake store for demos/screenshots.
// It never touches real store/config/socket.
func DemoStore(now time.Time) Store {
	items := []model.Item{
		{Key: "i1", Source: model.SourceInbox, Kind: model.KindPullRequest, Repo: "cli/cli", Number: 9123, Title: "Add support for \x1b[31mANSI\x1b[0m colors in output (hostile)", Reason: "review_requested", State: "open", Actor: "alice", WebURL: "https://github.com/cli/cli/pull/9123", UpdatedAt: now.Add(-3 * time.Minute), Unread: true},
		{Key: "i2", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "golang/go", Number: 70001, Title: "proposal: runtime: make GC less surprising for latency-sensitive services", Reason: "mention", State: "open", Actor: "bob", WebURL: "https://github.com/golang/go/issues/70001", UpdatedAt: now.Add(-2 * time.Hour), Unread: true},
		{Key: "i3", Source: model.SourceInbox, Kind: model.KindDiscussion, Repo: "org/community", Number: 88, Title: "How should we handle zero-width \u200b characters?", Reason: "comment", State: "answered", Actor: "carol", WebURL: "https://github.com/org/community/discussions/88", UpdatedAt: now.Add(-26 * time.Hour), Unread: true},
		{Key: "p1", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "atif-1402/gitts", Number: 24, Title: "feat(tui): add Bubble Tea dashboard skeleton", Reason: "author", State: "open", Actor: "atif-1402", WebURL: "https://github.com/atif-1402/gitts/pull/24", UpdatedAt: now.Add(-10 * time.Minute), Attention: true},
		{Key: "p2", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "atif-1402/gitts", Number: 12, Title: "fix: handle empty notification bodies", Reason: "author", State: "merged", Actor: "atif-1402", WebURL: "https://github.com/atif-1402/gitts/pull/12", UpdatedAt: now.Add(-48 * time.Hour)},
		{Key: "p3", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "atif-1402/gitts", Number: 7, Title: "wip: very long title that should truncate cleanly without breaking layout or leaking anything weird even when it keeps going and going", Reason: "author", State: "draft", Actor: "atif-1402", WebURL: "https://github.com/atif-1402/gitts/pull/7", UpdatedAt: now.Add(-5 * 24 * time.Hour)},
		{Key: "r1", Source: model.SourceReviewRequest, Kind: model.KindPullRequest, Repo: "kubernetes/kubernetes", Number: 129000, Title: "kubelet: fix race in pod admission", Reason: "review_requested", State: "open", Actor: "sig-node-bot", WebURL: "https://github.com/kubernetes/kubernetes/pull/129000", UpdatedAt: now.Add(-30 * time.Minute)},
		{Key: "is1", Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: "atif-1402/gitts", Number: 5, Title: "M5: TUI (Bubble Tea v2)", Reason: "author", State: "open", Actor: "atif-1402", WebURL: "https://github.com/atif-1402/gitts/issues/5", UpdatedAt: now.Add(-1 * time.Hour)},
		{Key: "is2", Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: "atif-1402/gitts", Number: 3, Title: "Older closed issue", Reason: "author", State: "closed", Actor: "atif-1402", WebURL: "https://github.com/atif-1402/gitts/issues/3", UpdatedAt: now.Add(-72 * time.Hour)},
		{Key: "d1", Source: model.SourceMyDiscussion, Kind: model.KindDiscussion, Repo: "org/community", Number: 55, Title: "Q: best way to test TUIs?", Reason: "author", State: "answered", Actor: "atif-1402", WebURL: "https://github.com/org/community/discussions/55", UpdatedAt: now.Add(-4 * time.Hour)},
	}
	return demoStore{items: items}
}

type demoStore struct{ items []model.Item }

func (d demoStore) ListItems(_ context.Context, f store.Filter) ([]model.Item, error) {
	var out []model.Item
	for _, it := range d.items {
		if f.Source != "" && it.Source != f.Source {
			continue
		}
		if f.UnreadOnly && !it.Unread {
			continue
		}
		if f.DoneOnly && !it.Done {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

func (d demoStore) Count(ctx context.Context, f store.Filter) (int, error) {
	items, err := d.ListItems(ctx, f)
	return len(items), err
}
