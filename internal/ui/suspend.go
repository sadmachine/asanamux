package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/suspend"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

const (
	// restoreDelay is how long a ticket stays selected before its reader and
	// Hunk window start again, so moving through the list wakes nothing.
	restoreDelay = 500 * time.Millisecond
	// restoreCheck is when a restore is looked at early, to show a command
	// that failed at once without waiting for the next refresh.
	restoreCheck = 1500 * time.Millisecond
)

// restoreMsg asks to restore the visible panes, if the visit that scheduled
// it is still the current one.
type restoreMsg struct{ visit int }

type checkRestoreMsg struct{}

type suspendedMsg struct {
	count int
	err   error
}

func (m *Model) suspender() suspend.Manager {
	return suspend.Manager{Cfg: m.deps.Cfg, Store: m.deps.Store, Tmux: m.deps.Tmux, Run: m.deps.Run, Self: m.deps.Self, Now: m.deps.Now}
}

// sweep suspends parked panes over the limits in the background. Feedback,
// merge request, and release checks run in the sidebar, so they need no pane.
func (m *Model) sweep() tea.Cmd {
	if m.sweeping || m.deps.Cfg.Suspend.After.Duration == 0 && m.deps.Cfg.Suspend.MaxRunning == 0 {
		return nil
	}
	m.sweeping = true
	s, groups := m.suspender(), map[string]workflow.Group{}
	for id, v := range m.views {
		groups[id] = v.Group
	}
	return func() tea.Msg {
		n, err := s.Sweep(bgctx(), groups)
		return suspendedMsg{n, err}
	}
}

// scheduleRestore starts the timer that restores the selected ticket's
// panes, once per visit.
func (m *Model) scheduleRestore() tea.Cmd {
	if m.active == "" || m.restoreVisit == m.visit {
		return nil
	}
	for _, info := range m.panes {
		if info.Suspended() && info.Kind != tmux.KindChat && info.Ticket == m.active {
			m.restoreVisit = m.visit
			visit := m.visit
			return tea.Tick(restoreDelay, func(time.Time) tea.Msg { return restoreMsg{visit} })
		}
	}
	return nil
}

// restoreVisible restores every suspended pane on screen but chats, which
// only Enter resumes. A pane that fails is not tried again until the next
// visit, or Enter in it.
func (m *Model) restoreVisible(visit int) tea.Cmd {
	if visit != m.visit || m.fail(m.syncPanes()) {
		return nil
	}
	s, side, restored := m.suspender(), m.panes[m.deps.SidebarPane], false
	for pane, info := range m.panes {
		if info.Session == tmux.Main && info.Window == side.Window && info.Suspended() && info.Kind != tmux.KindChat {
			if !m.fail(s.Restore(bgctx(), pane)) {
				restored = true
			}
		}
	}
	if !restored {
		return m.refresh()
	}
	return m.checkRestore()
}

// checkRestore refreshes once a failing command has had time to exit.
func (m *Model) checkRestore() tea.Cmd {
	return tea.Tick(restoreCheck, func(time.Time) tea.Msg { return checkRestoreMsg{} })
}

// settleRestores confirms or undoes restores from the last refresh's facts.
func (m *Model) settleRestores() {
	agents := map[string]string{}
	for _, t := range m.st.Tickets {
		for _, c := range t.Chats {
			if row, ok := m.agents[c.ID]; ok && !row.Last && c.Pane != "" {
				agents[c.Pane] = row.State
			}
		}
	}
	for _, info := range m.panes {
		if info.Restoring() {
			m.fail(m.suspender().Settle(bgctx(), m.panes, agents))
			return
		}
	}
}

// drawPlaceholder keeps the age in the shown placeholder current. Panes about
// to be restored are left alone.
func (m *Model) drawPlaceholder() {
	info := m.panes[m.shown]
	if !info.Suspended() || info.Kind != tmux.KindChat && info.Error == "" {
		return
	}
	name := ""
	if t := m.ticket(info.Ticket); t != nil {
		for _, c := range t.Chats {
			if c.Pane == m.shown {
				name = chatName(c)
			}
		}
	}
	text := suspend.Text(info, name, m.deps.Now())
	if m.placeholder[m.shown] == text || m.fail(m.suspender().Redraw(bgctx(), m.shown, text)) {
		return
	}
	// Keep only the shown pane's text: others may be drawn elsewhere.
	m.placeholder = map[string]string{m.shown: text}
}

// tagHunk records what a Hunk window shows, to open it again later.
func (m *Model) tagHunk(ticketID, pane, repo, sha string) error {
	info := m.panes[pane]
	info.Kind, info.Ticket, info.Repo, info.Commit = tmux.KindHunk, ticketID, repo, sha
	m.panes[pane] = info
	return m.deps.Tmux.SetOptions(bgctx(), tmux.PaneOption(pane, tmux.KindOption, tmux.KindHunk), tmux.PaneOption(pane, tmux.TicketOption, ticketID),
		tmux.PaneOption(pane, tmux.RepoOption, repo), tmux.PaneOption(pane, tmux.CommitOption, sha))
}

// recallHunk picks up a ticket's Hunk window opened before a reload.
func (m *Model) recallHunk(id, pane string) {
	if info := m.panes[pane]; info.Kind == tmux.KindHunk && info.Ticket == id && m.hunk[id].pane == "" {
		m.hunk[id] = hunkPane{pane: pane, repo: info.Repo, sha: info.Commit}
	}
}

// chatSuspended reports whether c's pane holds a placeholder.
func (m *Model) chatSuspended(c state.Chat) bool {
	return m.alive(c.Pane) && m.panes[c.Pane].Suspended()
}

// notePastedMsg reports a review note pasted, perhaps after resuming the chat.
type notePastedMsg struct{ err error }
