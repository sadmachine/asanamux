package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// paletteDialog finds a sidebar action by name or description and runs it.
// Actions that do not work on the selected row are listed dimmed and do
// not run.
type paletteDialog struct {
	text    textField
	cursor  int
	rowKind RowKind
	onRow   bool
	keys    map[string]string // bound keys by action, such as "A/z"
}

func (m *Model) openPalette() {
	d := &paletteDialog{keys: map[string]string{}}
	if r, ok := m.selected(); ok {
		d.rowKind, d.onRow = r.Kind, true
	}
	for _, a := range actions {
		d.keys[a.name] = m.keys(a.name)
	}
	m.openDialog(d)
}

// matches are the actions whose name or help holds the typed text, in help
// order.
func (d *paletteDialog) matches() []action {
	q := strings.ToLower(d.text.String())
	var out []action
	for _, a := range actions {
		if a.name != "palette" && (strings.Contains(strings.ToLower(a.help), q) || strings.Contains(a.name, q)) {
			out = append(out, a)
		}
	}
	return out
}

func (d *paletteDialog) enabled(a action) bool {
	return len(a.rows) == 0 || d.onRow && slices.Contains(a.rows, d.rowKind)
}

func (d *paletteDialog) title() string { return "Actions" }

func (d *paletteDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	matches := d.matches()
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "up":
		d.cursor = max(0, d.cursor-1)
	case "down":
		d.cursor = max(0, min(len(matches)-1, d.cursor+1))
	case "enter":
		if d.cursor < len(matches) && d.enabled(matches[d.cursor]) {
			m.closeDialog()
			return m.runAction(matches[d.cursor].name)
		}
	default:
		if d.text.key(msg) {
			d.cursor = 0
		}
	}
	return nil
}

func (d *paletteDialog) paste(_ *Model, text string) {
	d.text.paste(text)
	d.cursor = 0
}

func (d *paletteDialog) render(width, height int, sym symbolSet) string {
	lines := []string{d.text.view(width, "Action", true)}
	matches := d.matches()
	count := max(1, height-4)
	start := max(0, d.cursor-count+1)
	for i := start; i < min(start+count, len(matches)); i++ {
		a := matches[i]
		lead, help, keys := "  ", a.help, d.keys[a.name]
		if i == d.cursor {
			lead = accent.Render(sym.cursor + " ")
		}
		if !d.enabled(a) {
			help = muted.Render(help)
		}
		left := lead + truncate(help, width-lipgloss.Width(keys)-4)
		lines = append(lines, left+strings.Repeat(" ", max(1, width-lipgloss.Width(left)-lipgloss.Width(keys)))+muted.Render(keys))
	}
	if len(matches) == 0 {
		lines = append(lines, muted.Render("  no matching action"))
	}
	return strings.Join(lines, "\n") + "\n\n" + keyHints(sym, "enter", "run", "esc", "close")
}
