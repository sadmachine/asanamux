package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// action is a sidebar action: short names it in the footer, help in the key
// help.
type action struct{ name, short, help string }

// actions lists every configurable action in help order.
var actions = []action{
	{"show", "show", "show the row and focus it; run a ready step"},
	{"ticket", "ticket", "open the ticket in asanamate beside the work pane"},
	{"chat", "chat", "start a fix or explore chat"},
	{"next", "next", "run the ticket's next ready step"},
	{"mark", "mark", "mark a step done, skipped, or computed"},
	{"review", "review", "open the first unreviewed commit"},
	{"reviewed", "reviewed", "mark the commit reviewed"},
	{"next_commit", "next", "show the next commit"},
	{"prev_commit", "prev", "show the previous commit"},
	{"note", "note", "paste a review note into the fix chat"},
	{"dismiss", "dismiss", "dismiss the ticket's draft badge"},
	{"cleanup", "cleanup", "look for merged worktrees to remove"},
	{"archive", "archive", "archive the ticket"},
	{"reload", "reload", "restart on the installed asanamux and config"},
	{"help", "keys", "show these keys"},
	{"quit", "detach", "detach from asanamux"},
}

// Footer actions for commit rows and for every other row, most useful
// first; the help key always follows.
var (
	commitFooter = []string{"reviewed", "note", "next_commit", "prev_commit"}
	rowFooter    = []string{"show", "chat", "ticket", "next", "mark", "review"}
)

// footerNames lists the footer's actions for the selected row.
func (m *Model) footerNames() []string {
	if r, ok := m.selected(); ok && r.Kind == CommitRow {
		return commitFooter
	}
	return rowFooter
}

// firstKey is the first key bound to an action, or "".
func (m *Model) firstKey(name string) string {
	if keys := m.deps.Cfg.Keys[name]; len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// keys names the keys bound to an action, such as "A/z".
func (m *Model) keys(name string) string { return strings.Join(m.deps.Cfg.Keys[name], "/") }

// hint is an action's first key and short name, or "" when it has no key.
func (m *Model) hint(name string) string {
	for _, a := range actions {
		if a.name == name && len(m.deps.Cfg.Keys[name]) > 0 {
			return m.deps.Cfg.Keys[name][0] + " " + a.short
		}
	}
	return ""
}

// footer lists as many of the actions as fit the width, then the help key.
func (m *Model) footer(names []string) string {
	var out, help []string
	if h := m.hint("help"); h != "" {
		help = []string{h}
	}
	for _, n := range names {
		h := m.hint(n)
		if h == "" {
			continue
		}
		if lipgloss.Width(" "+strings.Join(slices.Concat(out, []string{h}, help), "  ")) > m.width {
			break
		}
		out = append(out, h)
	}
	return " " + strings.Join(append(out, help...), "  ")
}

// helpDialog lists the sidebar's keys; any key closes it.
type helpDialog struct{ lines [][2]string }

func (m *Model) openHelp() {
	d := &helpDialog{lines: [][2]string{{"↑↓ j k", "move"}, {"←→ h l", "collapse or expand a ticket"}}}
	for _, a := range actions {
		if k := m.keys(a.name); k != "" {
			d.lines = append(d.lines, [2]string{k, a.help})
		}
	}
	m.openDialog(d)
}

func (d *helpDialog) handle(m *Model, _ tea.KeyPressMsg) tea.Cmd {
	m.closeDialog()
	return nil
}

func (d *helpDialog) render(width int, _ symbolSet) string {
	var b strings.Builder
	b.WriteString(accent.Render("Keys") + "\n\n")
	for _, l := range d.lines {
		fmt.Fprintf(&b, "%s %s\n", accent.Render(fmt.Sprintf("%-9s", truncate(l[0], 9))), truncate(l[1], width-10))
	}
	b.WriteString("\n" + muted.Render("any key closes"))
	return b.String()
}
