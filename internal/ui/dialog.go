package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// dialog is a modal form: a popup over the zoomed sidebar, or, for an
// inline dialog, a box at the sidebar's foot that leaves the work pane in
// sight.
type dialog interface {
	// handle takes a key; it may close the dialog through m.closeDialog.
	handle(m *Model, msg tea.KeyPressMsg) tea.Cmd
	// title is set into the box's top edge.
	title() string
	render(width, height int, sym symbolSet) string
}

// inlineDialog is a dialog drawn at the sidebar's foot without zooming.
type inlineDialog interface{ inline() }

// openDialog zooms the sidebar so a popup has the whole window.
func (m *Model) openDialog(d dialog) {
	m.dialog = d
	if _, ok := d.(inlineDialog); !ok {
		m.zoomed = true
		m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, true))
	}
}

func (m *Model) closeDialog() {
	m.dialog = nil
	if m.zoomed {
		m.zoomed = false
		m.fail(m.deps.Tmux.Zoom(context.Background(), m.deps.SidebarPane, false))
	}
}

// frame boxes body with title set into the top edge, in the accent color.
func (m *Model) frame(title, body string, width int) string {
	return box(m.sym, accent.Render(title), body, width, "4")
}

// box draws body, width cells wide, in a border of ANSI color with the
// styled title set into the top edge.
func box(sym symbolSet, title, body string, width int, color string) string {
	b := sym.border
	edge := lipgloss.NewStyle().Foreground(lipgloss.Color(color))
	inner := lipgloss.NewStyle().Width(width).Render(body)
	boxed := lipgloss.NewStyle().Border(b).BorderTop(false).BorderForeground(lipgloss.Color(color)).Padding(0, 1).Render(inner)
	w := lipgloss.Width(boxed)
	lead := b.TopLeft + b.Top + " "
	title = truncate(title, max(1, w-lipgloss.Width(lead)-3))
	fill := max(0, w-lipgloss.Width(lead)-lipgloss.Width(title)-2)
	return edge.Render(lead) + title + " " + edge.Render(strings.Repeat(b.Top, fill)+b.TopRight) + "\n" + boxed
}

func (m *Model) dialogView(under string) string {
	if _, ok := m.dialog.(inlineDialog); ok {
		return under
	}
	width := min(84, max(30, m.width-8))
	box := m.frame(m.dialog.title(), m.dialog.render(width, m.height-2, m.sym), width)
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

// inlineView is an inline dialog's box, sized to the sidebar, or "".
func (m *Model) inlineView() string {
	if _, ok := m.dialog.(inlineDialog); !ok {
		return ""
	}
	width := max(10, m.width-4)
	return m.frame(m.dialog.title(), m.dialog.render(width, m.height-2, m.sym), width)
}

// keyHints lays out keys as chips, each followed by what it does, from
// key, label pairs.
func keyHints(sym symbolSet, pairs ...string) string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, chip.Render(" "+sym.key(pairs[i])+" ")+" "+muted.Render(pairs[i+1]))
	}
	return strings.Join(out, "  ")
}

type ticketError string

func (ticketError) handle(m *Model, _ tea.KeyPressMsg) tea.Cmd {
	m.closeDialog()
	return nil
}

func (ticketError) title() string { return "Cannot open ticket" }

func (e ticketError) render(width, height int, sym symbolSet) string {
	return errStyle.Width(width).Render(string(e)) + "\n\n" + keyHints(sym, "any", "close")
}

// textField is a text input. A multiline field keeps the line breaks of
// pasted text.
type textField struct {
	value     []rune
	multiline bool
}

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

// paste adds pasted text. A one-line field turns line breaks and tabs into
// spaces.
func (f *textField) paste(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if !f.multiline {
		s = strings.Join(strings.Fields(s), " ")
	}
	f.value = append(f.value, []rune(s)...)
}

func (f *textField) String() string { return string(f.value) }

// view draws the text wrapped to width with a caret at its end, or the
// placeholder while empty.
func (f *textField) view(width int, placeholder string, focused bool) string {
	caret := ""
	if focused {
		caret = lipgloss.NewStyle().Reverse(true).Render(" ")
	}
	if len(f.value) == 0 {
		if focused {
			return caret
		}
		return muted.Render(truncate(placeholder, width))
	}
	return lipgloss.NewStyle().Width(width).Render(f.String() + caret)
}

// paster is a dialog that takes pasted text.
type paster interface{ paste(m *Model, text string) }

// filterDialog narrows the ticket list as the user types, in a box at the
// sidebar's foot. Enter keeps the filter; esc clears it.
type filterDialog struct{ text textField }

func (d *filterDialog) inline() {}

func (d *filterDialog) title() string { return "Filter tickets" }

func (d *filterDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		d.text.value = nil
		m.closeDialog()
	case "enter":
		m.closeDialog()
	case "up":
		m.move(-1)
		return nil
	case "down":
		m.move(1)
		return nil
	default:
		d.text.key(msg)
	}
	m.filter = d.text.String()
	m.rebuild()
	return nil
}

func (d *filterDialog) paste(m *Model, text string) {
	d.text.paste(text)
	m.filter = d.text.String()
	m.rebuild()
}

func (d *filterDialog) render(width, height int, sym symbolSet) string {
	return d.text.view(width, "Title or ID", true) + "\n" + keyHints(sym, "enter", "keep", "esc", "clear")
}
