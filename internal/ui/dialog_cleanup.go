package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamux/internal/cleanup"
)

type cleanupFoundMsg struct {
	cands  []cleanup.Candidate
	manual bool
	err    error
}

type cleanupDoneMsg struct {
	removed int
	err     error
}

// panesClosedMsg reports the unused panes closed in the background.
type panesClosedMsg struct {
	count int
	err   error
}

type archivedMsg struct {
	id, reason string
	removed    bool
	err        error
}

func (m *Model) cleaner() cleanup.Cleaner {
	return cleanup.Cleaner{Cfg: m.deps.Cfg, Git: m.deps.Git, Run: m.deps.Run, Store: m.deps.Store, Tmux: m.deps.Tmux}
}

// closePanes closes parked panes left by archived tickets and the like.
func (m *Model) closePanes() tea.Cmd {
	c := m.cleaner()
	return func() tea.Msg {
		n, err := c.ClosePanes(context.Background())
		return panesClosedMsg{n, err}
	}
}

// findCleanup looks for removable worktrees in the background.
func (m *Model) findCleanup(manual bool) tea.Cmd {
	m.lastCleanup = m.deps.Now()
	if manual {
		m.status = "checking worktrees…"
	}
	c, tickets, merged := m.cleaner(), m.st.Tickets, m.prs
	return func() tea.Msg {
		cands, err := c.Candidates(context.Background(), tickets, merged)
		return cleanupFoundMsg{cands, manual, err}
	}
}

func (m *Model) cleanupFound(msg cleanupFoundMsg) {
	m.fail(msg.err)
	switch {
	case len(msg.cands) == 0:
		if msg.manual && msg.err == nil {
			m.status = "no merged worktrees to remove"
		}
	case m.dialog == nil:
		d := &cleanupDialog{cands: msg.cands, checked: make([]bool, len(msg.cands))}
		for i := range d.checked {
			d.checked[i] = true
		}
		m.openDialog(d)
	}
}

// archive archives a ticket in the background; its worktree goes too when
// clean and merged.
func (m *Model) archive(id string) tea.Cmd {
	m.status = "archiving " + id + "…"
	c, merged := m.cleaner(), m.prs
	return func() tea.Msg {
		removed, why, err := c.Archive(context.Background(), id, merged)
		return archivedMsg{id: id, reason: why, removed: removed, err: err}
	}
}

func (m *Model) archived(msg archivedMsg) tea.Cmd {
	if m.fail(msg.err) {
		return m.refresh()
	}
	m.dropPanes(msg.id)
	switch {
	case msg.removed:
		m.status = "archived " + msg.id + " and removed its worktree"
	case msg.reason != "" && msg.reason != "no worktree":
		m.status = "archived " + msg.id + "; kept worktree: " + msg.reason
	default:
		m.status = "archived " + msg.id
	}
	if t := m.ticket(msg.id); t != nil {
		t.Archived = true
	}
	m.rebuild()
	// Runs after the sidebar has moved on and parked what was on screen.
	return tea.Batch(m.refresh(), m.closePanes())
}

// dropPanes closes the summary and Hunk panes the sidebar opened for a
// ticket, except the one on screen. A summary on screen stays tracked, so
// display closes it once it is swapped out.
func (m *Model) dropPanes(id string) {
	for _, p := range []string{m.summary[id], m.hunk[id].pane} {
		if p != "" && p != m.shown {
			_ = m.deps.Tmux.Kill(context.Background(), p)
		}
	}
	if m.summary[id] != m.shown {
		delete(m.summary, id)
	}
	delete(m.hunk, id)
}

// cleanupDialog lists removable worktrees, all selected.
type cleanupDialog struct {
	cands   []cleanup.Candidate
	checked []bool
	cursor  int
}

func (d *cleanupDialog) selected() []cleanup.Candidate {
	var out []cleanup.Candidate
	for i, c := range d.cands {
		if d.checked[i] {
			out = append(out, c)
		}
	}
	return out
}

func (d *cleanupDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "up", "k":
		d.cursor = max(0, d.cursor-1)
	case "down", "j":
		d.cursor = min(len(d.cands)-1, d.cursor+1)
	case "space":
		d.checked[d.cursor] = !d.checked[d.cursor]
	case "a":
		all := len(d.selected()) < len(d.cands)
		for i := range d.checked {
			d.checked[i] = all
		}
	case "enter":
		m.closeDialog()
		picked, c := d.selected(), m.cleaner()
		if len(picked) == 0 {
			return nil
		}
		for _, p := range picked {
			m.dropPanes(p.TicketID)
		}
		m.status = "removing worktrees…"
		return func() tea.Msg {
			var errs []error
			n := 0
			for _, p := range picked {
				if err := c.Remove(context.Background(), p); err != nil {
					errs = append(errs, err)
				} else {
					n++
				}
			}
			return cleanupDoneMsg{removed: n, err: errors.Join(errs...)}
		}
	}
	return nil
}

func (d *cleanupDialog) title() string { return "Remove merged worktrees" }

func (d *cleanupDialog) render(width, height int, sym symbolSet) string {
	var b strings.Builder
	b.WriteString(muted.Render("Clean, and merged in every repo") + "\n\n")
	cursorWidth := lipgloss.Width(sym.cursor) + 1
	checkWidth := max(lipgloss.Width(sym.check(true)), lipgloss.Width(sym.check(false))) + 1
	indent := cursorWidth + checkWidth
	textWidth := max(1, width-indent)
	for i, c := range d.cands {
		lead := strings.Repeat(" ", cursorWidth)
		if i == d.cursor {
			lead = accent.Render(sym.cursor + " ")
		}
		name := cmp.Or(c.Title, c.TicketID)
		b.WriteString(lead + sym.check(d.checked[i]) + " " + truncate(name, textWidth) + "\n")
		if c.Worktree != "" {
			b.WriteString(strings.Repeat(" ", indent) + muted.Render(truncate(c.Worktree, textWidth)) + "\n")
		}
	}
	b.WriteString("\n" + muted.Render("Branches are kept.") + "\n\n")
	b.WriteString(keyHints(sym, "space", "toggle", "a", "all/none", "enter", "remove", "esc", "later"))
	return b.String()
}

// archiveDialog confirms archiving a ticket, saying what it will close.
type archiveDialog struct {
	id, name     string
	chats, steps int // live panes archiving kills
	worktree     bool
}

func (m *Model) openArchiveDialog(id string) {
	t := m.ticket(id)
	if t == nil {
		return
	}
	m.syncPanes()
	d := &archiveDialog{id: id, name: t.Title, worktree: t.Worktree != ""}
	for _, c := range t.Chats {
		if m.alive(c.Pane) {
			d.chats++
		}
	}
	for _, s := range t.Steps {
		if m.alive(s.Pane) {
			d.steps++
		}
	}
	m.openDialog(d)
}

func (d *archiveDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "n":
		m.closeDialog()
	case "y", "enter":
		m.closeDialog()
		return m.archive(d.id)
	}
	return nil
}

func (d *archiveDialog) title() string { return "Archive " + strings.TrimPrefix(ShortID(d.id), "·") }

func (d *archiveDialog) render(width, height int, sym symbolSet) string {
	var b strings.Builder
	b.WriteString(bold.Render(truncate(d.name, width)) + "\n\n")
	var closes []string
	for _, n := range []struct {
		count int
		noun  string
	}{{d.chats, "chat"}, {d.steps, "step"}} {
		if n.count == 1 {
			closes = append(closes, "1 running "+n.noun)
		} else if n.count > 1 {
			closes = append(closes, fmt.Sprintf("%d running %ss", n.count, n.noun))
		}
	}
	if len(closes) > 0 {
		b.WriteString(warn.Render("Closes "+strings.Join(closes, " and ")+".") + "\n")
	}
	b.WriteString("Closes its reader, Hunk window, and splits.\n")
	if d.worktree {
		b.WriteString("Removes the worktree when clean and merged.\n")
	}
	b.WriteString(muted.Render("Branches are kept.") + "\n\n")
	b.WriteString(keyHints(sym, "y", "archive", "esc", "cancel"))
	return b.String()
}
