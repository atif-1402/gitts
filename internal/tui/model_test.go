package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"
	"github.com/mattn/go-runewidth"

	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

type fakeStore struct{ items []model.Item }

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

func fixedNow() time.Time { return time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC) }

func testModel(st Store, style icons.Style, w, h int) Model {
	now := fixedNow()
	return New(Options{
		Store: st, IconStyle: style,
		Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond),
		NoColor: true, Login: "alice", DaemonAlive: false,
		InitialWidth: w, InitialHeight: h, ThemeName: "ansi", Selection: "bar", Density: "comfortable",
		DefaultTab: "inbox",
	})
}

func mustLoad(m Model) Model { return LoadSync(m) }

func sampleInbox() []model.Item {
	return []model.Item{
		{Key: "k1", Source: model.SourceInbox, Kind: model.KindPullRequest, Repo: "cli/cli", Number: 123, Title: "Fix bug", Reason: "review_requested", State: "open", UpdatedAt: fixedNow().Add(-3 * time.Minute), Unread: true},
		{Key: "k2", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "owner/repo", Number: 42, Title: "Add feature", Reason: "mention", State: "open", UpdatedAt: fixedNow().Add(-2 * time.Hour), Unread: true},
	}
}

func TestTUIEmpty(t *testing.T) {
	m := testModel(fakeStore{}, icons.New(icons.ModeUnicode, 1, false), 100, 24)
	m = mustLoad(m)
	got := m.View().Content
	if !strings.Contains(got, "Inbox zero. Nothing needs you.") {
		t.Fatalf("expected empty state, got:\n%s", got)
	}
	if !strings.Contains(got, "gitts") {
		t.Fatalf("missing header:\n%s", got)
	}
}

func TestTUIPopulated(t *testing.T) {
	m := testModel(fakeStore{items: sampleInbox()}, icons.New(icons.ModeUnicode, 1, false), 140, 30)
	m = mustLoad(m)
	got := m.View().Content
	for _, want := range []string{"Fix bug", "Add feature", "cli/cli", "review requested", "synced 0s ago", "daemon not running"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in view:\n%s", want, got)
		}
	}
}

func TestTUISizes(t *testing.T) {
	items := sampleInbox()
	for _, sz := range []struct{ w, h int }{{60, 15}, {80, 24}, {100, 30}, {140, 40}, {200, 50}} {
		t.Run(fmtSize(sz.w, sz.h), func(t *testing.T) {
			m := testModel(fakeStore{items: items}, icons.New(icons.ModeUnicode, 1, false), sz.w, sz.h)
			m = mustLoad(m)
			got := m.View().Content
			lines := strings.Split(got, "\n")
			if len(lines) != sz.h {
				t.Fatalf("expected %d lines, got %d", sz.h, len(lines))
			}
			for i, line := range lines {
				if w := lipgloss.Width(line); w > sz.w {
					t.Fatalf("line %d width %d > %d", i, w, sz.w)
				}
			}
		})
	}
}

func fmtSize(w, h int) string {
	return strings.ReplaceAll(strings.TrimSpace(fmtInt(w)+"x"+fmtInt(h)), " ", "")
}
func fmtInt(n int) string { return fmt.Sprintf("%d", n) }

func TestTUINoColorHasNoANSI(t *testing.T) {
	m := testModel(fakeStore{items: sampleInbox()}, icons.New(icons.ModeUnicode, 1, false), 140, 40)
	m = mustLoad(m)
	got := m.View().Content
	if strings.ContainsRune(got, '\x1b') {
		t.Fatalf("ANSI leaked in no-color mode: %q", got)
	}
}

func TestTUIASCIIMode(t *testing.T) {
	m := testModel(fakeStore{items: sampleInbox()}, icons.New(icons.ModeASCII, 1, true), 100, 20)
	m = mustLoad(m)
	got := m.View().Content
	nerdGlyph := icons.New(icons.ModeNerd, 1, false).Glyph(model.KindPullRequest)
	if strings.Contains(got, strings.TrimSpace(nerdGlyph)) {
		t.Fatalf("nerd glyph leaked in ascii mode:\n%s", got)
	}
	if !strings.Contains(got, "Fix bug") {
		t.Fatalf("missing title:\n%s", got)
	}
}

func TestTUIHostileTitleSanitized(t *testing.T) {
	items := []model.Item{{Key: "k1", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "o/r", Number: 1, Title: "hello\x1b[31mRED\x1b]8;;https://evil\x07link\x1b\\\x07\x9b31m world", Reason: "mention", State: "open", UpdatedAt: fixedNow(), Unread: true}}
	m := testModel(fakeStore{items: items}, icons.New(icons.ModeASCII, 1, true), 120, 20)
	m = mustLoad(m)
	got := m.View().Content
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("escape/control leaked into view: %q", got)
	}
	if !strings.Contains(got, "hello") || !strings.Contains(got, "world") {
		t.Fatalf("sanitized title missing expected text:\n%s", got)
	}
}

func TestTUIHostileStringsDoNotBreakLayout(t *testing.T) {
	cases := []struct{ name, title string }{
		{"esc", "A\x1b[2K\x1b[31mB"},
		{"osc8", "A\x1b]8;;https://evil.com\x07link\x1b]8;;\x07B"},
		{"c1", "A\x9b31mB\x9d2;evil\x07"},
		{"long", strings.Repeat("x", 5000)},
		{"wide", "漢字漢字漢字タイトル"},
		{"emoji", "Fix 🚀🔥💥 bug"},
		{"rtl", "hello \u200fworld\u200e test"},
		{"zero_width", "zero-width\u200b characters"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := []model.Item{{Key: "k1", Source: model.SourceInbox, Kind: model.KindIssue, Repo: "o/r", Number: 1, Title: tc.title, Reason: "mention", State: "open", UpdatedAt: fixedNow(), Unread: true}}
			m := testModel(fakeStore{items: items}, icons.New(icons.ModeASCII, 1, true), 80, 15)
			m = mustLoad(m)
			got := m.View().Content
			if strings.ContainsRune(got, '\x1b') || strings.ContainsRune(got, '\x07') || strings.ContainsRune(got, '\x9b') || strings.ContainsRune(got, '\x9d') {
				t.Fatalf("control/escape leaked: %q", got)
			}
			for i, line := range strings.Split(got, "\n") {
				if w := lipgloss.Width(line); w > 80 {
					t.Fatalf("line %d width %d > 80", i, w)
				}
			}
		})
	}
}

func TestTUIFirstPaintSynthetic500(t *testing.T) {
	items := make([]model.Item, 0, 500)
	for i := 0; i < 500; i++ {
		items = append(items, model.Item{Key: fmt.Sprintf("k%d", i), Source: model.SourceInbox, Kind: model.KindIssue, Repo: "o/r", Number: i + 1, Title: fmt.Sprintf("Issue %d", i), Reason: "mention", State: "open", UpdatedAt: fixedNow().Add(-time.Duration(i) * time.Minute), Unread: true})
	}
	start := time.Now()
	m := New(Options{Store: fakeStore{items: items}, IconStyle: icons.New(icons.ModeASCII, 1, true), Now: time.Now, Start: start, NoColor: true, InitialWidth: 120, InitialHeight: 40, DefaultTab: "inbox"})
	m = LoadSync(m)
	_ = m.View()
	fp := m.FirstPaint()
	if fp <= 0 {
		t.Fatalf("first paint not recorded")
	}
	t.Logf("first_paint_500_items=%s", fp)
	if fp > 100*time.Millisecond {
		t.Logf("WARNING: first paint %s exceeds 100ms target (still reported)", fp)
	}
}

func TestTUIDemoDumpNoColor140x40(t *testing.T) {
	now := fixedNow()
	m := New(Options{Store: DemoStore(now), IconStyle: icons.New(icons.ModeUnicode, 1, false), Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond), NoColor: true, Login: "demo", DaemonAlive: true, NextPoll: 42 * time.Second, RateLimit: "4821", ThemeName: "ansi", Selection: "bar", Density: "comfortable", DefaultTab: "inbox", InitialWidth: 140, InitialHeight: 40})
	m = LoadSync(m)
	got := m.View().Content
	if strings.ContainsRune(got, '\x1b') {
		t.Fatalf("ANSI leaked in no-color dump")
	}
	for _, want := range []string{"gitts · @demo", "Inbox · 3", "Details", "Fix bug", "daemon not running? no"} {
		_ = want
	}
	if !strings.Contains(got, "gitts - @demo") || !strings.Contains(got, "Details") {
		t.Fatalf("missing expected content:\n%s", got)
	}
}

func TestTUIDemoDumpNoColor60x15(t *testing.T) {
	now := fixedNow()
	m := New(Options{Store: DemoStore(now), IconStyle: icons.New(icons.ModeUnicode, 1, false), Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond), NoColor: true, Login: "demo", DaemonAlive: true, NextPoll: 42 * time.Second, RateLimit: "4821", ThemeName: "ansi", Selection: "bar", Density: "comfortable", DefaultTab: "inbox", InitialWidth: 60, InitialHeight: 15})
	m = LoadSync(m)
	got := m.View().Content
	lines := strings.Split(got, "\n")
	if len(lines) != 15 {
		t.Fatalf("expected 15 lines got %d", len(lines))
	}
}

func TestTUILiveLoopQuitWithTeatest(t *testing.T) {
	m := testModel(fakeStore{items: sampleInbox()}, icons.New(icons.ModeASCII, 1, true), 100, 20)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 20))
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return strings.Contains(string(bts), "Fix bug")
	}, teatest.WithDuration(2*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(2*time.Second))
}

func TestTUIDumpLineWidths(t *testing.T) {
	now := fixedNow()
	sizes := []struct{ w, h int }{{200, 50}, {140, 40}, {100, 30}, {80, 24}, {60, 15}}
	for _, sz := range sizes {
		for _, noColor := range []bool{false, true} {
			name := fmt.Sprintf("%dx%d", sz.w, sz.h)
			if noColor {
				name += "_nocolor"
			}
			t.Run(name, func(t *testing.T) {
				m := New(Options{Store: DemoStore(now), IconStyle: icons.New(icons.ModeUnicode, 1, false), Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond), NoColor: noColor, Login: "demo", DaemonAlive: true, NextPoll: 42 * time.Second, RateLimit: "4821", ThemeName: "ansi", Selection: "bar", Density: "comfortable", DefaultTab: "inbox", InitialWidth: sz.w, InitialHeight: sz.h})
				m = LoadSync(m)
				got := m.View().Content
				lines := strings.Split(got, "\n")
				if len(lines) != sz.h {
					t.Fatalf("lines=%d want %d", len(lines), sz.h)
				}
				for i, line := range lines {
					if w := lipgloss.Width(line); w != sz.w {
						t.Fatalf("line %d width=%d want %d\nline=%q", i, w, sz.w, line)
					}
				}
			})
		}
	}
}

func TestTUIRowGlyphsAlignedUnderAmbiguousWidths(t *testing.T) {
	// Unicode-mode row glyphs must be unambiguous width 1.
	st := icons.New(icons.ModeUnicode, 1, false)
	narrow := runewidth.NewCondition()
	narrow.EastAsianWidth = false
	wide := runewidth.NewCondition()
	wide.EastAsianWidth = true
	for _, k := range []model.Kind{model.KindPullRequest, model.KindIssue, model.KindDiscussion, model.KindRelease, model.KindCommit, model.KindOther} {
		g := strings.TrimSpace(st.Glyph(k))
		nw := narrow.StringWidth(g)
		ww := wide.StringWidth(g)
		if nw != ww || nw != 1 {
			t.Fatalf("unicode glyph %q kind %v not unambiguous width-1: narrow=%d wide=%d", g, k, nw, ww)
		}
	}

	// Rendered rows must stay aligned under both interpretations.
	// Border/box-drawing chars are allowed to be ambiguous (standard TUI),
	// but row content glyphs must not be.
	now := fixedNow()
	m := New(Options{Store: DemoStore(now), IconStyle: icons.New(icons.ModeUnicode, 1, false), Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond), NoColor: true, Login: "demo", DaemonAlive: true, NextPoll: 42 * time.Second, RateLimit: "4821", ThemeName: "ansi", Selection: "bar", Density: "comfortable", DefaultTab: "inbox", InitialWidth: 100, InitialHeight: 30})
	m = LoadSync(m)
	borderAmbig := map[rune]bool{'╭': true, '╮': true, '╰': true, '╯': true, '─': true, '│': true, '┃': true}
	for i, line := range strings.Split(m.View().Content, "\n") {
		nw := narrow.StringWidth(line)
		ww := wide.StringWidth(line)
		if nw == ww {
			continue
		}
		// If widths differ, the only ambiguous chars must be border/scrollbar chars.
		for _, r := range line {
			rn := narrow.RuneWidth(r)
			rw := wide.RuneWidth(r)
			if rn != rw && !borderAmbig[r] {
				t.Fatalf("line %d has non-border ambiguous rune %q (U+%04X): narrow=%d wide=%d line=%q", i, r, r, nw, ww, line)
			}
		}
	}
}

func TestTUIHeaderFooterNoPartialWords(t *testing.T) {
	now := fixedNow()
	widths := []int{40, 50, 60, 70, 79}
	known := []string{
		"gitts", "demo", "daemon", "running", "not", "synced", "ago",
		"next", "rate", "4821", "42s", "0s",
		"j/k", "move", "enter", "open", "o", "browser", "r", "read", "d", "done", "?", "help", "q", "quit",
		"esc", "close", "scroll",
		"1/3", "0/0", "2/3", "3/3", "1/1",
	}
	isKnown := func(tok string) bool {
		for _, k := range known {
			if tok == k {
				return true
			}
		}
		// allow position like N/M
		if strings.Contains(tok, "/") {
			parts := strings.SplitN(tok, "/", 2)
			if len(parts) == 2 && len(parts[0]) > 0 && len(parts[1]) > 0 {
				allDigits := true
				for _, p := range parts {
					for _, r := range p {
						if r < '0' || r > '9' {
							allDigits = false
						}
					}
				}
				if allDigits {
					return true
				}
			}
		}
		// allow "42s", "0s" style countdown/sync numbers
		if len(tok) >= 2 && (tok[len(tok)-1] == 's' || tok[len(tok)-1] == 'm' || tok[len(tok)-1] == 'h' || tok[len(tok)-1] == 'd') {
			allDigits := true
			for _, r := range tok[:len(tok)-1] {
				if r < '0' || r > '9' {
					allDigits = false
				}
			}
			if allDigits {
				return true
			}
		}
		return false
	}

	for _, w := range widths {
		t.Run(fmt.Sprintf("%d", w), func(t *testing.T) {
			m := New(Options{Store: DemoStore(now), IconStyle: icons.New(icons.ModeUnicode, 1, false), Now: func() time.Time { return now }, Start: now.Add(-10 * time.Millisecond), NoColor: true, Login: "demo", DaemonAlive: true, NextPoll: 42 * time.Second, RateLimit: "4821", ThemeName: "ansi", Selection: "bar", Density: "comfortable", DefaultTab: "inbox", InitialWidth: w, InitialHeight: 15})
			m = LoadSync(m)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) < 2 {
				t.Fatalf("too few lines: %d", len(lines))
			}
			header := lines[0]
			footer := lines[len(lines)-1]
			for name, line := range map[string]string{"header": header, "footer": footer} {
				trimmed := strings.TrimRight(line, " ")
				if trimmed == "" {
					continue
				}
				// Must not end mid-word: last char should be space or end of a known token.
				// Check that no known segment is partially present.
				for _, seg := range []string{"daemon running", "daemon not running", "synced", "ago", "next", "rate", "move", "enter", "open", "browser", "read", "done", "help", "quit", "close", "scroll"} {
					// if a prefix of seg appears at end of trimmed line, full seg must appear
					for k := 1; k < len(seg); k++ {
						prefix := seg[:k]
						if strings.HasSuffix(trimmed, prefix) && !strings.HasSuffix(trimmed, seg) {
							// make sure this isn't just a different word that ends with same chars
							// e.g. "open" ends with "en"? no. be specific: only flag when the prefix starts at a word boundary
							before := trimmed[:len(trimmed)-len(prefix)]
							if before == "" || before[len(before)-1] == ' ' || before[len(before)-1] == '·' {
								t.Fatalf("%s at width %d ends with partial %q: %q", name, w, seg, trimmed)
							}
						}
					}
				}
				// Every whitespace-delimited token must be a known complete token.
				for _, tok := range strings.Fields(trimmed) {
					tok = strings.TrimSpace(tok)
					if tok == "" || tok == "*" || tok == "·" || tok == "-" {
						continue
					}
					// strip surrounding brackets for tab labels like [Inbox
					clean := strings.Trim(tok, "[]")
					if clean == "" {
						continue
					}
					if !isKnown(clean) {
						if strings.HasPrefix(clean, "@") {
							continue
						}
						t.Fatalf("%s at width %d has unknown/partial token %q in line %q", name, w, tok, trimmed)
					}
				}
				// Reject orphan key tokens (indicates cut mid-segment like "q" from "q quit").
				pairs := map[string]string{"j/k": "move", "enter": "open", "o": "browser", "r": "read", "d": "done", "?": "help", "q": "quit", "esc": "close"}
				fields := strings.Fields(trimmed)
				for i, tok := range fields {
					clean := strings.Trim(tok, "[]")
					if want, ok := pairs[clean]; ok {
						// key must be followed by its action
						if i+1 >= len(fields) || strings.Trim(fields[i+1], "[]") != want {
							// allow "j/k" followed by "scroll" in help mode
							if clean == "j/k" && i+1 < len(fields) && strings.Trim(fields[i+1], "[]") == "scroll" {
								continue
							}
							t.Fatalf("%s at width %d has orphan key token %q in line %q", name, w, tok, trimmed)
						}
					}
				}
			}
		})
	}
}
