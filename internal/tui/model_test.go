package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

type fakeStore struct {
	items []model.Item
}

func (f fakeStore) ListItems(_ context.Context, filter store.Filter) ([]model.Item, error) {
	var out []model.Item
	for _, it := range f.items {
		if filter.Source != "" && it.Source != filter.Source {
			continue
		}
		if filter.UnreadOnly && !it.Unread {
			continue
		}
		if filter.DoneOnly && !it.Done {
			continue
		}
		out = append(out, it)
	}
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

func (f fakeStore) Count(ctx context.Context, filter store.Filter) (int, error) {
	items, err := f.ListItems(ctx, filter)
	return len(items), err
}

func fixedNow() time.Time {
	return time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
}

func testModel(st Store, style icons.Style, w, h int) Model {
	now := fixedNow()
	return New(Options{
		Store:         st,
		IconStyle:     style,
		Now:           func() time.Time { return now },
		Start:         now.Add(-10 * time.Millisecond),
		NoColor:       true,
		Login:         "alice",
		DaemonAlive:   false,
		InitialWidth:  w,
		InitialHeight: h,
	})
}

func sampleItems() []model.Item {
	t := fixedNow().Add(-3 * time.Minute)
	return []model.Item{
		{Key: "k1", Source: model.SourceInbox, Kind: model.KindPullRequest, Repo: "cli/cli", Number: 123, Title: "Fix bug", Reason: "review_requested", State: "open", UpdatedAt: t, Unread: true},
		{Key: "k2", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "owner/repo", Number: 42, Title: "Add feature", Reason: "mention", State: "open", UpdatedAt: fixedNow().Add(-2 * time.Hour), Unread: true},
	}
}

func mustLoad(m Model) Model {
	// Run Init cmds manually (deterministic, no teatest loop needed).
	cmd := m.Init()
	msgs := runCmd(cmd)
	for _, msg := range msgs {
		var cmd2 tea.Cmd
		mm, cmd2 := m.Update(msg)
		m = mm.(Model)
		msgs2 := runCmd(cmd2)
		for _, msg2 := range msgs2 {
			mm2, _ := m.Update(msg2)
			m = mm2.(Model)
		}
		_ = cmd2
	}
	return m
}

func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	// tea.BatchMsg in v2 is a slice of Cmds? Check: BatchMsg []Cmd
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, runCmd(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestTUIEmpty(t *testing.T) {
	m := testModel(fakeStore{}, icons.New(icons.ModeUnicode, 1, false), 80, 24)
	m = mustLoad(m)
	got := m.View().Content
	if !strings.Contains(got, "Inbox zero") {
		t.Fatalf("expected empty state, got:\n%s", got)
	}
	if !strings.Contains(got, "gitts") {
		t.Fatalf("expected top bar, got:\n%s", got)
	}
}

func TestTUIPopulated(t *testing.T) {
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeUnicode, 1, false), 120, 20)
	m = mustLoad(m)
	got := m.View().Content
	for _, want := range []string{"Fix bug", "Add feature", "cli/cli", "review requ", "synced 0s ago", "daemon not running"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in view:\n%s", want, got)
		}
	}
}

func TestTUINarrow60x15(t *testing.T) {
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeUnicode, 1, false), 60, 15)
	m = mustLoad(m)
	got := m.View().Content
	lines := strings.Split(got, "\n")
	if len(lines) != 15 {
		t.Fatalf("expected 15 lines, got %d", len(lines))
	}
	for i, line := range lines {
		w := lipglossWidth(line)
		if w > 60 {
			t.Fatalf("line %d too wide: %d > 60: %q", i, w, line)
		}
	}
}

func TestTUIWide200x50(t *testing.T) {
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeUnicode, 1, false), 200, 50)
	m = mustLoad(m)
	got := m.View().Content
	lines := strings.Split(got, "\n")
	if len(lines) != 50 {
		t.Fatalf("expected 50 lines, got %d", len(lines))
	}
}

func TestTUIASCIIMode(t *testing.T) {
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeASCII, 1, true), 100, 20)
	m = mustLoad(m)
	got := m.View().Content
	nerdGlyph := icons.New(icons.ModeNerd, 1, false).Glyph(model.KindPullRequest)
	if strings.Contains(got, strings.TrimSpace(nerdGlyph)) {
		t.Fatalf("nerd glyph leaked in ascii mode:\n%s", got)
	}
	if !strings.Contains(got, "PR") { // ascii kind glyphs are labels
		t.Fatalf("expected ascii kind label PR in view:\n%s", got)
	}
}

func TestTUIUnicodeMode(t *testing.T) {
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeUnicode, 1, false), 100, 20)
	m = mustLoad(m)
	got := m.View().Content
	if !strings.Contains(got, "Fix bug") {
		t.Fatalf("missing title:\n%s", got)
	}
}

func TestTUIHostileTitleSanitized(t *testing.T) {
	items := []model.Item{
		{Key: "k1", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "o/r", Number: 1,
			Title: "hello\x1b[31mRED\x1b]8;;https://evil\x07link\x1b\\\x07\x9b31m world", Reason: "mention", State: "open",
			UpdatedAt: fixedNow(), Unread: true},
	}
	m := testModel(fakeStore{items: items}, icons.New(icons.ModeASCII, 1, true), 120, 20)
	m = mustLoad(m)
	got := m.View().Content
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\x07") {
		t.Fatalf("escape/control leaked into view: %q", got)
	}
	if !strings.Contains(got, "hello") || !strings.Contains(got, "world") {
		t.Fatalf("sanitized title missing expected text:\n%s", got)
	}
}

func TestTUIHostileStringsDoNotBreakLayout(t *testing.T) {
	cases := []struct {
		name  string
		title string
	}{
		{"esc", "A\x1b[2K\x1b[31mB"},
		{"osc8", "A\x1b]8;;https://evil.com\x07link\x1b]8;;\x07B"},
		{"c1", "A\x9b31mB\x9d2;evil\x07"},
		{"long", strings.Repeat("x", 5000)},
		{"wide", "漢字漢字漢字タイトル"},
		{"emoji", "Fix 🚀🔥💥 bug"},
		{"rtl", "hello \u200fworld\u200e test"},
		{"zero_width", "a\u200bb\u200cc\u200dd\u2060e"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := []model.Item{{Key: "k1", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "o/r", Number: 1, Title: tc.title, Reason: "mention", State: "open", UpdatedAt: fixedNow(), Unread: true}}
			m := testModel(fakeStore{items: items}, icons.New(icons.ModeASCII, 1, true), 80, 10)
			m = mustLoad(m)
			got := m.View().Content
			// Hostile control/escape sequences from GitHub content must not leak.
			if strings.ContainsRune(got, '\x1b') || strings.ContainsRune(got, '\x07') || strings.ContainsRune(got, '\x9b') || strings.ContainsRune(got, '\x9d') {
				t.Fatalf("control/escape leaked: %q", got)
			}
			for i, line := range strings.Split(got, "\n") {
				if w := lipglossWidth(line); w > 80 {
					t.Fatalf("line %d width %d > 80", i, w)
				}
			}
		})
	}
}

func TestTUIFirstPaintSynthetic500(t *testing.T) {
	items := make([]model.Item, 0, 500)
	for i := 0; i < 500; i++ {
		items = append(items, model.Item{
			Key: fmt.Sprintf("k%d", i), Source: model.SourceInbox, Kind: model.KindIssue,
			Repo: "o/r", Number: i + 1, Title: fmt.Sprintf("Issue %d", i), Reason: "mention", State: "open",
			UpdatedAt: fixedNow().Add(-time.Duration(i) * time.Minute), Unread: true,
		})
	}
	start := time.Now()
	m := New(Options{
		Store:         fakeStore{items: items},
		IconStyle:     icons.New(icons.ModeASCII, 1, true),
		Now:           time.Now,
		Start:         start,
		NoColor:       true,
		InitialWidth:  120,
		InitialHeight: 40,
	})
	m = mustLoad(m)
	fp := m.FirstPaint()
	if fp <= 0 {
		t.Fatalf("first paint not recorded")
	}
	// Report for PR.
	t.Logf("first_paint_500_items=%s", fp)
	if fp > 100*time.Millisecond {
		t.Logf("WARNING: first paint %s exceeds 100ms target (still reported)", fp)
	}
}

func TestTUILiveLoopQuitWithTeatest(t *testing.T) {
	// Teatest used only where the live program loop matters.
	m := testModel(fakeStore{items: sampleItems()}, icons.New(icons.ModeASCII, 1, true), 100, 20)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 20))
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return strings.Contains(string(bts), "Fix bug")
	}, teatest.WithDuration(2*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(2*time.Second))
}
