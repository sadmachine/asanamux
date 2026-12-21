package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// action is a sidebar action: its group and what it does in the key help.
// rows names the row kinds it works on; none means every row.
type action struct {
	name, group, help string
	rows              []RowKind
}

// actions lists every configurable action in help order.
var actions = []action{
	{name: "prev_ticket", group: "Move", help: "previous ticket"},
	{name: "next_ticket", group: "Move", help: "next ticket"},
	{name: "last_ticket", group: "Move", help: "last ticket"},
	{name: "top", group: "Move", help: "first row"},
	{name: "bottom", group: "Move", help: "last row"},
	{name: "filter", group: "Move", help: "filter tickets"},
	{name: "show", group: "Ticket", help: "open the row, focus it"},
	{name: "ticket", group: "Ticket", help: "toggle ticket reader"},
	{name: "feedback", group: "Ticket", help: "wait for feedback / cancel"},
	{name: "acknowledge", group: "Ticket", help: "acknowledge a reply"},
	{name: "chat", group: "Ticket", help: "new chat"},
	{name: "sessions", group: "Ticket", help: "resume linked chat"},
	{name: "archive", group: "Ticket", help: "archive…"},
	{name: "next", group: "Steps", help: "run this or the next step"},
	{name: "mark", group: "Steps", help: "mark done or skipped", rows: []RowKind{StepRow}},
	{name: "dismiss", group: "Steps", help: "dismiss draft badge"},
	{name: "review", group: "Review", help: "open review commits"},
	{name: "reviewed", group: "Review", help: "mark reviewed", rows: []RowKind{CommitRow}},
	{name: "next_commit", group: "Review", help: "next commit", rows: []RowKind{CommitRow}},
	{name: "prev_commit", group: "Review", help: "previous commit", rows: []RowKind{CommitRow}},
	{name: "description", group: "Review", help: "expand commit description"},
	{name: "note", group: "Review", help: "note to fix chat", rows: []RowKind{CommitRow}},
	{name: "cleanup", group: "Session", help: "clean worktrees"},
	{name: "reload", group: "Session", help: "reload asanamux"},
	{name: "palette", group: "Session", help: "command palette"},
	{name: "help", group: "Session", help: "these keys"},
	{name: "quit", group: "Session", help: "detach"},
}

// rowNames names row kinds in the key help's title.
var rowNames = map[RowKind]string{TicketRow: "ticket", StepRow: "step", ChatRow: "chat", CommitRow: "commit"}

// firstKey is the first key bound to an action, or "".
func (m *Model) firstKey(name string) string {
	if keys := m.deps.Cfg.Keys[name]; len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// keys names the keys bound to an action, such as "A/z".
func (m *Model) keys(name string) string {
	var out []string
	for _, k := range m.deps.Cfg.Keys[name] {
		out = append(out, m.sym.key(k))
	}
	return strings.Join(out, "/")
}

// helpDialog lists the sidebar's keys by group, dimming those that do not
// work on the selected row, with a legend of the row glyphs; any key closes
// it.
type helpDialog struct {
	heading string
	groups  []helpGroup
}

type helpGroup struct {
	name  string
	lines [][3]string // key, what it does, "dim" when it does not apply
}

func (m *Model) openHelp() {
	d := &helpDialog{heading: "Keys"}
	r, ok := m.selected()
	if ok {
		d.heading += " · on a " + rowNames[r.Kind] + " row"
	}
	move := helpGroup{name: "Move", lines: [][3]string{{"j k", "down, up"}, {"h l", "fold, unfold"}}}
	if k := m.deps.Cfg.Sidebar.FocusKey; k != "" {
		move.lines = append(move.lines, [3]string{k, "back to the sidebar"})
	}
	d.groups = append(d.groups, move)
	for _, a := range actions {
		k := m.keys(a.name)
		if k == "" {
			continue
		}
		dim := ""
		if len(a.rows) > 0 && !(ok && slices.Contains(a.rows, r.Kind)) {
			dim = "dim"
		}
		if n := len(d.groups); d.groups[n-1].name != a.group {
			d.groups = append(d.groups, helpGroup{name: a.group})
		}
		g := &d.groups[len(d.groups)-1]
		g.lines = append(g.lines, [3]string{k, a.help, dim})
	}
	m.openDialog(d)
}

func (d *helpDialog) handle(m *Model, _ tea.KeyPressMsg) tea.Cmd {
	m.closeDialog()
	return nil
}

func (d *helpDialog) title() string { return d.heading }

// legend explains the glyphs the sidebar draws.
func legend(sym symbolSet) helpGroup {
	return helpGroup{name: "Legend", lines: [][3]string{
		{warn.Render(sym.states["waiting"]), "needs you"}, {working.Render(sym.spinner(2)), "working"},
		{working.Render(sym.waiting), "waiting on check or merge"},
		{accent.Render(sym.ready), "ready to run"}, {muted.Render(sym.pending), "waiting on steps"},
		{errStyle.Render(sym.failed), "failed"}, {okStyle.Render(sym.done), "done"},
	}}
}

func (d *helpDialog) render(width, height int, sym symbolSet) string {
	groups := append(append([]helpGroup{}, d.groups...), legend(sym))
	draw := func(g helpGroup) string {
		var b strings.Builder
		b.WriteString(accent.Render(g.name))
		for _, l := range g.lines {
			key, text := accent.Render(pad(truncate(l[0], 7), 7)), l[1]
			if l[2] == "dim" {
				key, text = muted.Render(pad(truncate(l[0], 7), 7)), muted.Render(text)
			}
			b.WriteString("\n" + key + " " + text)
		}
		return b.String()
	}
	// Two columns when they fit, else one.
	cols := 1
	if width >= 64 {
		cols = 2
	}
	per := (len(groups) + cols - 1) / cols
	var columns []string
	for c := 0; c < cols; c++ {
		var parts []string
		for _, g := range groups[min(c*per, len(groups)):min((c+1)*per, len(groups))] {
			parts = append(parts, draw(g))
		}
		columns = append(columns, lipgloss.NewStyle().PaddingRight(4).Render(strings.Join(parts, "\n\n")))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, columns...)
	return body + "\n\n" + muted.Render("Dimmed keys work on other rows. Keys come from [keys] in your config.")
}
