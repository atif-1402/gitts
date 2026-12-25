package tui

import (
	"context"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/sanitize"
	"github.com/atif-1402/gitts/internal/store"
)

// Store is the read surface the TUI needs.
type Store interface {
	ListItems(ctx context.Context, f store.Filter) ([]model.Item, error)
	Count(ctx context.Context, f store.Filter) (int, error)
}

// Options configures the TUI.
type Options struct {
	Store          Store
	IconStyle      icons.Style
	Now            func() time.Time
	Start          time.Time
	Timing         bool
	TimingOut      io.Writer
	NoColor        bool
	Login          string
	DaemonAlive    bool
	NextPoll       time.Duration
	RateLimit      string
	ThemeName      string
	Selection      string
	Density        string
	DefaultTab     string
	ColorOverrides map[string]string
	InitialWidth   int
	InitialHeight  int
	Demo           bool
}

// Tab identifies a dashboard tab.
type Tab int

const (
	// TabInbox is the inbox tab.
	TabInbox Tab = iota
	// TabReviews is the review requests tab.
	TabReviews
	// TabPRs is the "My PRs" tab.
	TabPRs
	// TabIssues is the "My Issues" tab.
	TabIssues
	// TabDiscussions is the "My Discussions" tab.
	TabDiscussions
	// TabHistory is the done/history tab.
	TabHistory
	tabCount
)

func (t Tab) String() string {
	switch t {
	case TabInbox:
		return "Inbox"
	case TabReviews:
		return "Reviews"
	case TabPRs:
		return "My PRs"
	case TabIssues:
		return "Issues"
	case TabDiscussions:
		return "Discussions"
	case TabHistory:
		return "History"
	default:
		return "Unknown"
	}
}

type rowKind int

const (
	rowItem rowKind = iota
	rowHeader
)

type row struct {
	kind   rowKind
	header string
	item   model.Item
}

type itemsLoadedMsg struct {
	tab   Tab
	items []model.Item
	err   error
}

type countsLoadedMsg struct {
	counts [tabCount]int
}

type tickMsg time.Time

// Model is the root Bubble Tea model for the dashboard.
type Model struct {
	opts       Options
	store      Store
	icons      icons.Style
	theme      Theme
	keys       KeyMap
	help       help.Model
	showHelp   bool
	ready      bool
	width      int
	height     int
	active     Tab
	tabs       [tabCount]tabState
	status     string
	lastSync   time.Time
	synced     bool
	syncing    bool
	quitting   bool
	err        error
	toast      string
	toastUntil time.Time
	newBadges  map[string]time.Time

	start      time.Time
	firstPaint time.Duration
	painted    bool
}

type tabState struct {
	items  []model.Item
	rows   []row
	count  int
	cursor int // index in rows
	offset int
	loaded bool
}

// New creates a TUI model.
func New(opts Options) Model {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Start.IsZero() {
		opts.Start = opts.Now()
	}
	style := opts.IconStyle
	if style.Mode() == "" {
		style = icons.New(icons.ModeNerd, icons.DefaultPadding, false)
	}
	km := DefaultKeyMap()
	h := help.New()
	h.ShowAll = false
	theme := NewTheme(opts.NoColor, opts.ThemeName, opts.Selection, opts.ColorOverrides)
	if opts.NoColor {
		h.Styles = help.Styles{}
	}
	m := Model{
		opts:      opts,
		store:     opts.Store,
		icons:     style,
		theme:     theme,
		keys:      km,
		help:      h,
		width:     opts.InitialWidth,
		height:    opts.InitialHeight,
		start:     opts.Start,
		status:    "loading...",
		newBadges: map[string]time.Time{},
	}
	m.active = tabFromName(opts.DefaultTab)
	if m.width > 0 && m.height > 0 {
		m.ready = true
		m.help.SetWidth(m.width)
	}
	return m
}

func tabFromName(name string) Tab {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "reviews":
		return TabReviews
	case "prs", "my_prs", "myprs":
		return TabPRs
	case "issues":
		return TabIssues
	case "discussions":
		return TabDiscussions
	case "done", "history":
		return TabHistory
	default:
		return TabInbox
	}
}

// Init loads the active tab from the store.
func (m Model) Init() tea.Cmd {
	m.syncing = true
	return tea.Batch(m.loadTabCmd(m.active), m.loadCountsCmd())
}

func (m Model) loadTabCmd(tab Tab) tea.Cmd {
	st := m.store
	if st == nil {
		return func() tea.Msg { return itemsLoadedMsg{tab: tab, items: []model.Item{}} }
	}
	return func() tea.Msg {
		items, err := st.ListItems(context.Background(), filterForTab(tab))
		return itemsLoadedMsg{tab: tab, items: items, err: err}
	}
}

func (m Model) loadCountsCmd() tea.Cmd {
	st := m.store
	if st == nil {
		return nil
	}
	return func() tea.Msg {
		var counts [tabCount]int
		for i := Tab(0); i < tabCount; i++ {
			n, err := st.Count(context.Background(), filterForTab(i))
			if err == nil {
				counts[i] = n
			}
		}
		return countsLoadedMsg{counts: counts}
	}
}

func filterForTab(tab Tab) store.Filter {
	switch tab {
	case TabInbox:
		return store.Filter{Source: model.SourceInbox, UnreadOnly: true}
	case TabReviews:
		return store.Filter{Source: model.SourceReviewRequest}
	case TabPRs:
		return store.Filter{Source: model.SourceMyPR}
	case TabIssues:
		return store.Filter{Source: model.SourceMyIssue}
	case TabDiscussions:
		return store.Filter{Source: model.SourceMyDiscussion}
	case TabHistory:
		return store.Filter{DoneOnly: true}
	default:
		return store.Filter{}
	}
}

func (m Model) now() time.Time { return m.opts.Now() }

func sanitizeLine(s string) string { return sanitize.Line(s) }

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.help.SetWidth(msg.Width)
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case itemsLoadedMsg:
		return m.handleItemsLoaded(msg)
	case countsLoadedMsg:
		for i := range m.tabs {
			if !m.tabs[i].loaded {
				m.tabs[i].count = msg.counts[i]
			}
		}
		m = m.maybePickDefaultTab(msg.counts)
		return m, nil
	case tickMsg:
		return m, nil
	}
	return m, nil
}

func (m Model) maybePickDefaultTab(counts [tabCount]int) Model {
	// If default tab is explicitly set (non-inbox) honor it. If default is inbox
	// but inbox is empty, open first tab with attention/content.
	if strings.ToLower(strings.TrimSpace(m.opts.DefaultTab)) != "" && strings.ToLower(strings.TrimSpace(m.opts.DefaultTab)) != "inbox" {
		return m
	}
	// only auto-pick when we are still on inbox and inbox is empty
	if m.active != TabInbox {
		return m
	}
	if counts[TabInbox] > 0 {
		return m
	}
	for _, t := range []Tab{TabReviews, TabPRs, TabIssues, TabDiscussions} {
		if counts[t] > 0 {
			m.active = t
			return m
		}
	}
	return m
}

func (m Model) handleItemsLoaded(msg itemsLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		m.status = "error: " + sanitizeLine(msg.err.Error())
		m.syncing = false
		return m, nil
	}
	ts := m.tabs[msg.tab]
	ts.items = msg.items
	ts.loaded = true
	ts.count = len(msg.items)
	ts.rows = buildRows(msg.tab, msg.items, m.now())
	if ts.cursor >= len(ts.rows) {
		ts.cursor = firstSelectableRow(ts.rows)
	}
	ts.cursor = nearestSelectableRow(ts.rows, ts.cursor)
	m.tabs[msg.tab] = ts
	m.synced = true
	m.syncing = false
	m.lastSync = m.now()
	m.status = ""
	m.ready = true
	if !m.painted {
		m.painted = true
		m.firstPaint = m.now().Sub(m.start)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		m.quitting = true
		return m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		m.showHelp = !m.showHelp
		return m, nil
	case key.Matches(msg, m.keys.TabNext):
		m.active = (m.active + 1) % tabCount
		return m, m.maybeLoadActive()
	case key.Matches(msg, m.keys.TabPrev):
		m.active = (m.active + tabCount - 1) % tabCount
		return m, m.maybeLoadActive()
	case key.Matches(msg, m.keys.Tab1):
		return m.switchTab(TabInbox)
	case key.Matches(msg, m.keys.Tab2):
		return m.switchTab(TabReviews)
	case key.Matches(msg, m.keys.Tab3):
		return m.switchTab(TabPRs)
	case key.Matches(msg, m.keys.Tab4):
		return m.switchTab(TabIssues)
	case key.Matches(msg, m.keys.Tab5):
		return m.switchTab(TabDiscussions)
	case key.Matches(msg, m.keys.Tab6):
		return m.switchTab(TabHistory)
	case key.Matches(msg, m.keys.Down):
		m.moveCursor(1)
		return m, nil
	case key.Matches(msg, m.keys.Up):
		m.moveCursor(-1)
		return m, nil
	case key.Matches(msg, m.keys.Top):
		m.setCursor(firstSelectableRow(m.tabs[m.active].rows))
		return m, nil
	case key.Matches(msg, m.keys.Bottom):
		m.setCursor(lastSelectableRow(m.tabs[m.active].rows))
		return m, nil
	case key.Matches(msg, m.keys.HalfDown):
		m.moveCursor(m.pageSize() / 2)
		return m, nil
	case key.Matches(msg, m.keys.HalfUp):
		m.moveCursor(-m.pageSize() / 2)
		return m, nil
	}
	return m, nil
}

func (m Model) switchTab(tab Tab) (tea.Model, tea.Cmd) {
	m.active = tab
	return m, m.maybeLoadActive()
}

func (m Model) maybeLoadActive() tea.Cmd {
	if m.tabs[m.active].loaded {
		return nil
	}
	return m.loadTabCmd(m.active)
}

func (m *Model) pageSize() int { return m.visibleRows() }

func (m *Model) visibleRows() int {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 30
	}
	// approximate body height: header(1)+tabs(1)+footer(1) + panel borders(2)
	bodyH := h - 5
	if w >= 80 && w < 120 {
		bodyH -= 4 // detail strip
	}
	innerH := bodyH - 2
	if innerH < 1 {
		innerH = 1
	}
	rh := 1
	if m.isComfortable(w-4, innerH) {
		rh = 2
	}
	v := innerH / rh
	if v < 1 {
		v = 1
	}
	return v
}

func (m *Model) moveCursor(delta int) {
	ts := m.tabs[m.active]
	if len(ts.rows) == 0 {
		return
	}
	idx := ts.cursor
	steps := delta
	if steps < 0 {
		steps = -steps
	}
	if steps == 0 {
		steps = 1
	}
	dir := deltaSign(delta)
	moved := 0
	for i := idx + dir; i >= 0 && i < len(ts.rows); i += dir {
		if ts.rows[i].kind == rowItem {
			idx = i
			moved++
			if moved >= steps {
				break
			}
		}
	}
	ts.cursor = idx
	ts = ensureCursorVisible(ts, m.visibleRows())
	m.tabs[m.active] = ts
}

func deltaSign(n int) int {
	if n < 0 {
		return -1
	}
	if n > 0 {
		return 1
	}
	return 0
}

func (m *Model) setCursor(n int) {
	ts := m.tabs[m.active]
	ts.cursor = nearestSelectableRow(ts.rows, n)
	ts = ensureCursorVisible(ts, m.visibleRows())
	m.tabs[m.active] = ts
}

func firstSelectableRow(rows []row) int {
	for i, r := range rows {
		if r.kind == rowItem {
			return i
		}
	}
	return 0
}

func lastSelectableRow(rows []row) int {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].kind == rowItem {
			return i
		}
	}
	return 0
}

func nearestSelectableRow(rows []row, idx int) int {
	if len(rows) == 0 {
		return 0
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(rows) {
		idx = len(rows) - 1
	}
	if rows[idx].kind == rowItem {
		return idx
	}
	for d := 1; idx-d >= 0 || idx+d < len(rows); d++ {
		if idx+d < len(rows) && rows[idx+d].kind == rowItem {
			return idx + d
		}
		if idx-d >= 0 && rows[idx-d].kind == rowItem {
			return idx - d
		}
	}
	return idx
}

// FirstPaint reports the time from start to the first frame containing store data.
func (m Model) FirstPaint() time.Duration { return m.firstPaint }

// View renders the TUI.
func (m Model) View() tea.View {
	v := tea.NewView(m.viewContent())
	v.AltScreen = true
	return v
}
