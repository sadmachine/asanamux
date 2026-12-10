package ui

import "charm.land/lipgloss/v2"

// Colors are ANSI numbers, so they follow the terminal's scheme like
// asanamate's ansi-dark theme.
var (
	accent   = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	muted    = lipgloss.NewStyle().Faint(true)
	okStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	working  = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	viewing  = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	selected = lipgloss.NewStyle().Reverse(true)
)
