package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Roles defines named color roles used by the TUI. Never use inline literals outside presets.
type Roles struct {
	Accent      string
	Dim         string
	OK          string
	Warn        string
	Bad         string
	Merged      string
	SelectionBG string
	SelectionFG string
	Border      string
	FG          string
}

func ansiRoles() Roles {
	return Roles{
		Accent: "4", Dim: "8", OK: "2", Warn: "3", Bad: "1", Merged: "5",
		SelectionBG: "4", SelectionFG: "15", Border: "8", FG: "7",
	}
}

func presetRoles(name string) (Roles, bool) {
	switch strings.ToLower(name) {
	case "ansi", "":
		return ansiRoles(), true
	case "catppuccin-mocha":
		return Roles{Accent: "#89b4fa", Dim: "#6c7086", OK: "#a6e3a1", Warn: "#f9e2af", Bad: "#f38ba8", Merged: "#cba6f7", SelectionBG: "#313244", SelectionFG: "#cdd6f4", Border: "#585b70", FG: "#cdd6f4"}, true
	case "tokyo-night":
		return Roles{Accent: "#7aa2f7", Dim: "#565f89", OK: "#9ece6a", Warn: "#e0af68", Bad: "#f7768e", Merged: "#bb9af7", SelectionBG: "#283457", SelectionFG: "#c0caf5", Border: "#3b4261", FG: "#c0caf5"}, true
	case "gruvbox-dark":
		return Roles{Accent: "#83a598", Dim: "#928374", OK: "#b8bb26", Warn: "#fabd2f", Bad: "#fb4934", Merged: "#d3869b", SelectionBG: "#3c3836", SelectionFG: "#ebdbb2", Border: "#665c54", FG: "#ebdbb2"}, true
	case "nord":
		return Roles{Accent: "#88c0d0", Dim: "#4c566a", OK: "#a3be8c", Warn: "#ebcb8b", Bad: "#bf616a", Merged: "#b48ead", SelectionBG: "#3b4252", SelectionFG: "#eceff4", Border: "#4c566a", FG: "#d8dee9"}, true
	default:
		return Roles{}, false
	}
}

func applyOverrides(r Roles, overrides map[string]string) Roles {
	if len(overrides) == 0 {
		return r
	}
	get := func(key string, dst *string) {
		if v, ok := overrides[key]; ok && strings.TrimSpace(v) != "" {
			*dst = strings.TrimSpace(v)
		}
	}
	get("accent", &r.Accent)
	get("dim", &r.Dim)
	get("ok", &r.OK)
	get("warn", &r.Warn)
	get("bad", &r.Bad)
	get("merged", &r.Merged)
	get("selection_bg", &r.SelectionBG)
	get("selection_fg", &r.SelectionFG)
	get("border", &r.Border)
	get("fg", &r.FG)
	return r
}

// Theme holds styles. Colors are role-based.
type Theme struct {
	NoColor   bool
	Roles     Roles
	Selection string // bar|reverse|bg

	TopBar        lipgloss.Style
	TopBarDim     lipgloss.Style
	TabActive     lipgloss.Style
	TabInactive   lipgloss.Style
	Border        lipgloss.Style
	BorderFocus   lipgloss.Style
	PanelTitle    lipgloss.Style
	PanelTitleDim lipgloss.Style
	Selected      lipgloss.Style
	SelectedBar   lipgloss.Style
	Normal        lipgloss.Style
	Dim           lipgloss.Style
	Accent        lipgloss.Style
	OK            lipgloss.Style
	Warn          lipgloss.Style
	Bad           lipgloss.Style
	Merged        lipgloss.Style
	FooterKey     lipgloss.Style
	FooterDim     lipgloss.Style
}

// NewTheme builds a theme from roles/config.
func NewTheme(noColor bool, themeName, selection string, overrides map[string]string) Theme {
	if selection == "" {
		selection = "bar"
	}
	roles, ok := presetRoles(themeName)
	if !ok {
		roles = ansiRoles()
	}
	roles = applyOverrides(roles, overrides)

	plain := lipgloss.NewStyle()
	if noColor {
		return Theme{
			NoColor: true, Roles: roles, Selection: selection,
			TopBar: plain, TopBarDim: plain, TabActive: plain, TabInactive: plain,
			Border: plain, BorderFocus: plain, PanelTitle: plain, PanelTitleDim: plain,
			Selected: plain, SelectedBar: plain,
			Normal: plain, Dim: plain, Accent: plain, OK: plain, Warn: plain, Bad: plain, Merged: plain,
			FooterKey: plain, FooterDim: plain,
		}
	}

	border := lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Border))
	borderFocus := lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent))
	sel := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.FG))
	switch selection {
	case "reverse":
		sel = lipgloss.NewStyle().Bold(true).Reverse(true)
	case "bg":
		sel = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.SelectionFG)).Background(lipgloss.Color(roles.SelectionBG))
	case "bar":
		// keep default fg + bold
	}

	return Theme{
		NoColor: false, Roles: roles, Selection: selection,
		TopBar:        lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.FG)),
		TopBarDim:     lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		TabActive:     lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)),
		TabInactive:   lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Border:        border,
		BorderFocus:   borderFocus,
		PanelTitle:    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)),
		PanelTitleDim: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Selected:      sel,
		SelectedBar:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)),
		Normal:        lipgloss.NewStyle().Foreground(lipgloss.Color(roles.FG)),
		Dim:           lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Accent:        lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent)),
		OK:            lipgloss.NewStyle().Foreground(lipgloss.Color(roles.OK)),
		Warn:          lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Warn)),
		Bad:           lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Bad)),
		Merged:        lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Merged)),
		FooterKey:     lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent)).Bold(true),
		FooterDim:     lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
	}
}

// StateStyle returns the style for a state badge.
func (t Theme) StateStyle(state string) lipgloss.Style {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "open":
		return t.OK
	case "merged":
		return t.Merged
	case "closed":
		return t.Bad
	case "draft":
		return t.Dim
	case "answered":
		return t.Accent
	default:
		return t.Dim
	}
}

// ReasonStyle returns the style for a reason chip.
func (t Theme) ReasonStyle(reason string) lipgloss.Style {
	switch reason {
	case "review_requested", "mention", "team_mention", "assign", "security_alert":
		return t.Warn
	default:
		return t.Dim
	}
}
