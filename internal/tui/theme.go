package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

type Roles struct {
	Accent, Dim, OK, Warn, Bad, Merged, SelectionBG, SelectionFG, Border, FG string
}

func ansiRoles() Roles {
	return Roles{Accent: "4", Dim: "8", OK: "2", Warn: "3", Bad: "1", Merged: "5", SelectionBG: "4", SelectionFG: "15", Border: "8", FG: "7"}
}

func presetRoles(name string) (Roles, bool) {
	switch strings.ToLower(name) {
	case "ansi", "":
		return ansiRoles(), true
	default:
		return Roles{}, false
	}
}

func applyOverrides(r Roles, overrides map[string]string) Roles {
	for k, v := range overrides {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		switch k {
		case "accent":
			r.Accent = v
		case "dim":
			r.Dim = v
		case "ok":
			r.OK = v
		case "warn":
			r.Warn = v
		case "bad":
			r.Bad = v
		case "merged":
			r.Merged = v
		case "selection_bg":
			r.SelectionBG = v
		case "selection_fg":
			r.SelectionFG = v
		case "border":
			r.Border = v
		case "fg":
			r.FG = v
		}
	}
	return r
}

type Theme struct {
	NoColor       bool
	Roles         Roles
	Selection     string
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
		return Theme{NoColor: true, Roles: roles, Selection: selection, TopBar: plain, TopBarDim: plain, TabActive: plain, TabInactive: plain, Border: plain, BorderFocus: plain, PanelTitle: plain, PanelTitleDim: plain, Selected: plain, SelectedBar: plain, Normal: plain, Dim: plain, Accent: plain, OK: plain, Warn: plain, Bad: plain, Merged: plain, FooterKey: plain, FooterDim: plain}
	}
	sel := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.FG))
	switch selection {
	case "reverse":
		sel = lipgloss.NewStyle().Bold(true).Reverse(true)
	case "bg":
		sel = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.SelectionFG)).Background(lipgloss.Color(roles.SelectionBG))
	}
	return Theme{NoColor: false, Roles: roles, Selection: selection,
		TopBar: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.FG)), TopBarDim: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		TabActive: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)), TabInactive: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Border: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Border)), BorderFocus: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent)),
		PanelTitle: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)), PanelTitleDim: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Selected: sel, SelectedBar: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(roles.Accent)),
		Normal: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.FG)), Dim: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
		Accent: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent)), OK: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.OK)), Warn: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Warn)), Bad: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Bad)), Merged: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Merged)),
		FooterKey: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Accent)).Bold(true), FooterDim: lipgloss.NewStyle().Foreground(lipgloss.Color(roles.Dim)),
	}
}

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

func (t Theme) ReasonStyle(reason string) lipgloss.Style {
	switch reason {
	case "review_requested", "mention", "team_mention", "assign", "security_alert":
		return t.Warn
	default:
		return t.Dim
	}
}

func colorLabel(name string) string { return fmt.Sprintf("%s", name) }
