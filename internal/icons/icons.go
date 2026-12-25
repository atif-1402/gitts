// Package icons is the only place in gitts that turns a kind into a glyph.
//
// The rule for the whole project: a Nerd Font glyph is always followed by
// padding spaces (two by default, icons.padding), because such a glyph often
// paints over more than the single cell the terminal reserved for it. Every
// helper here returns a lead string whose display width is the same for every
// kind, so callers can simply concatenate and their columns stay aligned.
//
// Call sites must use this package. Nothing else may build a glyph string:
// the test in this package scans the source tree and fails if a private-use
// rune or a model.NerdGlyph call shows up anywhere else.
package icons

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/atif-1402/gitts/internal/model"
)

// DefaultPadding is how many spaces follow a glyph when icons.padding is
// unset or nonsensical. Two is the project rule: one cell is not enough.
const DefaultPadding = 2

// The glyph modes, matching icons.tui in the config.
const (
	ModeNerd    = "nerd"    // Nerd Font Octicons codepoints (private use area)
	ModeUnicode = "unicode" // plain Unicode symbols any font has
	ModeASCII   = "ascii"   // two-letter ASCII tags, no symbols at all
)

// Style decides which glyphs a run of output uses. The zero value is not
// usable; call New.
type Style struct {
	mode      string
	padding   int
	plain     bool
	cellWidth int // display width of Glyph(), the same for every kind
}

// New builds a Style. mode is icons.tui (nerd | unicode | ascii); anything
// unrecognised falls back to nerd, which is what the TUI defaults to.
// padding is icons.padding: values below 1 fall back to DefaultPadding,
// because a glyph with no padding is exactly the bug this package exists to
// prevent. plain (--plain, or a mode that must not show private-use runes)
// suppresses the glyph entirely.
func New(mode string, padding int, plain bool) Style {
	if padding < 1 {
		padding = DefaultPadding
	}
	switch mode {
	case ModeNerd, ModeUnicode, ModeASCII:
	default:
		mode = ModeNerd
	}
	st := Style{mode: mode, padding: padding, plain: plain}
	if plain {
		return st
	}
	// The fixed width is the widest glyph in this mode plus the padding, so
	// a mode with a two-cell symbol still produces one aligned column.
	for _, k := range allKinds() {
		w := ansi.StringWidth(st.render(k, model.NerdGlyph(k))) + padding
		if w > st.cellWidth {
			st.cellWidth = w
		}
	}
	// The merged-PR glyph is only reachable through GlyphItem.
	if w := ansi.StringWidth(st.render(model.KindPullRequest, model.NerdGlyphMerged())) + padding; w > st.cellWidth {
		st.cellWidth = w
	}
	return st
}

// Mode reports the glyph mode in use.
func (s Style) Mode() string {
	if s.plain {
		return "none"
	}
	return s.mode
}

// Padding reports how many spaces follow each glyph.
func (s Style) Padding() int {
	if s.plain {
		return 0
	}
	return s.padding
}

// WrapMark returns a continuation marker used when a single token must be hard-broken.
func (s Style) WrapMark() string {
	if s.plain {
		return "\\"
	}
	switch s.mode {
	case ModeASCII:
		return "\\"
	case ModeUnicode:
		return ">"
	default:
		return "↪"
	}
}

// Plain reports whether glyphs are suppressed altogether.
func (s Style) Plain() bool { return s.plain }

// Glyph returns the lead cell for a kind: the glyph, the padding spaces the
// project rule demands, and any extra spaces needed to reach the fixed width
// of this style. Every kind returns a string of the same display width, so
// rows stay aligned without the caller measuring anything.
func (s Style) Glyph(k model.Kind) string {
	return s.lead(k, model.NerdGlyph(k))
}

// GlyphItem is Glyph with the state-aware extras: a merged pull request gets
// its own glyph in nerd mode.
func (s Style) GlyphItem(item model.Item) string {
	if item.Kind == model.KindPullRequest && item.State == "merged" && s.mode == ModeNerd {
		return s.lead(item.Kind, model.NerdGlyphMerged())
	}
	return s.Glyph(item.Kind)
}

// Width is the display width of the lead cell: what Glyph always occupies.
// It is 0 for a plain run. It is computed from the glyph set, never from a
// rendered Glyph, so there is no recursion between the two.
func (s Style) Width() int {
	if s.plain {
		return 0
	}
	return s.cellWidth
}

// Codepoint is the raw Nerd Font codepoint for a kind, for the notification
// hint `omarchy-glyph`, which takes a number rather than a string and so has
// no padding to worry about. It is here (not in model) so that this package
// stays the single door to every glyph in the project.
func Codepoint(k model.Kind) int {
	return int(model.NerdGlyph(k))
}

// CodepointItem is Codepoint with the state-aware merged-PR glyph.
func CodepointItem(item model.Item) int {
	return int(model.NerdGlyphItem(item))
}

// lead assembles glyph + padding, padded out to the style's fixed width.
func (s Style) lead(k model.Kind, glyph rune) string {
	if s.plain {
		return ""
	}
	core := s.render(k, glyph)
	// The rule first: padding immediately after the glyph.
	out := core + strings.Repeat(" ", s.padding)
	// Then fill to the fixed width, so a mode whose glyphs are not all the
	// same width (a two-cell symbol, say) still lines up.
	if fill := s.cellWidth - ansi.StringWidth(out); fill > 0 {
		out += strings.Repeat(" ", fill)
	}
	return out
}

// allKinds is every kind a lead cell can be built for.
func allKinds() []model.Kind {
	return []model.Kind{
		model.KindPullRequest,
		model.KindIssue,
		model.KindDiscussion,
		model.KindRelease,
		model.KindCommit,
		model.KindCheckSuite,
		model.KindInvitation,
		model.KindSecurityAlert,
		model.KindOther,
	}
}

// render picks the visible glyph for a kind in the current mode.
func (s Style) render(k model.Kind, glyph rune) string {
	switch s.mode {
	case ModeASCII:
		return asciiTag(k)
	case ModeUnicode:
		return unicodeSymbol(k)
	default:
		return string(glyph)
	}
}

// asciiTag is the two-letter tag used by icons.tui = "ascii". Two cells, so
// the lead column is a little wider than the symbol modes but still fixed.
func asciiTag(k model.Kind) string {
	switch k {
	case model.KindPullRequest:
		return "PR"
	case model.KindIssue:
		return "IS"
	case model.KindDiscussion:
		return "DS"
	case model.KindRelease:
		return "RL"
	case model.KindCommit:
		return "CM"
	default:
		// The bell group: check suites, invitations, alerts, other.
		return "--"
	}
}

// unicodeSymbol is the icons.tui = "unicode" set: symbols that exist in an
// ordinary font, never in the private use area, never emoji, and never
// East Asian ambiguous-width (terminals disagree on 1 vs 2 cells).
func unicodeSymbol(k model.Kind) string {
	switch k {
	case model.KindPullRequest:
		return ">"
	case model.KindIssue:
		return "o"
	case model.KindDiscussion:
		return "~"
	case model.KindRelease:
		return "^"
	case model.KindCommit:
		return "+"
	default:
		return "-"
	}
}
