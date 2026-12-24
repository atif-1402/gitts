package poller

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/notify"
	"github.com/atif-1402/gitts/internal/store"
)

type fakeBackend struct {
	mu    sync.Mutex
	cards []notify.Card
}

func (f *fakeBackend) Show(_ context.Context, card notify.Card) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cards = append(f.cards, card)
	return uint32(len(f.cards)), nil
}
func (f *fakeBackend) OnEvent(func(notify.Event)) func() { return func() {} }
func (f *fakeBackend) Has(name string) bool {
	return name == "actions" || name == "body" || name == "icon-static"
}
func (f *fakeBackend) Capabilities() []string    { return []string{"actions", "body", "icon-static"} }
func (f *fakeBackend) Server() notify.ServerInfo { return notify.ServerInfo{Name: "fake"} }
func (f *fakeBackend) ReplacingID(string) uint32 { return 0 }
func (f *fakeBackend) Close() error              { return nil }
func (f *fakeBackend) Cards() []notify.Card {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]notify.Card, len(f.cards))
	copy(out, f.cards)
	return out
}

func TestSourcePollerToNotifierIntegration(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	fb := &fakeBackend{}
	log := slog.New(slog.DiscardHandler)
	n := notify.NewNotifier(fb, &notify.Sound{Log: log, Command: "true"}, t.TempDir(), log)

	step := 0
	p := NewSourcePoller(model.SourceMyPR, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step++
		switch step {
		case 1:
			// baseline: open PR, CI pending
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#12", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 12, Title: "Fix bug", WebURL: "https://github.com/o/r/pull/12", UpdatedAt: time.Now().UTC(), Unread: true, Actor: "alice"}, State: "open", CIStatus: "pending", CommentCount: 0}}, nil
		case 2:
			// CI failed transition
			return []ghapi.WatchedItem{{Item: model.Item{Key: "my_pr:o/r#12", Source: model.SourceMyPR, Kind: model.KindPullRequest, Repo: "o/r", Number: 12, Title: "Fix bug", WebURL: "https://github.com/o/r/pull/12", UpdatedAt: time.Now().UTC(), Unread: true, Actor: "alice"}, State: "open", CIStatus: "failure", CommentCount: 0}}, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}), st, log)

	cfg := config.Defaults()
	cfg.Notify.Enabled = true

	// Baseline poll: no notifications.
	res, err := p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll1: %v", err)
	}
	if !res.FirstFetch || len(res.New) != 0 {
		t.Fatalf("baseline should be quiet: first=%v new=%d", res.FirstFetch, len(res.New))
	}
	if _, err := n.Notify(context.Background(), *cfg, res.New); err != nil {
		t.Fatalf("notify baseline: %v", err)
	}
	if got := len(fb.Cards()); got != 0 {
		t.Fatalf("expected no cards on baseline, got %d", got)
	}

	// State change: CI failed.
	res, err = p.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll2: %v", err)
	}
	if len(res.New) != 1 {
		t.Fatalf("expected 1 new event, got %d", len(res.New))
	}
	if _, err := n.Notify(context.Background(), *cfg, res.New); err != nil {
		t.Fatalf("notify: %v", err)
	}
	cards := fb.Cards()
	if len(cards) != 1 {
		t.Fatalf("cards=%d", len(cards))
	}
	c := cards[0]
	if c.Summary != "o/r" {
		t.Fatalf("summary=%q", c.Summary)
	}
	wantBody := "CI failed on #12: Fix bug"
	if c.Body != wantBody {
		t.Fatalf("body=%q want=%q", c.Body, wantBody)
	}
	// High priority (ci_failed) => urgency critical (2).
	v, ok := c.Hints["urgency"]
	if !ok {
		t.Fatalf("missing urgency hint: %#v", c.Hints)
	}
	if got := v.Value(); got != byte(2) {
		t.Fatalf("urgency=%v (%T) want 2; reason=%q priorities=%v", got, got, res.New[0].Reason, cfg.Notify.PriorityReasons)
	}
	// No thread id => Open only.
	if len(c.Actions) != 2 || c.Actions[0] != "default" || c.Actions[1] != "Open" {
		t.Fatalf("actions=%v", c.Actions)
	}

	// Failed fetch must never initialise the baseline.
	_, err = p.Poll(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}

	// A fresh source: first fetch fails => must NOT initialise baseline; next successful fetch is still quiet.
	st2, err := store.Open(filepath.Join(t.TempDir(), "gitts2.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st2.Close() }()
	step2 := 0
	p2 := NewSourcePoller(model.SourceReviewRequest, SourceFunc(func(context.Context) ([]ghapi.WatchedItem, error) {
		step2++
		if step2 == 1 {
			return nil, context.DeadlineExceeded
		}
		return []ghapi.WatchedItem{{Item: model.Item{Key: "review_request:o/r#9", Source: model.SourceReviewRequest, Kind: model.KindPullRequest, Repo: "o/r", Number: 9, Title: "Review me", WebURL: "u", UpdatedAt: time.Now().UTC(), Unread: true}, State: "open"}}, nil
	}), st2, log)
	_, err = p2.Poll(context.Background())
	if err == nil {
		t.Fatal("expected error on first failed fetch")
	}
	res2, err := p2.Poll(context.Background())
	if err != nil {
		t.Fatalf("poll after failed first: %v", err)
	}
	if !res2.FirstFetch || len(res2.New) != 0 {
		t.Fatalf("fetch after failed first fetch must be quiet baseline, got first=%v new=%d", res2.FirstFetch, len(res2.New))
	}
}
