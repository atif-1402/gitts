// Package sanitize makes strings that come from strangers safe to print and
// safe to put in a notification body: no ANSI/OSC escapes, no control
// characters, no markup injection, and display-width-aware truncation.
package sanitize

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Strip removes ANSI/OSC/DCS escape sequences and every control character
// except newline and tab, which survive because comment bodies are multi-line.
// Invalid UTF-8 bytes are dropped. The result contains no ESC byte at all.
func Strip(s string) string {
	if s == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		// Byte-level checks first: a raw 0x9B/0x9D is not valid UTF-8, so
		// DecodeRuneInString would report RuneError and we would miss it.
		// Landing on such a byte is safe: continuation bytes inside a valid
		// multi-byte rune are never visited, because we always advance by
		// the decoded size.
		switch s[i] {
		case '\x1b': // ESC
			i = skipEscape(s, i+1)
			continue
		case '\x9b': // CSI as a raw C1 byte, e.g. "\x9b31m"
			i = skipCSI(s, i+1)
			continue
		case '\x9d': // OSC as a raw C1 byte, e.g. "\x9d0;;evil\a"
			i = skipStringSeq(s, i+1)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\x9b': // CSI as a proper UTF-8 encoded C1 rune
			i = skipCSI(s, i+1)
		case r == '\x9d': // OSC as a proper UTF-8 encoded C1 rune
			i = skipStringSeq(s, i+1)
		case r == utf8.RuneError && size == 1:
			i++ // invalid UTF-8 byte: drop it
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			// C0 (minus \n and \t) and C1 controls, plus DEL.
			if r == '\n' || r == '\t' {
				out.WriteRune(r)
			}
			i += size
		case isZeroWidth(r):
			// Zero-width / bidi format chars: remove (do not replace with space).
			i += size
		default:
			out.WriteRune(r)
			i += size
		}
	}
	return out.String()
}

// Line returns s as one safe line: escapes and controls stripped, then all
// whitespace collapsed to single spaces. Use it for titles, actors, reasons
// and anything else that must not break a row or a notification body.
func Line(s string) string {
	return strings.Join(strings.Fields(Strip(s)), " ")
}

func isZeroWidth(r rune) bool {
	switch {
	case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060' || r == rune(0xFEFF):
		return true
	case r >= '\u200e' && r <= '\u200f': // LRM, RLM
		return true
	case r >= '\u202a' && r <= '\u202e': // bidi overrides
		return true
	case r >= '\u2066' && r <= '\u2069': // bidi isolates
		return true
	default:
		return false
	}
}

// EscapeMarkup escapes the characters freedesktop notification servers parse
// as body markup (section 2). Apply it to every GitHub-sourced string that
// goes into a notification body.
func EscapeMarkup(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// Truncate cuts s to at most width display cells, adding a trailing ellipsis
// when it had to cut. Width accounting is grapheme- and wide-rune-aware, so
// CJK and emoji are never split in half.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// skipEscape consumes an escape sequence that starts at i (the byte after
// ESC) and returns the index just past it.
func skipEscape(s string, i int) int {
	if i >= len(s) {
		return len(s)
	}
	switch c := s[i]; {
	case c == '[': // CSI: parameter/intermediate bytes then a final byte
		return skipCSI(s, i+1)
	case c == ']' || c == 'P' || c == 'X' || c == '^' || c == '_':
		// OSC / DCS / SOS / PM / APC: a string terminated by BEL or ST.
		return skipStringSeq(s, i+1)
	case c >= 0x20 && c <= 0x2f:
		// Intermediate bytes, then a final byte: ESC ( B, ESC # 8, ...
		j := i
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) {
			j++ // the final byte
		}
		return j
	default:
		// Two-character sequence: ESC 7, ESC =, ESC c, ...
		return i + 1
	}
}

// skipCSI consumes a CSI sequence body (already past "\x1b[") up to and
// including its final byte in 0x40-0x7E.
func skipCSI(s string, i int) int {
	for i < len(s) {
		c := s[i]
		i++
		if c >= 0x40 && c <= 0x7e {
			return i
		}
	}
	return i // unterminated: swallow the rest
}

// skipStringSeq consumes an OSC/DCS/... string body (already past its intro)
// up to and including BEL or the string terminator ESC \.
func skipStringSeq(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case 0x07: // BEL
			return i + 1
		case 0x1b:
			if i+1 < len(s) && s[i+1] == '\\' { // ST = ESC \
				return i + 2
			}
			return i // a fresh ESC: let the main loop classify it
		}
		i++
	}
	return i // unterminated: swallow the rest
}
