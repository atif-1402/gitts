package icons

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/atif-1402/gitts/internal/model"
)

// allModes is every glyph mode a renderer can be asked for.
func allModes() []string { return []string{ModeNerd, ModeUnicode, ModeASCII} }

func TestGlyphIsPaddedAndFixedWidth(t *testing.T) {
	for _, mode := range allModes() {
		for _, padding := range []int{1, 2, 5} {
			t.Run(mode, func(t *testing.T) {
				s := New(mode, padding, false)
				if s.Padding() != padding {
					t.Errorf("Padding() = %d, want %d", s.Padding(), padding)
				}

				widths := map[int]bool{}
				for _, k := range allKinds() {
					got := s.Glyph(k)
					widths[ansi.StringWidth(got)] = true

					if !strings.HasSuffix(got, strings.Repeat(" ", padding)) {
						t.Errorf("Glyph(%q) = %q, want it to end with %d spaces", k, got, padding)
					}
					if strings.TrimSpace(got) == "" {
						t.Errorf("Glyph(%q) = %q, want a visible glyph", k, got)
					}
				}
				if len(widths) != 1 {
					t.Errorf("Glyph widths differ across kinds: %v (a column would not line up)", widths)
				}
				if s.Width() < 1 {
					t.Errorf("Width() = %d, want at least the padding", s.Width())
				}
			})
		}
	}
}

// TestEveryPrivateUseGlyphHasTrailingPadding is the project rule, stated as a
// test: a private-use-area rune may never be emitted without spaces after it.
func TestEveryPrivateUseGlyphHasTrailingPadding(t *testing.T) {
	for _, mode := range allModes() {
		for _, padding := range []int{1, 2, 3} {
			s := New(mode, padding, false)
			for _, k := range allKinds() {
				for _, got := range []string{s.Glyph(k), s.GlyphItem(model.Item{Kind: k})} {
					// Rune indices, not byte offsets: a Nerd glyph is three
					// bytes wide, so counting bytes would look past the
					// padding and report a false failure.
					runes := []rune(got)
					for i, r := range runes {
						if !isPrivateUse(r) {
							continue
						}
						following := 0
						for j := i + 1; j < len(runes) && runes[j] == ' '; j++ {
							following++
						}
						if following < padding {
							t.Errorf("mode=%s kind=%q glyph=%q: %d spaces follow, want %d",
								mode, k, got, following, padding)
						}
					}
				}
			}
		}
	}
}

// TestNonNerdModesHaveNoPrivateUseGlyphs: ascii and unicode must never show a
// private-use rune, because those modes exist for terminals without a Nerd
// Font.
func TestNonNerdModesHaveNoPrivateUseGlyphs(t *testing.T) {
	for _, mode := range []string{ModeASCII, ModeUnicode} {
		s := New(mode, DefaultPadding, false)
		for _, k := range allKinds() {
			got := s.Glyph(k)
			if n := privateUseCount(got); n != 0 {
				t.Errorf("mode=%s Glyph(%q) = %q contains %d private-use runes", mode, k, got, n)
			}
		}
	}
}

// TestPlainEmitsNothing: --plain and a suppressed style must produce an empty
// lead, so no renderer can accidentally show a glyph.
func TestPlainEmitsNothing(t *testing.T) {
	for _, mode := range append(allModes(), "nonsense") {
		s := New(mode, 4, true)
		if !s.Plain() || s.Mode() != "none" {
			t.Errorf("mode=%s: Plain()/Mode() = %v/%q", mode, s.Plain(), s.Mode())
		}
		if s.Width() != 0 {
			t.Errorf("mode=%s: Width() = %d, want 0", mode, s.Width())
		}
		for _, k := range allKinds() {
			if got := s.Glyph(k); got != "" {
				t.Errorf("mode=%s plain Glyph(%q) = %q, want empty", mode, k, got)
			}
			if got := s.GlyphItem(model.Item{Kind: k}); got != "" {
				t.Errorf("mode=%s plain GlyphItem(%q) = %q, want empty", mode, k, got)
			}
		}
	}
}

// TestDefaultPaddingIsTwo pins the default the config ships with.
func TestDefaultPaddingIsTwo(t *testing.T) {
	if DefaultPadding != 2 {
		t.Errorf("DefaultPadding = %d, want 2", DefaultPadding)
	}
	// Nonsensical configured padding falls back to the default rather than
	// producing an unpadded glyph.
	for _, bad := range []int{0, -1, -99} {
		s := New(ModeNerd, bad, false)
		if s.Padding() != DefaultPadding {
			t.Errorf("New(nerd, %d).Padding() = %d, want %d", bad, s.Padding(), DefaultPadding)
		}
	}
}

// TestUnknownModeFallsBackToNerd keeps a typo in the config from silently
// dropping every glyph.
func TestUnknownModeFallsBackToNerd(t *testing.T) {
	s := New("wibble", 2, false)
	if s.Mode() != ModeNerd {
		t.Errorf("Mode() = %q, want nerd", s.Mode())
	}
	if privateUseCount(s.Glyph(model.KindIssue)) != 1 {
		t.Errorf("Glyph(issue) = %q, want the Nerd codepoint", s.Glyph(model.KindIssue))
	}
}

// TestGlyphItemMergedPullRequest: only nerd mode distinguishes a merged PR.
func TestGlyphItemMergedPullRequest(t *testing.T) {
	merged := model.Item{Kind: model.KindPullRequest, State: "merged"}
	open := model.Item{Kind: model.KindPullRequest, State: "open"}

	nerd := New(ModeNerd, 2, false)
	if nerd.GlyphItem(merged) == nerd.GlyphItem(open) {
		t.Error("nerd mode does not distinguish a merged PR")
	}
	if got := nerd.GlyphItem(merged); !strings.HasSuffix(got, "  ") {
		t.Errorf("merged glyph = %q, want it padded too", got)
	}

	for _, mode := range []string{ModeASCII, ModeUnicode} {
		s := New(mode, 2, false)
		if s.GlyphItem(merged) != s.GlyphItem(open) {
			t.Errorf("mode=%s distinguishes a merged PR; only nerd mode should", mode)
		}
	}
}

// TestRowAlignment walks a realistic table and checks every lead cell has the
// same display width, which is what keeps the repo column straight.
func TestRowAlignment(t *testing.T) {
	items := []model.Item{
		{Kind: model.KindIssue, State: "open"},
		{Kind: model.KindPullRequest, State: "merged"},
		{Kind: model.KindPullRequest, State: "open"},
		{Kind: model.KindDiscussion},
		{Kind: model.KindRelease},
		{Kind: model.KindCommit},
		{Kind: model.KindCheckSuite},
		{Kind: model.KindInvitation},
		{Kind: model.KindSecurityAlert},
		{Kind: model.KindOther},
	}
	for _, mode := range allModes() {
		s := New(mode, DefaultPadding, false)
		seen := map[int]bool{}
		for _, it := range items {
			lead := s.GlyphItem(it)
			seen[ansi.StringWidth(lead)] = true
			// What a row actually looks like: lead + a fixed column.
			row := lead + truncateForTest("omacom/omarchy-theme-registry#66", 40)
			_ = row
		}
		if len(seen) != 1 {
			t.Errorf("mode=%s: lead widths %v, want exactly one", mode, seen)
		}
	}
}

// TestCodepointsMatchTheBrief pins the hint values sent to the notification
// server (the `omarchy-glyph` hint takes a number, so no padding applies).
func TestCodepointsMatchTheBrief(t *testing.T) {
	tests := []struct {
		kind model.Kind
		want int
	}{
		{model.KindPullRequest, 0xf407},
		{model.KindIssue, 0xf41b},
		{model.KindDiscussion, 0xf442},
		{model.KindRelease, 0xf412},
		{model.KindCommit, 0xf417},
		{model.KindCheckSuite, 0xf49a},
		{model.KindInvitation, 0xf49a},
		{model.KindSecurityAlert, 0xf49a},
		{model.KindOther, 0xf49a},
	}
	for _, tt := range tests {
		if got := Codepoint(tt.kind); got != tt.want {
			t.Errorf("Codepoint(%q) = %#x, want %#x", tt.kind, got, tt.want)
		}
	}
	if got := CodepointItem(model.Item{Kind: model.KindPullRequest, State: "merged"}); got != 0xf419 {
		t.Errorf("CodepointItem(merged PR) = %#x, want 0xf419", got)
	}
}

// --- the source scan -------------------------------------------------------
//
// These two tests walk the whole module and fail if a glyph is built
// anywhere except this package (and model, which owns the codepoint table).
// That is what makes "never ad hoc at call sites" an enforced rule rather
// than a convention.

var (
	// \uE000-\uFFFF private-use escapes as they appear in Go source.
	puaEscape = regexp.MustCompile(`\\u[fE][0-9a-fA-F]{3}`)
	// The raw private-use runes themselves, for anyone who pastes a glyph.
	puaRaw = func(s string) bool { return privateUseCount(s) > 0 }
)

// allowedDirs are the only directories permitted to mention glyph codepoints.
var allowedDirs = []string{
	string(filepath.Join("internal", "icons")),
	string(filepath.Join("internal", "model")),
}

func TestNoGlyphsAreBuiltOutsideIcons(t *testing.T) {
	root := moduleRoot(t)
	var offenders []string

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "bin" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isAllowed(rel) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		switch {
		case puaEscape.MatchString(src):
			offenders = append(offenders, rel+": private-use escape")
		case puaRaw(src):
			offenders = append(offenders, rel+": private-use rune literal")
		case strings.Contains(src, "NerdGlyph"):
			// The codepoint table is model's, but only icons may turn it
			// into something printable.
			offenders = append(offenders, rel+": calls model.NerdGlyph directly")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("glyphs must be built through internal/icons only:\n  %s",
			strings.Join(offenders, "\n  "))
	}
}

func isAllowed(relSlash string) bool {
	for _, dir := range allowedDirs {
		if strings.HasPrefix(relSlash, filepath.ToSlash(dir)+"/") {
			return true
		}
	}
	return false
}

// moduleRoot walks up from the package directory until it finds go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above " + dir)
		}
		dir = parent
	}
}

// --- helpers ---------------------------------------------------------------

func privateUseCount(s string) int {
	n := 0
	for _, r := range s {
		if isPrivateUse(r) {
			n++
		}
	}
	return n
}

// isPrivateUse reports whether r is in the Unicode private use areas, where
// Nerd Font glyphs live.
func isPrivateUse(r rune) bool {
	return (r >= 0xE000 && r <= 0xF8FF) || (r >= 0xF0000 && r <= 0xFFFFD) ||
		(r >= 0x100000 && r <= 0x10FFFD)
}

func truncateForTest(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
