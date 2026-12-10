package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// dialog is a modal form drawn over the zoomed sidebar.
type dialog interface {
	// handle takes a key; it may close the dialog through m.closeDialog.
	handle(m *Model, msg tea.KeyPressMsg) tea.Cmd
	render(width int) string
}

var box = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("4")).Padding(0, 1)

// openDialog zooms the sidebar so the dialog has the whole window.
func (m *Model) openDialog(d dialog) {
	m.dialog = d
	m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, true))
}

func (m *Model) closeDialog() {
	m.dialog = nil
	m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, false))
}

func (m *Model) dialogView() string {
	body := box.Render(m.dialog.render(min(64, max(30, m.width-6))))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, body)
}

// textField is a one-line text input.
type textField struct{ value []rune }

func (f *textField) key(msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "backspace":
		if len(f.value) > 0 {
			f.value = f.value[:len(f.value)-1]
		}
		return true
	}
	if msg.Text != "" && !strings.ContainsAny(msg.Text, "\r\n\t") {
		f.value = append(f.value, []rune(msg.Text)...)
		return true
	}
	return false
}

func (f *textField) String() string { return string(f.value) }

func checkbox(on bool) string {
	if on {
		return okStyle.Render("[x]")
	}
	return "[ ]"
}
