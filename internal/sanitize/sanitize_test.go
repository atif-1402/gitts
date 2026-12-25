package sanitize

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The corpus is the important part of these tests: every row is a real way a
// hostile title, username or comment body has been used to attack a terminal
// or a notification body.
func TestStripRemovesInjection(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "fix the flaky test", "fix the flaky test"},
		{"empty", "", ""},
		{"csi color", "\x1b[31mred\x1b[0m", "red"},
		{"csi cursor move", "before\x1b[2Jafter", "beforeafter"},
		{"csi erase line", "title\x1b[K", "title"},
		{"osc52 clipboard", "hi\x1b]52;c;cm91dGU=\x07", "hi"},
		{"osc52 with ST", "hi\x1b]52;c;bm90dGU=\x1b\\", "hi"},
		{"osc title", "\x1b]0;evil title\x07ok", "ok"},
		{"c1 csi", "a\x9b31mb", "ab"},
		{"c1 osc", "a\x9d0;;x\x07b", "ab"},
		{"dcs", "a\x1bP1;2|payload\x1b\\b", "ab"},
		{"sos", "a\x1bXsecret\x1b\\b", "ab"},
		{"apc", "a\x1b_extra\x07b", "ab"},
		{"charset designation", "a\x1b(Bb", "ab"},
		{"charset designation g1", "a\x1b)0b", "ab"},
		{"two char esc", "a\x1b7b\x1b8c", "abc"},
		{"nul", "a\x00b", "ab"},
		{"bell", "a\x07b", "ab"},
		{"backspace", "a\x08b", "ab"},
		{"carriage return", "a\rb", "ab"},
		{"vertical tab", "a\x0bb", "ab"},
		{"del", "a\x7fb", "ab"},
		{"c1 controls", "a\x80\x85\x9fb", "ab"},
		{"newline survives", "line1\nline2", "line1\nline2"},
		{"tab survives", "a\tb", "a\tb"},
		{"invalid utf8", "a\xffb", "ab"},
		{"nested escape", "\x1b[1;32m\x1b]8;;http://evil\aok", "ok"},
		{"unterminated csi", "a\x1b[38;5;1", "a"},
		{"unterminated osc", "a\x1b]52;c;cm91dGU", "a"},
		{"unicode kept", "héllo — ünïcode ✓", "héllo — ünïcode ✓"},
		{"emoji kept", "party 🎉 time", "party 🎉 time"},
		{"zero-width space removed", "a\u200bb", "ab"},
		{"zwnj removed", "a\u200cb", "ab"},
		{"zwj removed", "a\u200db", "ab"},
		{"word joiner removed", "a\u2060b", "ab"},
		{"bidi marks removed", "a\u200e\u200fb", "ab"},
		{"bidi overrides removed", "a\u202a\u202eb", "ab"},
		{"bom removed", "a\xef\xbb\xbfb", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Strip(tt.in)
			if got != tt.want {
				t.Errorf("Strip(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if strings.ContainsRune(got, '\x1b') {
				t.Errorf("Strip(%q) still contains ESC: %q", tt.in, got)
			}
			for _, r := range got {
				if r < 0x20 && r != '\n' && r != '\t' {
					t.Errorf("Strip(%q) left control rune %#x in %q", tt.in, r, got)
				}
				if r >= 0x7f && r <= 0x9f {
					t.Errorf("Strip(%q) left C1 control rune %#x in %q", tt.in, r, got)
				}
			}
		})
	}
}

func TestLineCollapsesWhitespace(t *testing.T) {
	tests := []struct{ in, want string }{
		{"  a   b  ", "a b"},
		{"a\nb\tc", "a b c"},
		{"\x1b[31mred\x1b[0m\n\nnext", "red next"},
		{"zero-width\u200b characters", "zero-width characters"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Line(tt.in); got != tt.want {
			t.Errorf("Line(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEscapeMarkup(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{"<script>alert(1)</script>", "&lt;script&gt;alert(1)&lt;/script&gt;"},
		{"a & b", "a &amp; b"},
		{"&amp;", "&amp;amp;"}, // escape once, never twice-folded input
		{"<img src=x onerror=alert(1)>", "&lt;img src=x onerror=alert(1)&gt;"},
	}
	for _, tt := range tests {
		if got := EscapeMarkup(tt.in); got != tt.want {
			t.Errorf("EscapeMarkup(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"fits", "hello", 10, "hello"},
		{"exact", "hello", 5, "hello"},
		{"cut ascii", "hello world", 8, "hello w…"},
		{"width zero", "hello", 0, ""},
		{"negative", "hello", -3, ""},
		{"wide rune not split", "日本語のタイトル", 4, "日…"},
		{"wide rune exact", "日本", 4, "日本"},
		{"single cell", "hello", 1, "…"},
		{"emoji grapheme", "🎉🎉🎉", 4, "🎉…"},
		{"combining kept", "éx", 10, "éx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Truncate(tt.in, tt.width)
			if got != tt.want {
				t.Errorf("Truncate(%q, %d) = %q, want %q", tt.in, tt.width, got, tt.want)
			}
		})
	}
}

// TestTruncateNeverExceedsWidth checks the invariant the TUI row renderer
// relies on: a truncated row is never wider than the budget.
func TestTruncateNeverExceedsWidth(t *testing.T) {
	inputs := []string{
		"short",
		"a very long ASCII title that will certainly need cutting somewhere",
		"日本語のとても長いタイトル文字列テスト",
		"🎉🎉🎉🎉🎉🎉🎉🎉",
		"\x1b[31mcoloured\x1b[0m and long",
	}
	for _, in := range inputs {
		for w := 0; w <= 40; w++ {
			if got := ansi.StringWidth(Truncate(in, w)); got > w {
				t.Errorf("Truncate(%q, %d) is %d cells wide", in, w, got)
			}
		}
	}
}
