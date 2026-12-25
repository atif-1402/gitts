package tui

import (
	"context"
	"fmt"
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
	Store       Store
	IconStyle   icons.Style
	Now         func() time.Time
	Start       time.Time
	Timing      bool
	TimingOut   io.Writer
	NoColor     bool
	Login       string
	DaemonAlive bool
	// InitialWidth/Height are used for deterministic tests (skip WindowSizeMsg).
	InitialWidth  int
	InitialHeight int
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
	opts     Options
	store    Store
	icons    icons.Style
	theme    Theme
	keys     KeyMap
	help     help.Model
	showHelp bool
	ready    bool
	width    int
	height   int
	active   Tab
	tabs     [tabCount]tabState
	status   string
	lastSync time.Time
	synced   bool
	quitting bool
	err      error

	// timing
	start      time.Time
	firstPaint time.Duration
	painted    bool
}

type tabState struct {
	items  []model.Item
	count  int
	cursor int
	offset int
	loaded bool
}

// New creates a TUI model. It does not touch the store; loading happens in Init.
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
	if opts.NoColor {
		h.Styles = help.Styles{}
	}
	m := Model{
		opts:   opts,
		store:  opts.Store,
		icons:  style,
		theme:  NewTheme(opts.NoColor),
		keys:   km,
		help:   h,
		width:  opts.InitialWidth,
		height: opts.InitialHeight,
		start:  opts.Start,
		status: "loading...",
	}
	if m.width > 0 && m.height > 0 {
		m.ready = true
		m.help.SetWidth(m.width)
	}
	return m
}

// Init loads the active tab from the store.
func (m Model) Init() tea.Cmd {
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
			f := filterForTab(i)
			n, err := st.Count(context.Background(), f)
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
			if !m.tabs[i].loaded { // don't overwrite loaded tab's actual count
				m.tabs[i].count = msg.counts[i]
			}
		}
		return m, nil
	case tickMsg:
		// used later for toasts/countdown; keep deterministic
		return m, nil
	}
	return m, nil
}

func (m Model) handleItemsLoaded(msg itemsLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		m.status = "error: " + sanitizeLine(msg.err.Error())
		return m, nil
	}
	items := msg.items
	ts := m.tabs[msg.tab]
	ts.items = items
	ts.loaded = true
	ts.count = len(items)
	if ts.cursor >= len(items) && len(items) > 0 {
		ts.cursor = len(items) - 1
	}
	if len(items) == 0 {
		ts.cursor = 0
		ts.offset = 0
	}
	m.tabs[msg.tab] = ts
	m.synced = true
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
		m.setCursor(0)
		return m, nil
	case key.Matches(msg, m.keys.Bottom):
		ts := m.tabs[m.active]
		if len(ts.items) > 0 {
			m.setCursor(len(ts.items) - 1)
		}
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

func (m *Model) pageSize() int {
	h := m.height - 4 // top bar + tabs + status/help
	if h < 1 {
		h = 1
	}
	return h
}

func (m *Model) moveCursor(delta int) {
	ts := m.tabs[m.active]
	if len(ts.items) == 0 {
		return
	}
	n := ts.cursor + delta
	if n < 0 {
		n = 0
	}
	if n >= len(ts.items) {
		n = len(ts.items) - 1
	}
	ts.cursor = n
	m.tabs[m.active] = ts
	m.ensureVisible()
}

func (m *Model) setCursor(n int) {
	ts := m.tabs[m.active]
	if len(ts.items) == 0 {
		ts.cursor = 0
		m.tabs[m.active] = ts
		return
	}
	if n < 0 {
		n = 0
	}
	if n >= len(ts.items) {
		n = len(ts.items) - 1
	}
	ts.cursor = n
	m.tabs[m.active] = ts
	m.ensureVisible()
}

func (m *Model) ensureVisible() {
	ts := m.tabs[m.active]
	h := m.pageSize()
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
	m.tabs[m.active] = ts
}

// FirstPaint reports the time from start to the first frame containing store data.
// It is zero if not yet painted.
func (m Model) FirstPaint() time.Duration { return m.firstPaint }

func sanitizeLine(s string) string { return sanitize.Line(s) }

// View renders the TUI.
func (m Model) View() tea.View {
	v := tea.NewView(m.viewContent())
	v.AltScreen = true
	return v
}

func (m Model) viewContent() string {
	if m.quitting {
		return ""
	}
	w := m.width
	h := m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	m.help.SetWidth(w)

	top := m.renderTopBar(w)
	tabs := m.renderTabs(w)
	bodyH := h - 3 // top + tabs + bottom
	if bodyH < 1 {
		bodyH = 1
	}
	body := m.renderBody(w, bodyH)
	bottom := m.renderBottomBar(w)

	return strings.Join([]string{top, tabs, body, bottom}, "\n")
}

func (m Model) renderTopBar(w int) string {
	left := "gitts"
	if m.opts.Login != "" {
		left += " · @" + sanitizeLine(m.opts.Login)
	}
	right := m.statusRight()
	gap := w - lipglossWidth(left) - lipglossWidth(right)
	if gap < 1 {
		gap = 1
	}
	line := left + strings.Repeat(" ", gap) + right
	return m.theme.TopBar.Width(w).MaxWidth(w).Render(truncateDisplay(line, w))
}

func (m Model) statusRight() string {
	if m.err != nil {
		return "error"
	}
	if !m.synced {
		return "loading..."
	}
	ago := m.now().Sub(m.lastSync)
	if ago < 0 {
		ago = 0
	}
	s := fmt.Sprintf("synced %ds ago", int(ago.Seconds()))
	if !m.opts.DaemonAlive {
		s += " · daemon not running"
	} else {
		s += " · daemon running"
	}
	return s
}
