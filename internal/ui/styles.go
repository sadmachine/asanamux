package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Colors are ANSI numbers, so they follow the terminal's scheme like
// asanamate's ansi-dark theme.
var (
	accent   = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	muted    = lipgloss.NewStyle().Faint(true)
	border   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	okStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	working  = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	viewing  = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	bold     = lipgloss.NewStyle().Bold(true)
	struck   = lipgloss.NewStyle().Faint(true).Strikethrough(true)
	// chip draws a key as a small filled label, as in "↵ open".
	chip = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(lipgloss.Color("8")).Bold(true)
)

// Selection backgrounds: a grey far enough from the usual dark or light
// terminal background to stand out, with faint text still readable on it.
const (
	selDark  = "\x1b[48;5;239m"
	selLight = "\x1b[48;5;252m"
)

// onBackground lays the SGR background bg under an already styled line,
// renewing it after every reset, and pads the line to width cells.
func onBackground(line, bg string, width int) string {
	const reset = "\x1b[m"
	line = strings.ReplaceAll(line, "\x1b[0m", reset)
	line = strings.ReplaceAll(line, reset, reset+bg)
	return bg + pad(line, width) + reset
}
