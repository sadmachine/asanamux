package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// dialog is a modal form drawn over the zoomed sidebar.
type dialog interface {
	// handle takes a key; it may close the dialog through m.closeDialog.
	handle(m *Model, msg tea.KeyPressMsg) tea.Cmd
	render(width int, sym symbolSet) string
}

// openDialog zooms the sidebar so the dialog has the whole window.
func (m *Model) openDialog(d dialog) {
	m.dialog = d
	m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, true))
}

func (m *Model) closeDialog() {
	m.dialog = nil
	m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, false))
}

func (m *Model) dialogView(under string) string {
	style := lipgloss.NewStyle().Border(m.sym.border).BorderForeground(lipgloss.Color("4")).Padding(0, 1)
	box := style.Render(m.dialog.render(min(64, max(30, m.width-6)), m.sym))
	x := max((m.width-lipgloss.Width(box))/2, 0)
	y := max((m.height-lipgloss.Height(box))/2, 0)
	// Float the dialog over the sidebar, faded so the dialog stands out.
	canvas := lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(muted.Render(ansi.Strip(under))),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	))
	// Canvas trims trailing blanks; restore the full height.
	return lipgloss.NewStyle().Height(m.height).Render(canvas.Render())
}

type ticketError string

func (ticketError) handle(m *Model, _ tea.KeyPressMsg) tea.Cmd {
	m.closeDialog()
	return nil
}

func (e ticketError) render(width int, _ symbolSet) string {
	return accent.Render("Cannot open ticket") + "\n\n" +
		errStyle.Width(width).Render(string(e)) + "\n\n" + muted.Render("any key closes")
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

// paste adds pasted text, its line breaks and tabs turned into spaces.
func (f *textField) paste(s string) {
	s = strings.Join(strings.Fields(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(s)), " ")
	f.value = append(f.value, []rune(s)...)
}

func (f *textField) String() string { return string(f.value) }

// paster is a dialog that takes pasted text.
type paster interface{ paste(text string) }
