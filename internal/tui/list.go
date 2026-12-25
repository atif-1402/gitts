package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/atif-1402/gitts/internal/model"
)

func (m Model) viewContent() string {
	if m.quitting {
		return ""
	}
	w := m.width
	h := m.height
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 30
	}

	header := m.renderHeader(w)
	tabs := m.renderTabs(w)
	footer := m.renderFooter(w)
	bodyH := h - lipgloss.Height(header) - lipgloss.Height(tabs) - lipgloss.Height(footer)
	if bodyH < 3 {
		bodyH = 3
	}
	body := m.renderBodyLayout(w, bodyH)
	out := strings.Join([]string{header, tabs, body, footer}, "\n")
	out = fitHeight(out, w, h)
	if m.toast != "" && !m.now().After(m.toastUntil) {
		out = m.overlayToast(out, w, h)
	}
	return out
}

type headerSeg struct {
	text string
	dim  bool
}

func (m Model) renderHeader(w int) string {
	left := "gitts"
	if m.opts.Login != "" {
		left += " · @" + sanitizeLine(m.opts.Login)
	}
	dot := "●"
	daemon := "daemon running"
	if !m.opts.DaemonAlive {
		daemon = "daemon not running"
	}
	sync := "syncing..."
	if m.synced {
		ago := m.now().Sub(m.lastSync)
		if ago < 0 {
			ago = 0
		}
		sync = fmt.Sprintf("synced %ds ago", int(ago.Seconds()))
	}

	// Degrade gracefully by dropping whole segments (never cut words).
	// Priority (drop first): rate limit, then countdown, then "synced".
	segments := []headerSeg{{text: dot + " " + daemon, dim: false}, {text: sync, dim: true}}
	if m.opts.NextPoll > 0 {
		segments = append(segments, headerSeg{text: fmt.Sprintf("next %ds", int(m.opts.NextPoll.Seconds())), dim: true})
	}
	if m.opts.RateLimit != "" {
		segments = append(segments, headerSeg{text: "rate " + sanitizeLine(m.opts.RateLimit), dim: true})
	}
	keep := make([]bool, len(segments))
	for i := range keep {
		keep[i] = true
	}
	chosen := filterHeaderSegs(segments, keep)
	for _, drop := range []int{3, 2, 1} { // rate, countdown, synced
		if fitsHeaderSegs(left, chosen, w) {
			break
		}
		if drop < len(keep) {
			keep[drop] = false
		}
		chosen = filterHeaderSegs(segments, keep)
	}
	if !fitsHeaderSegs(left, chosen, w) {
		chosen = []headerSeg{{text: dot + " " + daemon, dim: false}}
	}
	if !fitsHeaderSegs(left, chosen, w) {
		// narrow: keep just "gitts"
		chosen = nil
		left = "gitts"
	}
	// If login makes it too wide, drop login before cutting words.
	if !fitsHeaderSegs(left, chosen, w) && m.opts.Login != "" {
		left = "gitts"
	}
	if !fitsHeaderSegs(left, chosen, w) {
		chosen = nil
	}

	right := m.renderHeaderSegments(chosen)
	if right == "" {
		return padRight(m.theme.TopBar.Render(truncWord(left, w)), w)
	}
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := m.theme.TopBar.Render(left) + strings.Repeat(" ", gap) + right
	if lipgloss.Width(line) > w {
		// drop right side entirely rather than cut words
		line = m.theme.TopBar.Render(truncWord(left, w))
	}
	return padRight(line, w)
}

func filterHeaderSegs(segments []headerSeg, keep []bool) []headerSeg {
	var out []headerSeg
	for i, s := range segments {
		if i < len(keep) && keep[i] {
			out = append(out, s)
		}
	}
	return out
}

func fitsHeaderSegs(left string, segs []headerSeg, w int) bool {
	right := ""
	for i, s := range segs {
		if i > 0 {
			right += "  "
		}
		right += s.text
	}
	if right == "" {
		return lipgloss.Width(left) <= w
	}
	return lipgloss.Width(left)+1+lipgloss.Width(right) <= w
}

func (m Model) renderHeaderSegments(segs []headerSeg) string {
	if len(segs) == 0 {
		return ""
	}
	var parts []string
	for i, s := range segs {
		text := s.text
		if i == 0 {
			if m.theme.NoColor {
				parts = append(parts, text)
			} else if m.opts.DaemonAlive {
				parts = append(parts, m.theme.OK.Render("●")+" "+strings.TrimPrefix(text, "● "))
			} else {
				parts = append(parts, m.theme.Bad.Render("●")+" "+strings.TrimPrefix(text, "● "))
			}
			continue
		}
		if m.theme.NoColor || !s.dim {
			parts = append(parts, text)
		} else {
			parts = append(parts, m.theme.TopBarDim.Render(text))
		}
	}
	return strings.Join(parts, "  ")
}

func (m Model) renderTabs(w int) string {
	type tabSeg struct {
		tab  Tab
		text string
	}
	all := make([]tabSeg, 0, tabCount)
	for i := Tab(0); i < tabCount; i++ {
		label := fmt.Sprintf("%s %d", i.String(), m.tabs[i].count)
		if i == m.active {
			all = append(all, tabSeg{tab: i, text: m.theme.TabActive.Render("[" + label + "]")})
		} else {
			all = append(all, tabSeg{tab: i, text: m.theme.TabInactive.Render(" " + label + " ")})
		}
	}
	render := func(segs []tabSeg) string {
		parts := make([]string, 0, len(segs))
		for _, s := range segs {
			parts = append(parts, s.text)
		}
		return strings.Join(parts, " ")
	}
	segs := all
	if lipgloss.Width(render(segs)) <= w {
		return padRight(render(segs), w)
	}
	// Drop non-active tabs from the right, then left.
	for len(segs) > 1 && lipgloss.Width(render(segs)) > w {
		removed := false
		for i := len(segs) - 1; i >= 0; i-- {
			if segs[i].tab != m.active {
				segs = append(segs[:i], segs[i+1:]...)
				removed = true
				break
			}
		}
		if !removed {
			break
		}
	}
	line := render(segs)
	if lipgloss.Width(line) > w {
		// keep only active tab label as plain text
		for i := Tab(0); i < tabCount; i++ {
			if i == m.active {
				line = truncWord(fmt.Sprintf("[%s %d]", i.String(), m.tabs[i].count), w)
				break
			}
		}
	}
	return padRight(line, w)
}

func (m Model) renderFooter(w int) string {
	// Drop whole segments in priority order (never cut words).
	// Priority (drop first): read, done, browser, open, help, move; keep quit last.
	full := []string{"j/k move", "enter open", "o browser", "r read", "d done", "? help", "q quit"}
	if m.showHelp {
		full = []string{"esc close", "j/k scroll"}
	}
	segs := append([]string{}, full...)
	dropOrder := []string{"r read", "d done", "o browser", "enter open", "? help", "j/k move", "esc close", "j/k scroll"}
	pos := m.positionText()

	render := func(withPos bool) string {
		left := m.renderFooterKeys(strings.Join(segs, "  "))
		if withPos {
			gap := w - lipgloss.Width(left) - lipgloss.Width(pos)
			if gap >= 1 {
				return left + strings.Repeat(" ", gap) + m.theme.FooterDim.Render(pos)
			}
		}
		return left
	}

	for {
		line := render(true)
		if lipgloss.Width(line) <= w {
			return padRight(line, w)
		}
		// drop position by trying without it
		line = render(false)
		if lipgloss.Width(line) <= w {
			return padRight(line, w)
		}
		// drop segments by priority
		dropped := false
		for _, d := range dropOrder {
			idx := indexOf(segs, d)
			if idx >= 0 && len(segs) > 1 {
				segs = append(segs[:idx], segs[idx+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			if len(segs) > 1 {
				segs = segs[:len(segs)-1]
				continue
			}
			// last resort: single segment still too wide, truncate at word boundary
			return padRight(truncWord(render(false), w), w)
		}
	}
}

func indexOf(ss []string, s string) int {
	for i, v := range ss {
		if v == s {
			return i
		}
	}
	return -1
}

func (m Model) renderFooterKeys(s string) string {
	// simple key action formatting: "key action  key action"
	parts := strings.Fields(s)
	var out []string
	for i := 0; i < len(parts); {
		// pair key + action when possible
		if i+1 < len(parts) {
			out = append(out, m.theme.FooterKey.Render(parts[i])+" "+m.theme.FooterDim.Render(parts[i+1]))
			i += 2
		} else {
			out = append(out, m.theme.FooterDim.Render(parts[i]))
			i++
		}
	}
	return strings.Join(out, m.theme.FooterDim.Render("  "))
}

func (m Model) positionText() string {
	ts := m.tabs[m.active]
	total := countSelectable(ts.rows)
	if total == 0 {
		return "0/0"
	}
	pos := 0
	for i := 0; i <= ts.cursor && i < len(ts.rows); i++ {
		if ts.rows[i].kind == rowItem {
			pos++
		}
	}
	if pos == 0 {
		pos = 1
	}
	return fmt.Sprintf("%d/%d", pos, total)
}

func countSelectable(rows []row) int {
	n := 0
	for _, r := range rows {
		if r.kind == rowItem {
			n++
		}
	}
	return n
}

func (m Model) renderBodyLayout(w, h int) string {
	switch {
	case w >= 120:
		listW := w * 60 / 100
		detailW := w - listW
		list := m.renderListPanel(listW, h, true)
		detail := m.renderDetailsPanel(detailW, h, false)
		return joinHorizontal(list, detail)
	case w >= 80:
		detailH := 4 // 2 lines content + borders
		if detailH > h/3 {
			detailH = h / 3
		}
		listH := h - detailH
		if listH < 3 {
			listH = h
			detailH = 0
		}
		list := m.renderListPanel(w, listH, true)
		if detailH <= 0 {
			return list
		}
		detail := m.renderDetailStrip(w, detailH)
		return list + "\n" + detail
	default:
		return m.renderListPanel(w, h, true)
	}
}

func (m Model) renderListPanel(w, h int, focused bool) string {
	title := fmt.Sprintf("%s · %d", m.active.String(), m.tabs[m.active].count)
	innerW := w - 4 // borders + padding
	if innerW < 10 {
		innerW = 10
	}
	innerH := h - 2
	if innerH < 1 {
		innerH = 1
	}

	content := m.renderListContent(innerW, innerH)
	return m.renderPanel(title, content, w, h, focused)
}

func (m Model) renderPanel(title, content string, w, h int, focused bool) string {
	borderStyle := m.theme.Border
	titleStyle := m.theme.PanelTitleDim
	if focused {
		borderStyle = m.theme.BorderFocus
		titleStyle = m.theme.PanelTitle
	}
	innerW := w - 2
	if innerW < 1 {
		innerW = 1
	}
	// top border with title
	titleText := " " + sanitizeLine(title) + " "
	topFill := innerW - lipgloss.Width(titleText)
	if topFill < 0 {
		titleText = truncWord(titleText, innerW)
		topFill = innerW - lipgloss.Width(titleText)
	}
	if topFill < 0 {
		topFill = 0
	}
	top := borderStyle.Render("╭") + titleStyle.Render(titleText) + borderStyle.Render(strings.Repeat("─", max(0, topFill))+"╮")
	bottom := borderStyle.Render("╰" + strings.Repeat("─", innerW) + "╯")

	lines := strings.Split(content, "\n")
	innerH := h - 2
	for len(lines) < innerH {
		lines = append(lines, strings.Repeat(" ", innerW))
	}
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	var b strings.Builder
	b.WriteString(top)
	for _, line := range lines {
		b.WriteString("\n")
		b.WriteString(borderStyle.Render("│"))
		b.WriteString(padRight(truncateDisplay(line, innerW), innerW))
		b.WriteString(borderStyle.Render("│"))
	}
	b.WriteString("\n")
	b.WriteString(bottom)
	return b.String()
}

func (m Model) renderListContent(innerW, innerH int) string {
	ts := m.tabs[m.active]
	if !ts.loaded {
		return m.centerBlock(innerW, innerH, []string{m.theme.Dim.Render("Loading…")})
	}
	if len(ts.rows) == 0 || countSelectable(ts.rows) == 0 {
		return m.renderEmptyState(innerW, innerH)
	}

	comfortable := m.isComfortable(innerW, innerH)
	rowH := 1
	if comfortable {
		rowH = 2
	}
	// reserve 1 column for scrollbar
	textW := innerW - 1
	if textW < 10 {
		textW = innerW
	}

	visibleRows := max(1, innerH/rowH)
	// adjust offset to keep cursor visible
	ts = ensureCursorVisible(ts, visibleRows)
	m.tabs[m.active] = ts // note: value receiver; used for rendering only

	var lines []string
	end := ts.offset + visibleRows
	if end > len(ts.rows) {
		end = len(ts.rows)
	}
	for i := ts.offset; i < end; i++ {
		r := ts.rows[i]
		if r.kind == rowHeader {
			lines = append(lines, m.renderSectionHeader(r.header, textW))
			continue
		}
		selected := i == ts.cursor
		if comfortable {
			lines = append(lines, m.renderItemComfortable(r.item, selected, textW)...)
		} else {
			lines = append(lines, m.renderItemCompact(r.item, selected, textW))
		}
	}
	// add scrollbar
	lines = m.addScrollbar(lines, ts.offset, visibleRows, len(ts.rows), innerH, innerW)
	return strings.Join(lines, "\n")
}

func ensureCursorVisible(ts tabState, visibleRows int) tabState {
	if visibleRows < 1 {
		visibleRows = 1
	}
	// cursor index is in rows; visibleRows counts rows (headers+items) roughly
	if ts.cursor < ts.offset {
		ts.offset = ts.cursor
	}
	if ts.cursor >= ts.offset+visibleRows {
		ts.offset = ts.cursor - visibleRows + 1
	}
	if ts.offset < 0 {
		ts.offset = 0
	}
	return ts
}

func (m Model) isComfortable(_ int, innerH int) bool {
	switch strings.ToLower(strings.TrimSpace(m.opts.Density)) {
	case "compact":
		return false
	case "comfortable":
		return true
	default:
		return innerH >= 24
	}
}

func (m Model) renderEmptyState(w, h int) string {
	msg, hint := emptyMessage(m.active)
	return m.centerBlock(w, h, []string{m.theme.Normal.Render(msg), m.theme.Dim.Render(hint)})
}

func (m Model) centerBlock(w, h int, lines []string) string {
	if h < len(lines) {
		h = len(lines)
	}
	topPad := (h - len(lines)) / 2
	out := make([]string, 0, h)
	for i := 0; i < topPad; i++ {
		out = append(out, strings.Repeat(" ", w))
	}
	for _, line := range lines {
		pad := (w - lipgloss.Width(line)) / 2
		if pad < 0 {
			pad = 0
		}
		out = append(out, truncateDisplay(strings.Repeat(" ", pad)+line, w))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return strings.Join(out, "\n")
}

func emptyMessage(tab Tab) (string, string) {
	switch tab {
	case TabInbox:
		return "Inbox zero. Nothing needs you.", "New notifications will show up here."
	case TabReviews:
		return "No review requests.", "PRs waiting on your review appear here."
	case TabPRs:
		return "No pull requests.", "Your open PRs will appear here."
	case TabIssues:
		return "No issues.", "Issues you authored/are assigned to appear here."
	case TabDiscussions:
		return "No discussions.", "Your discussions will appear here."
	case TabHistory:
		return "No history yet.", "Done items will appear here."
	default:
		return "Nothing here.", ""
	}
}

func (m Model) renderSectionHeader(title string, w int) string {
	t := "── " + sanitizeLine(title) + " "
	fill := w - lipgloss.Width(t)
	if fill < 0 {
		t = truncateDisplay(t, w)
		fill = w - lipgloss.Width(t)
	}
	return m.theme.Dim.Render(t + strings.Repeat("─", max(0, fill)))
}

func (m Model) renderItemComfortable(it model.Item, selected bool, w int) []string {
	glyph := m.icons.GlyphItem(it)
	title := sanitizeLine(it.Title)
	age := relativeAge(m.now(), it.UpdatedAt)
	newBadge := ""
	if t, ok := m.newBadges[it.Key]; ok && m.now().Sub(t) <= 8*time.Second {
		newBadge = " NEW"
	}
	// line 1: glyph + title + age
	left1 := glyph + " " + title + newBadge
	right1 := age
	gap := w - lipgloss.Width(left1) - lipgloss.Width(right1)
	if gap < 1 {
		// truncate title
		titleW := w - lipgloss.Width(glyph+"  "+newBadge) - lipgloss.Width(right1) - 1
		if titleW < 5 {
			titleW = 5
		}
		left1 = glyph + " " + truncPad(title, titleW) + newBadge
		gap = w - lipgloss.Width(left1) - lipgloss.Width(right1)
		if gap < 1 {
			gap = 1
		}
	}
	line1 := left1 + strings.Repeat(" ", gap) + right1

	// line 2: dim meta
	meta := []string{}
	repo := sanitizeLine(it.Repo)
	if repo != "" {
		ref := repo
		if it.Number > 0 {
			ref = fmt.Sprintf("%s#%d", repo, it.Number)
		}
		meta = append(meta, ref)
	}
	if it.State != "" {
		meta = append(meta, "["+sanitizeLine(it.State)+"]")
	}
	if it.Reason != "" {
		meta = append(meta, sanitizeLine(strings.ReplaceAll(it.Reason, "_", " ")))
	}
	if it.Actor != "" {
		meta = append(meta, "@"+sanitizeLine(it.Actor))
	}
	// CI/review placeholders (store data only; fields may not exist yet)
	_ = it
	line2 := "  " + strings.Join(meta, " · ")
	line1 = truncateDisplay(line1, w)
	line2 = truncateDisplay(line2, w)
	line1 = padRight(line1, w)
	line2 = padRight(line2, w)

	if selected {
		bar := "▌"
		if m.theme.NoColor {
			bar = ">"
		}
		return []string{
			m.renderSelectedLine(bar, line1, w),
			m.renderSelectedLine(" ", line2, w),
		}
	}
	// colorize line1 parts? keep simple but include state/reason coloring in line2 by rebuilding
	line2 = m.colorizeMetaLine(it, w)
	line1 = m.theme.Normal.Render(truncateDisplay(padRight(stripANSI(line1), w), w))
	if !m.theme.NoColor {
		line1 = m.colorizeTitleLine(it, glyph, title, age, newBadge, w)
	}
	return []string{line1, line2}
}

func (m Model) colorizeTitleLine(_ model.Item, glyph, title, age, newBadge string, w int) string {
	left := glyph + " " + sanitizeLine(title)
	if newBadge != "" {
		left += m.theme.Accent.Render(newBadge)
	}
	right := m.theme.Dim.Render(age)
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		titleW := w - lipgloss.Width(glyph+"  "+newBadge) - lipgloss.Width(age) - 1
		if titleW < 5 {
			titleW = 5
		}
		left = glyph + " " + truncPad(sanitizeLine(title), titleW)
		if newBadge != "" {
			left += m.theme.Accent.Render(newBadge)
		}
		gap = w - lipgloss.Width(left) - lipgloss.Width(right)
		if gap < 1 {
			gap = 1
		}
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) colorizeMetaLine(it model.Item, w int) string {
	repo := sanitizeLine(it.Repo)
	var ref string
	if it.Number > 0 && repo != "" {
		parts := strings.SplitN(repo, "/", 2)
		if len(parts) == 2 {
			ref = m.theme.Dim.Render(parts[0]+"/") + m.theme.Normal.Render(parts[1]) + m.theme.Dim.Render(fmt.Sprintf("#%d", it.Number))
		} else {
			ref = m.theme.Normal.Render(repo) + m.theme.Dim.Render(fmt.Sprintf("#%d", it.Number))
		}
	} else {
		ref = m.theme.Dim.Render(repo)
	}
	segs := []string{"  " + ref}
	if it.State != "" {
		segs = append(segs, m.theme.StateStyle(it.State).Render("["+sanitizeLine(it.State)+"]"))
	}
	if it.Reason != "" {
		rs := m.theme.ReasonStyle(it.Reason)
		segs = append(segs, rs.Render(sanitizeLine(strings.ReplaceAll(it.Reason, "_", " "))))
	}
	if it.Actor != "" {
		segs = append(segs, m.theme.Dim.Render("@"+sanitizeLine(it.Actor)))
	}
	line := strings.Join(segs, m.theme.Dim.Render(" · "))
	return padRight(truncateDisplay(line, w), w)
}

func (m Model) renderSelectedLine(prefix, line string, w int) string {
	// line is already padded to w
	innerW := w - lipgloss.Width(prefix)
	if innerW < 0 {
		innerW = 0
	}
	content := truncateDisplay(line, innerW)
	content = padRight(content, innerW)
	if m.theme.Selection == "bar" || m.theme.NoColor {
		return m.theme.SelectedBar.Render(prefix) + m.theme.Selected.Render(content)
	}
	// reverse/bg: render whole row with selection style
	return m.theme.Selected.Render(truncateDisplay(prefix+content, w))
}

func (m Model) renderItemCompact(it model.Item, selected bool, w int) string {
	glyph := m.icons.GlyphItem(it)
	title := sanitizeLine(it.Title)
	repo := sanitizeLine(it.Repo)
	reason := sanitizeLine(strings.ReplaceAll(it.Reason, "_", " "))
	state := sanitizeLine(it.State)
	age := relativeAge(m.now(), it.UpdatedAt)

	// priority drop order on narrow widths: actor, reason, repo, state, age? Keep documented.
	parts := []string{}
	parts = append(parts, glyph)
	if state != "" {
		parts = append(parts, fmt.Sprintf("%-6s", truncPad(state, 6)))
	}
	if w >= 90 && reason != "" {
		parts = append(parts, fmt.Sprintf("%-12s", truncPad(reason, 12)))
	}
	if w >= 70 && repo != "" {
		parts = append(parts, truncPad(repo, 20))
	}
	prefix := strings.Join(parts, " ") + " "
	ageStr := " " + age
	titleW := w - lipgloss.Width(prefix) - lipgloss.Width(ageStr)
	if titleW < 5 {
		titleW = 5
	}
	line := prefix + truncPad(title, titleW) + ageStr
	line = truncateDisplay(padRight(line, w), w)

	if selected {
		bar := "▌"
		if m.theme.NoColor {
			bar = ">"
		}
		if m.theme.Selection == "bar" || m.theme.NoColor {
			return m.theme.SelectedBar.Render(bar) + m.theme.Selected.Render(padRight(truncateDisplay(stripANSI(line), w-lipgloss.Width(bar)), w-lipgloss.Width(bar)))
		}
		return m.theme.Selected.Render(line)
	}
	if m.theme.NoColor {
		return line
	}
	// apply state color for state token
	return m.colorizeCompactLine(it, glyph, title, repo, reason, state, age, w)
}

func (m Model) colorizeCompactLine(it model.Item, glyph, title, repo, reason, state, age string, w int) string {
	ageStr := " " + age
	var prefix string
	prefix = glyph + " "
	if state != "" {
		prefix += m.theme.StateStyle(it.State).Render(fmt.Sprintf("%-6s", truncPad(sanitizeLine(state), 6))) + " "
	}
	if w >= 90 && reason != "" {
		prefix += m.theme.ReasonStyle(it.Reason).Render(fmt.Sprintf("%-12s", truncPad(sanitizeLine(reason), 12))) + " "
	}
	if w >= 70 && repo != "" {
		prefix += m.theme.Dim.Render(truncPad(sanitizeLine(repo), 20)) + " "
	}
	titleW := w - lipgloss.Width(prefix) - lipgloss.Width(ageStr)
	if titleW < 5 {
		titleW = 5
	}
	line := prefix + m.theme.Normal.Render(truncPad(sanitizeLine(title), titleW)) + m.theme.Dim.Render(ageStr)
	return padRight(truncateDisplay(line, w), w)
}

func (m Model) renderDetailsPanel(w, h int, focused bool) string {
	title := "Details"
	innerW := w - 4
	if innerW < 10 {
		innerW = 10
	}
	innerH := h - 2
	if innerH < 1 {
		innerH = 1
	}
	item, ok := m.selectedItem()
	if !ok {
		return m.renderPanel(title, m.centerBlock(innerW, innerH, []string{m.theme.Dim.Render("No selection")}), w, h, focused)
	}
	lines := m.detailLines(item, innerW)
	return m.renderPanel(title, strings.Join(fitLines(lines, innerW, innerH), "\n"), w, h, focused)
}

func (m Model) renderDetailStrip(w, h int) string {
	innerW := w - 4
	innerH := h - 2
	if innerW < 10 || innerH < 1 {
		return ""
	}
	item, ok := m.selectedItem()
	title := "Details"
	if !ok {
		return m.renderPanel(title, strings.Repeat(" ", innerW), w, h, false)
	}
	lines := m.detailLines(item, innerW)
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return m.renderPanel(title, strings.Join(fitLines(lines, innerW, innerH), "\n"), w, h, false)
}

func (m Model) selectedItem() (model.Item, bool) {
	ts := m.tabs[m.active]
	if ts.cursor < 0 || ts.cursor >= len(ts.rows) {
		return model.Item{}, false
	}
	r := ts.rows[ts.cursor]
	if r.kind != rowItem {
		return model.Item{}, false
	}
	return r.item, true
}

func (m Model) detailLines(it model.Item, w int) []string {
	var lines []string
	add := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		value = sanitizeLine(value)
		full := label + ": " + value
		if lipgloss.Width(full) > w {
			// keep label, wrap/trunc value at word boundary
			avail := w - lipgloss.Width(label+": ")
			if avail < 4 {
				lines = append(lines, m.theme.Dim.Render(truncWord(full, w)))
				return
			}
			value = truncWord(value, avail)
		}
		lines = append(lines, m.theme.Dim.Render(label+": ")+m.theme.Normal.Render(value))
	}
	// Full wrapped title
	title := sanitizeLine(it.Title)
	cont := m.icons.WrapMark()
	for _, l := range wrapText(title, w, cont) {
		lines = append(lines, m.theme.Normal.Render(l))
	}
	if it.Repo != "" {
		ref := sanitizeLine(it.Repo)
		if it.Number > 0 {
			ref = fmt.Sprintf("%s#%d", ref, it.Number)
		}
		add("Repo", ref)
	}
	if it.State != "" {
		state := sanitizeLine(it.State)
		plain := "State: " + state
		if lipgloss.Width(plain) > w {
			state = truncWord(state, w-lipgloss.Width("State: "))
		}
		lines = append(lines, m.theme.Dim.Render("State: ")+m.theme.StateStyle(it.State).Render(state))
	}
	if it.Reason != "" {
		add("Reason", strings.ReplaceAll(it.Reason, "_", " "))
	}
	if it.Actor != "" {
		add("Actor", "@"+it.Actor)
	}
	// CI/review/comment count fields not in model yet; omit (no empty labels)
	if !it.UpdatedAt.IsZero() {
		rel := relativeAge(m.now(), it.UpdatedAt)
		abs := it.UpdatedAt.Local().Format("2006-01-02 15:04")
		add("Updated", rel+" ("+abs+")")
	}
	if it.WebURL != "" {
		lines = append(lines, m.theme.Dim.Render("URL:"))
		for _, l := range wrapText(sanitizeLine(it.WebURL), w, cont) {
			lines = append(lines, m.theme.Dim.Render(l))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, m.theme.Dim.Render("No details"))
	}
	return lines
}

func wrapText(s string, w int, cont string) []string {
	if w <= 1 {
		return []string{sanitizeLine(s)}
	}
	s = sanitizeLine(s)
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	for _, word := range words {
		if lipgloss.Width(word) > w {
			// Flush current line, then hard-break the long token.
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			lines = append(lines, hardBreakToken(word, w, cont)...)
			continue
		}
		if cur == "" {
			cur = word
			continue
		}
		if lipgloss.Width(cur+" "+word) <= w {
			cur += " " + word
		} else {
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// hardBreakToken breaks a single token longer than w. Continuation lines are
// prefixed with cont (a continuation glyph from internal/icons) so the break is visible.
func hardBreakToken(token string, w int, cont string) []string {
	if w <= 1 {
		return []string{token}
	}
	var out []string
	rest := token
	first := true
	for rest != "" {
		prefix := ""
		limit := w
		if !first {
			prefix = cont
			limit = w - lipgloss.Width(prefix)
			if limit < 1 {
				limit = 1
			}
		}
		var b strings.Builder
		cur := 0
		cut := 0
		for i, r := range rest {
			rw := lipgloss.Width(string(r))
			if cur+rw > limit {
				cut = i
				break
			}
			b.WriteRune(r)
			cur += rw
			cut = i + len(string(r))
		}
		if cut <= 0 {
			// should not happen, but avoid infinite loop
			out = append(out, prefix+rest)
			break
		}
		out = append(out, prefix+b.String())
		rest = rest[cut:]
		first = false
		if rest == "" {
			break
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func fitLines(lines []string, w, h int) []string {
	out := make([]string, 0, h)
	for _, l := range lines {
		out = append(out, padRight(truncateDisplay(l, w), w))
		if len(out) >= h {
			break
		}
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return out
}

func (m Model) addScrollbar(lines []string, offset, visible, total, innerH, innerW int) []string {
	// normalize lines to innerH
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	// pad content to innerW-1 then add scrollbar char
	barW := 1
	contentW := innerW - barW
	if contentW < 1 {
		contentW = innerW
		barW = 0
	}
	out := make([]string, 0, innerH)
	for i := 0; i < innerH; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		line = padRight(truncateDisplay(line, contentW), contentW)
		if barW == 0 {
			out = append(out, line)
			continue
		}
		out = append(out, line+m.scrollChar(i, innerH, offset, visible, total))
	}
	return out
}

func (m Model) scrollChar(row, height, offset, visible, total int) string {
	if total <= visible || height <= 0 {
		return m.theme.Dim.Render(" ")
	}
	thumbH := max(1, height*visible/total)
	thumbStart := (height - thumbH) * offset / max(1, total-visible)
	if row >= thumbStart && row < thumbStart+thumbH {
		return m.theme.Accent.Render("┃")
	}
	return m.theme.Dim.Render("│")
}

func buildRows(tab Tab, items []model.Item, now time.Time) []row {
	if len(items) == 0 {
		return nil
	}
	groups := groupItems(tab, items, now)
	var out []row
	for _, g := range groups {
		out = append(out, row{kind: rowHeader, header: g.name})
		for _, it := range g.items {
			out = append(out, row{kind: rowItem, item: it})
		}
	}
	return out
}

type group struct {
	name  string
	items []model.Item
}

func groupItems(tab Tab, items []model.Item, now time.Time) []group {
	switch tab {
	case TabInbox:
		return groupInbox(items, now)
	case TabPRs:
		return groupPRs(items)
	case TabIssues, TabDiscussions:
		return groupByState(items)
	case TabHistory:
		return groupHistory(items, now)
	default:
		return []group{{name: "Items", items: items}}
	}
}

func groupInbox(items []model.Item, now time.Time) []group {
	buckets := map[string][]model.Item{"Today": {}, "Yesterday": {}, "This week": {}, "Older": {}}
	order := []string{"Today", "Yesterday", "This week", "Older"}
	for _, it := range items {
		buckets[inboxBucket(now, it.UpdatedAt)] = append(buckets[inboxBucket(now, it.UpdatedAt)], it)
	}
	var out []group
	for _, name := range order {
		if len(buckets[name]) > 0 {
			out = append(out, group{name: name, items: buckets[name]})
		}
	}
	return out
}

func inboxBucket(now, t time.Time) string {
	if t.IsZero() {
		return "Older"
	}
	ny, nm, nd := now.Date()
	ty, tm, td := t.Date()
	if ny == ty && nm == tm && nd == td {
		return "Today"
	}
	y := now.AddDate(0, 0, -1)
	yy, ym, yd := y.Date()
	if ty == yy && tm == ym && td == yd {
		return "Yesterday"
	}
	if now.Sub(t) < 7*24*time.Hour {
		return "This week"
	}
	return "Older"
}

func groupPRs(items []model.Item) []group {
	buckets := map[string][]model.Item{"Needs attention": {}, "Open": {}, "Draft": {}, "Recently merged or closed": {}}
	order := []string{"Needs attention", "Open", "Draft", "Recently merged or closed"}
	for _, it := range items {
		name := prBucket(it)
		buckets[name] = append(buckets[name], it)
	}
	var out []group
	for _, name := range order {
		if len(buckets[name]) > 0 {
			out = append(out, group{name: name, items: buckets[name]})
		}
	}
	return out
}

func prBucket(it model.Item) string {
	state := strings.ToLower(it.State)
	if it.Attention || state == "changes_requested" || it.Reason == "review_requested" {
		return "Needs attention"
	}
	switch state {
	case "merged", "closed":
		return "Recently merged or closed"
	case "draft":
		return "Draft"
	default:
		return "Open"
	}
}

func groupByState(items []model.Item) []group {
	open, closed := []model.Item{}, []model.Item{}
	for _, it := range items {
		switch strings.ToLower(it.State) {
		case "closed", "merged", "answered":
			closed = append(closed, it)
		default:
			open = append(open, it)
		}
	}
	var out []group
	if len(open) > 0 {
		out = append(out, group{name: "Open", items: open})
	}
	if len(closed) > 0 {
		out = append(out, group{name: "Closed", items: closed})
	}
	return out
}

func groupHistory(items []model.Item, _ time.Time) []group {
	byDay := map[string][]model.Item{}
	var days []string
	for _, it := range items {
		day := "Unknown day"
		if !it.UpdatedAt.IsZero() {
			day = it.UpdatedAt.Local().Format("2006-01-02")
		}
		if _, ok := byDay[day]; !ok {
			days = append(days, day)
		}
		byDay[day] = append(byDay[day], it)
	}
	sort.Slice(days, func(i, j int) bool { return days[i] > days[j] })
	var out []group
	for _, d := range days {
		out = append(out, group{name: d, items: byDay[d]})
	}
	return out
}

func joinHorizontal(left, right string) string {
	ll := strings.Split(left, "\n")
	rl := strings.Split(right, "\n")
	n := max(len(ll), len(rl))
	wl := 0
	for _, l := range ll {
		if lipgloss.Width(l) > wl {
			wl = lipgloss.Width(l)
		}
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		l := ""
		r := ""
		if i < len(ll) {
			l = ll[i]
		}
		if i < len(rl) {
			r = rl[i]
		}
		out = append(out, padRight(l, wl)+r)
	}
	return strings.Join(out, "\n")
}

func fitHeight(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", max(0, w)))
	}
	for i, l := range lines {
		lines[i] = truncateDisplay(padRight(l, w), w)
	}
	return strings.Join(lines, "\n")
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
	if w <= 1 {
		return "…"
	}
	var b strings.Builder
	cur := 0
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

// truncWord truncates at a word boundary when possible (no mid-word cuts).
// Used for header/footer/title text where cutting words is not acceptable.
func truncWord(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	if w <= 1 {
		return "…"
	}
	// Try to cut at last space that fits.
	target := w - 1 // leave room for ellipsis
	best := ""
	cur := 0
	var b strings.Builder
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if cur+rw > target {
			break
		}
		b.WriteRune(r)
		cur += rw
		if r == ' ' {
			best = strings.TrimRight(b.String(), " ")
		}
	}
	if best != "" {
		return best + "…"
	}
	// No space found; hard cut only as absolute fallback.
	return b.String() + "…"
}

func truncPad(s string, w int) string {
	s = truncateDisplay(s, w)
	return padRight(s, w)
}

func stripANSI(s string) string {
	// Minimal: our no-color path should not produce ANSI. Keep as fallback.
	// But avoid importing ansi package; this is only used in no-color fallback.
	out := make([]rune, 0, len(s))
	inEsc := false
	for _, r := range s {
		if r == 0x1b {
			inEsc = true
			continue
		}
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

func (m Model) overlayToast(screen string, w, h int) string {
	msg := sanitizeLine(m.toast)
	boxW := lipgloss.Width(msg) + 4
	if boxW > w-4 {
		boxW = w - 4
	}
	if boxW < 10 {
		boxW = 10
	}
	inner := boxW - 2
	title := " notice "
	top := "╭" + title + strings.Repeat("─", max(0, inner-lipgloss.Width(title))) + "╮"
	bot := "╰" + strings.Repeat("─", inner) + "╯"
	mid := "│" + padRight(truncateDisplay(" "+msg, inner), inner) + "│"
	box := []string{m.theme.BorderFocus.Render(top), m.theme.BorderFocus.Render(mid), m.theme.BorderFocus.Render(bot)}
	lines := strings.Split(screen, "\n")
	start := h - len(box) - 1
	if start < 0 {
		start = 0
	}
	for i, bl := range box {
		row := start + i
		if row < 0 || row >= len(lines) {
			continue
		}
		line := lines[row]
		x := w - lipgloss.Width(bl) - 1
		if x < 0 {
			x = 0
		}
		// overlay by replacing right side
		prefix := truncateDisplay(padRight(line, x), x)
		lines[row] = prefix + bl
	}
	return strings.Join(lines, "\n")
}
