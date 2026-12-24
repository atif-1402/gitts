package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/model"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func mustCount(t *testing.T, s *Store, f Filter) int {
	t.Helper()
	n, err := s.Count(context.Background(), f)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	return n
}

func item(key, thread, repo, title string, unread bool) model.Item {
	return model.Item{
		Key:       key,
		Source:    model.SourceInbox,
		ThreadID:  thread,
		Kind:      model.KindIssue,
		Repo:      repo,
		Title:     title,
		Reason:    "mention",
		UpdatedAt: time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC),
		Unread:    unread,
	}
}

func TestOpenCreatesSchemaAndIsReopenable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "gitts.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	v, err := s.SchemaVersion(context.Background())
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if v != schemaVersion {
		t.Errorf("schema version = %d, want %d", v, schemaVersion)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopening applies no migrations and must not fail.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if got := s2.Size(); got <= 0 {
		t.Errorf("Size() = %d, want > 0", got)
	}
}

func TestUpsertAndList(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.UpsertItems(ctx, []model.Item{
		item("111@t1", "111", "o/r", "first", true),
		item("222@t1", "222", "o/r", "second", false),
	}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	items, err := s.ListItems(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	if items[0].Source != model.SourceInbox || items[0].Kind != model.KindIssue {
		t.Errorf("item = %+v", items[0])
	}
	if items[0].Unread != true || items[1].Unread != false {
		t.Errorf("unread flags = %v/%v", items[0].Unread, items[1].Unread)
	}
}

func TestUpsertPreservesLocalState(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	// The user marks the first version of a thread done locally.
	if err := s.UpsertItems(ctx, []model.Item{item("k1", "111", "o/r", "v1", true)}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}
	// Use a past snooze time so the row remains visible; preservation is
	// asserted below (and hidden-when-future is covered by snooze behavior).
	if _, err := s.db.ExecContext(ctx, `UPDATE items SET done = 1, snoozed_until = ? WHERE key = 'k1'`,
		time.Date(2025, 12, 25, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("set local state: %v", err)
	}

	// A re-fetched update of the same thread must not undo it.
	next := item("k2", "111", "o/r", "v2", true)
	if err := s.UpsertItems(ctx, []model.Item{next}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	items, err := s.ListItems(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d rows for one thread, want 1", len(items))
	}
	if items[0].Key != "k2" {
		t.Errorf("Key = %q, want the new key k2", items[0].Key)
	}
	var done int
	var snoozed *time.Time
	if err := s.db.QueryRowContext(ctx,
		`SELECT done, snoozed_until FROM items WHERE key = 'k2'`).Scan(&done, &snoozed); err != nil {
		t.Fatalf("read local state: %v", err)
	}
	if done != 1 {
		t.Errorf("done = %d, want 1 (local state must survive a re-fetch)", done)
	}
	if snoozed == nil || !snoozed.Equal(time.Date(2025, 12, 25, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("snoozed_until = %v, want it preserved", snoozed)
	}
}

func TestListItemsFilters(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	pr := item("k1", "111", "o/r", "a PR", true)
	pr.Kind = model.KindPullRequest
	pr.Reason = "review_requested"
	issue := item("k2", "222", "other/repo", "an issue", true)
	issue.Kind = model.KindIssue
	issue.Reason = "mention"
	read := item("k3", "333", "o/r", "read", false)
	read.Reason = "subscribed" // distinct, so the reason filter is meaningful
	if err := s.UpsertItems(ctx, []model.Item{pr, issue, read}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	tests := []struct {
		name  string
		f     Filter
		want  int // expected matches
		limit int // expected ListItems length; 0 means "same as want"
	}{
		{"everything", Filter{}, 3, 0},
		{"unread only", Filter{UnreadOnly: true}, 2, 0},
		{"one kind", Filter{Kinds: []model.Kind{model.KindPullRequest}}, 1, 0},
		{"one repo", Filter{Repo: "o/r"}, 2, 0},
		{"one reason", Filter{Reasons: []string{"mention"}}, 1, 0},
		{"unread in one repo", Filter{UnreadOnly: true, Repo: "o/r"}, 1, 0},
		{"no match", Filter{Repo: "nope/nope"}, 0, 0},
		// Limit narrows the listing; Count reports the total that match,
		// which is what `gitts count` shows.
		{"limit", Filter{Limit: 2}, 3, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustCount(t, s, tt.f); got != tt.want {
				t.Errorf("Count = %d, want %d", got, tt.want)
			}
			wantList := tt.limit
			if wantList == 0 {
				wantList = tt.want
			}
			items, err := s.ListItems(ctx, tt.f)
			if err != nil {
				t.Fatalf("ListItems: %v", err)
			}
			if len(items) != wantList {
				t.Errorf("ListItems returned %d, want %d", len(items), wantList)
			}
		})
	}
}

func TestListItemsNewestFirst(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a := item("a", "1", "o/r", "older", true)
	a.UpdatedAt = time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	b := item("b", "2", "o/r", "newer", true)
	b.UpdatedAt = time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	if err := s.UpsertItems(ctx, []model.Item{a, b}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}
	items, err := s.ListItems(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if items[0].Key != "b" || items[1].Key != "a" {
		t.Errorf("order = %s, %s; want b, a (newest first)", items[0].Key, items[1].Key)
	}
}

func TestKeySet(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.UpsertItems(ctx, []model.Item{item("k1", "1", "o/r", "x", true)}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}
	keys, err := s.KeySet(ctx, model.SourceInbox)
	if err != nil {
		t.Fatalf("KeySet: %v", err)
	}
	if len(keys) != 1 || !keys["k1"] {
		t.Errorf("keys = %v, want {k1:true}", keys)
	}
	other, err := s.KeySet(ctx, model.SourceMyPR)
	if err != nil {
		t.Fatalf("KeySet: %v", err)
	}
	if len(other) != 0 {
		t.Errorf("keys for an unused source = %v, want empty", other)
	}
}

func TestBaselineRoundTrip(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	// A missing baseline is a zero value, not an error.
	got, err := s.GetBaseline(ctx, model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if got.Initialised() {
		t.Error("a fresh store reports an initialised baseline")
	}

	want := Baseline{
		Source:        model.SourceInbox,
		InitialisedAt: time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC),
		ETag:          `"abc"`,
		LastModified:  "Wed, 24 Dec 2026 06:25:53 GMT",
		PollInterval:  90 * time.Second,
	}
	if err := s.SetBaseline(ctx, want); err != nil {
		t.Fatalf("SetBaseline: %v", err)
	}
	got, err = s.GetBaseline(ctx, model.SourceInbox)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if !got.Initialised() || got.ETag != want.ETag || got.LastModified != want.LastModified {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got.PollInterval != 90*time.Second {
		t.Errorf("PollInterval = %v, want 90s", got.PollInterval)
	}

	// Each source keeps its own baseline.
	other, err := s.GetBaseline(ctx, model.SourceMyPR)
	if err != nil {
		t.Fatalf("GetBaseline: %v", err)
	}
	if other.Initialised() {
		t.Error("sources share a baseline")
	}

	// An absurd poll interval is normalised to GitHub's default.
	want.PollInterval = 0
	if err := s.SetBaseline(ctx, want); err != nil {
		t.Fatalf("SetBaseline: %v", err)
	}
	got, _ = s.GetBaseline(ctx, model.SourceInbox)
	if got.PollInterval != 60*time.Second {
		t.Errorf("PollInterval = %v, want the 60s default", got.PollInterval)
	}
}

func TestMarkRead(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.UpsertItems(ctx, []model.Item{item("k1", "1", "o/r", "x", true)}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}
	if err := s.MarkRead(ctx, "k1", false); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	items, _ := s.ListItems(ctx, Filter{})
	if items[0].Unread {
		t.Error("item is still unread")
	}
	if err := s.MarkRead(ctx, "missing", false); err == nil {
		t.Error("MarkRead on a missing key succeeded")
	}
}
