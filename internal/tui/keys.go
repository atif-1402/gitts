package tui

import "charm.land/bubbles/v2/key"

// KeyMap defines key bindings for the TUI.
type KeyMap struct {
	Up          key.Binding
	Down        key.Binding
	Top         key.Binding
	Bottom      key.Binding
	HalfUp      key.Binding
	HalfDown    key.Binding
	Open        key.Binding
	OpenNoMark  key.Binding
	MarkRead    key.Binding
	MarkDone    key.Binding
	MarkAllDone key.Binding
	MarkAllRead key.Binding
	Unsubscribe key.Binding
	Snooze      key.Binding
	Select      key.Binding
	SelectAll   key.Binding
	CopyURL     key.Binding
	Filter      key.Binding
	Refresh     key.Binding
	Preview     key.Binding
	Help        key.Binding
	Quit        key.Binding
	TabNext     key.Binding
	TabPrev     key.Binding
	Tab1        key.Binding
	Tab2        key.Binding
	Tab3        key.Binding
	Tab4        key.Binding
	Tab5        key.Binding
	Tab6        key.Binding
	Escape      key.Binding
}

// DefaultKeyMap returns the default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:          key.NewBinding(key.WithKeys("k", "up"), key.WithHelp("k/↑", "up")),
		Down:        key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/↓", "down")),
		Top:         key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "top")),
		Bottom:      key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "bottom")),
		HalfUp:      key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u", "half page up")),
		HalfDown:    key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "half page down")),
		Open:        key.NewBinding(key.WithKeys("enter", "o"), key.WithHelp("enter/o", "open")),
		OpenNoMark:  key.NewBinding(key.WithKeys("O"), key.WithHelp("O", "open (no mark read)")),
		MarkRead:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "mark read")),
		MarkDone:    key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "mark done")),
		MarkAllDone: key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "mark all done")),
		MarkAllRead: key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "mark all read")),
		Unsubscribe: key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "unsubscribe")),
		Snooze:      key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "snooze")),
		Select:      key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "select")),
		SelectAll:   key.NewBinding(key.WithKeys("v"), key.WithHelp("v", "select all visible")),
		CopyURL:     key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "copy URL")),
		Filter:      key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
		Refresh:     key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "refresh")),
		Preview:     key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "preview")),
		Help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Quit:        key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
		TabNext:     key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next tab")),
		TabPrev:     key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "prev tab")),
		Tab1:        key.NewBinding(key.WithKeys("1"), key.WithHelp("1-6", "jump to tab")),
		Tab2:        key.NewBinding(key.WithKeys("2"), key.WithHelp("2", "tab 2")),
		Tab3:        key.NewBinding(key.WithKeys("3"), key.WithHelp("3", "tab 3")),
		Tab4:        key.NewBinding(key.WithKeys("4"), key.WithHelp("4", "tab 4")),
		Tab5:        key.NewBinding(key.WithKeys("5"), key.WithHelp("5", "tab 5")),
		Tab6:        key.NewBinding(key.WithKeys("6"), key.WithHelp("6", "tab 6")),
		Escape:      key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear/close")),
	}
}

// ShortHelp implements help.KeyMap.
func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Up, k.Down, k.Open, k.MarkDone, k.Filter, k.Help, k.Quit}
}

// FullHelp implements help.KeyMap.
func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.Top, k.Bottom, k.HalfUp, k.HalfDown},
		{k.Open, k.OpenNoMark, k.MarkRead, k.MarkDone, k.MarkAllDone, k.MarkAllRead},
		{k.Unsubscribe, k.Snooze, k.Select, k.SelectAll, k.CopyURL},
		{k.Filter, k.Refresh, k.Preview, k.TabNext, k.TabPrev},
		{k.Help, k.Escape, k.Quit},
	}
}
