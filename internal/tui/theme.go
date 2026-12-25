package tui

import (
	"charm.land/lipgloss/v2"
)

// Theme holds styles. All colors use ANSI palette (0-15) so they match the
// user's terminal theme. No truecolor defaults.
type Theme struct {
	NoColor bool

	TopBar        lipgloss.Style
	TabActive     lipgloss.Style
	TabInactive   lipgloss.Style
	TabCount      lipgloss.Style
	Status        lipgloss.Style
	Help          lipgloss.Style
	Selected      lipgloss.Style
	Normal        lipgloss.Style
	Dim           lipgloss.Style
	StateOpen     lipgloss.Style
	StateMerged   lipgloss.Style
	StateClosed   lipgloss.Style
	StateDraft    lipgloss.Style
	StateAnswered lipgloss.Style
	Reason        lipgloss.Style
	Toast         lipgloss.Style
	Error         lipgloss.Style
}

// NewTheme returns the TUI theme. When noColor is true styles are plain.
func NewTheme(noColor bool) Theme {
	if noColor {
		plain := lipgloss.NewStyle()
		return Theme{
			NoColor: true,
			TopBar:  plain, TabActive: plain, TabInactive: plain,
			TabCount: plain, Status: plain, Help: plain, Selected: plain,
			Normal: plain, Dim: plain, StateOpen: plain, StateMerged: plain,
			StateClosed: plain, StateDraft: plain, StateAnswered: plain,
			Reason: plain, Toast: plain, Error: plain,
		}
	}
	// ANSI 0-15 only.
	return Theme{
		TopBar:        lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("0")).Bold(true),
		TabActive:     lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true).Underline(true),
		TabInactive:   lipgloss.NewStyle().Foreground(lipgloss.Color("7")),
		TabCount:      lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Status:        lipgloss.NewStyle().Foreground(lipgloss.Color("7")),
		Help:          lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Selected:      lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("4")).Bold(true),
		Normal:        lipgloss.NewStyle().Foreground(lipgloss.Color("7")),
		Dim:           lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		StateOpen:     lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		StateMerged:   lipgloss.NewStyle().Foreground(lipgloss.Color("5")),
		StateClosed:   lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		StateDraft:    lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		StateAnswered: lipgloss.NewStyle().Foreground(lipgloss.Color("6")),
		Reason:        lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		Toast:         lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		Error:         lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
	}
}
