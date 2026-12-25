package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/sanitize"
)

func (m Model) renderTabs(w int) string {
	parts := make([]string, 0, tabCount)
	for i := Tab(0); i < tabCount; i++ {
		label := i.String()
		count := m.tabs[i].count
		if m.tabs[i].loaded || i == m.active {
			label = fmt.Sprintf("%s %d", label, count)
		}
		// tab number hint not shown in label to save space; 1-6 work
		if i == m.active {
			parts = append(parts, m.theme.TabActive.Render("["+label+"]"))
		} else {
			parts = append(parts, m.theme.TabInactive.Render(" "+label+" "))
		}
	}
	line := strings.Join(parts, " ")
	return m.theme.Normal.Width(w).MaxWidth(w).Render(truncateDisplay(line, w))
}

func (m Model) renderBody(w, h int) string {
	ts := m.tabs[m.active]
	if !ts.loaded {
		return padLines(m.theme.Dim.Render("Loading..."), w, h)
	}
	if len(ts.items) == 0 {
		msg := emptyMessage(m.active)
		return padLines(m.theme.Dim.Render(msg), w, h)
	}

	ts = visibleTabState(ts, h)
	end := ts.offset + h
	if end > len(ts.items) {
		end = len(ts.items)
	}
	lines := make([]string, 0, h)
	for idx := ts.offset; idx < end; idx++ {
		lines = append(lines, m.renderRow(ts.items[idx], idx == ts.cursor, w))
	}
	return padLines(strings.Join(lines, "\n"), w, h)
}

func visibleTabState(ts tabState, h int) tabState {
	if h <= 0 {
		h = 1
	}
	if ts.cursor < ts.offset {
		ts.offset = ts.cursor
	}
	if ts.cursor >= ts.offset+h {
		ts.offset = ts.cursor - h + 1
	}
	if ts.offset < 0 {
		ts.offset = 0
	}
	return ts
}

func (m Model) renderRow(it model.Item, selected bool, w int) string {
	// Every string from GitHub must be sanitized before terminal rendering.
	title := sanitize.Line(it.Title)
	repo := sanitize.Line(it.Repo)
	reason := sanitize.Line(string(it.Reason))
	state := sanitize.Line(it.State)
	actor := sanitize.Line(it.Actor)
	_ = actor

	dot := " "
	if it.Unread {
		dot = "●"
	}
	kind := m.kindGlyph(it.Kind)
	st := stateBadge(state, it.Kind)
	reasonChip := reasonLabel(reason)
	age := relativeAge(m.now(), it.UpdatedAt)

	// Fixed-ish columns: dot(1) kind(2) state(8) reason(12) repo(22) title(rest) age(4)
	stateW := 8
	reasonW := 12
	repoW := 22
	ageW := 5
	prefix := fmt.Sprintf("%s %s %-*s %-*s ", dot, kind, stateW, truncPad(st, stateW), reasonW, truncPad(reasonChip, reasonW))
	repoPart := truncPad(repo, repoW) + "  "
	suffix := " " + truncPad(age, ageW)

	prefixW := lipgloss.Width(prefix)
	repoPartW := lipgloss.Width(repoPart)
	suffixW := lipgloss.Width(suffix)
	titleW := w - prefixW - repoPartW - suffixW
	if titleW < 10 {
		titleW = 10
	}
	title = truncPad(title, titleW)

	line := prefix + repoPart + title + suffix
	line = truncateDisplay(line, w)
	// pad to width so selection background is consistent
	pad := w - lipgloss.Width(line)
	if pad > 0 {
		line += strings.Repeat(" ", pad)
	}

	if selected {
		return m.theme.Selected.Render(line)
	}
	// subtle styling: dim repo owner? keep simple and column-safe
	return m.theme.Normal.Render(line)
}

func (m Model) kindGlyph(k model.Kind) string {
	return m.icons.Glyph(k)
}

func stateBadge(state string, kind model.Kind) string {
	if state == "" {
		return string(kind)
	}
	switch strings.ToLower(state) {
	case "open":
		return "open"
	case "closed":
		return "closed"
	case "merged":
		return "merged"
	case "draft":
		return "draft"
	case "answered":
		return "answered"
	default:
		return state
	}
}

func reasonLabel(reason string) string {
	reason = strings.ReplaceAll(reason, "_", " ")
	if reason == "" {
		return "-"
	}
	return reason
}

func relativeAge(now, t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func emptyMessage(tab Tab) string {
	switch tab {
	case TabInbox:
		return "Inbox zero. You're all caught up."
	case TabHistory:
		return "No history yet."
	default:
		return "Nothing here."
	}
}

func (m Model) renderBottomBar(w int) string {
	if m.showHelp {
		return m.theme.Help.Width(w).MaxWidth(w).Render(m.help.FullHelpView(m.keys.FullHelp()))
	}
	return m.theme.Help.Width(w).MaxWidth(w).Render(m.help.View(m.keys))
}

func padLines(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	// pad width of each line and height
	out := make([]string, 0, h)
	for _, line := range lines {
		out = append(out, truncateDisplay(padRight(line, w), w))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return strings.Join(out, "\n")
}

func padRight(s string, w int) string {
	n := lipgloss.Width(s)
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

func truncateDisplay(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	// rune-safe truncation by display width
	var b strings.Builder
	cur := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if cur+rw > w {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	res := b.String()
	// If we cut, put ellipsis when possible.
	if lipgloss.Width(s) > w && w > 1 {
		b.Reset()
		cur = 0
		limit := w - 1
		for _, r := range s {
			rw := lipgloss.Width(string(r))
			if cur+rw > limit {
				break
			}
			b.WriteRune(r)
			cur += rw
		}
		return b.String() + "…"
	}
	return res
}

func truncPad(s string, w int) string {
	s = truncateDisplay(s, w)
	return padRight(s, w)
}

func lipglossWidth(s string) int { return lipgloss.Width(s) }
