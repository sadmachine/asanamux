package ui

import (
	"slices"
	"strings"

	"github.com/sadmachine/asanamux/internal/tmux"
)

func owner(pane, value string) tmux.Option {
	return tmux.Option{Flags: "-p", Target: pane, Name: tmux.OwnerOption, Value: value}
}

// findWork recovers the visible ticket on startup, including after R.
func (m *Model) findWork() {
	side := m.deps.SidebarPane
	for pane, info := range m.panes {
		if pane == side || info.Window != m.panes[side].Window || info.Session != tmux.Main {
			continue
		}
		switch {
		case info.ReaderTicket != "":
			m.reader = tmux.WindowPane{ID: pane, ReaderTicket: info.ReaderTicket}
		case info.DescriptionSHA != "":
			m.description = tmux.WindowPane{ID: pane, DescriptionSHA: info.DescriptionSHA}
		case strings.HasPrefix(info.Owner, "work/"):
			m.shown, m.active = pane, strings.TrimPrefix(info.Owner, "work/")
			if info.Summary {
				m.summary[m.active] = pane
			}
			m.recallHunk(m.active, pane)
		case m.shown == "" && info.Owner == "":
			m.shown = pane
		}
	}
}

// startedPane handles a launch that may have finished after the cursor moved.
func (m *Model) startedPane(id, pane string) {
	if id == m.active {
		m.showFocused(pane)
	} else if !m.fail(m.syncPanes()) {
		m.rememberWork(id, pane)
	}
}

// rememberWork keeps one preferred work pane per ticket, even across reloads.
// Other chats, steps and reviews stay available from their rows.
func (m *Model) rememberWork(id, pane string) {
	if id == "" {
		return
	}
	opts := []tmux.Option{owner(pane, "work/"+id)}
	for p, info := range m.panes {
		if p != pane && !info.Summary && info.Owner == "work/"+id {
			opts = append(opts, owner(p, "idle/"+id))
		}
	}
	m.fail(m.deps.Tmux.SetOptions(bgctx(), opts...))
}

// ticketWork prefers the last displayed pane. On first visit, show a live
// chat or a summary. Browsing never starts or resumes a chat: a suspended
// one shows its placeholder.
func (m *Model) ticketWork(id string) string {
	if t := m.ticket(id); t != nil {
		for pane, info := range m.panes {
			if info.Session != tmux.Park || info.Owner != "work/"+id {
				continue
			}
			if !info.Dead {
				return pane
			}
			// Command output remains readable after the command exits.
			for _, step := range t.Steps {
				if step.Pane == pane {
					return pane
				}
			}
		}
		if chat := m.attention(t).chat; chat != "" {
			return m.chat(t, chat).Pane
		}
		for i := len(t.Chats) - 1; i >= 0; i-- {
			if p := t.Chats[i].Pane; m.alive(p) {
				return p
			}
		}
	}
	return m.summaryPane(id)
}

// switchTicket captures manual splits as well as readers, drafts and previews.
// Resolve the destination first so the park session exists before break-pane.
func (m *Model) switchTicket(id string) {
	if m.fail(m.syncPanes()) {
		return
	}
	target := m.ticketWork(id)
	if target == "" {
		return
	}
	ctx, client := bgctx(), m.deps.Tmux
	side := m.deps.SidebarPane
	if m.active != "" && m.shown != "" && m.fail(client.SaveLayout(ctx, side, m.shown, m.active)) {
		return
	}
	for pane, info := range m.panes {
		if pane == side || pane == m.shown || pane == target || info.Session != tmux.Main || info.Window != m.panes[side].Window {
			continue
		}
		ticket := m.active
		if info.ReaderTicket != "" {
			ticket = info.ReaderTicket
			if m.active == "" && m.ticket(ticket) == nil {
				// An Inbox ticket has no layout to come back to.
				if m.fail(client.Kill(ctx, pane)) {
					return
				}
				delete(m.panes, pane)
				continue
			}
		}
		if ticket != "" {
			if m.fail(client.ParkSplit(ctx, side, pane, "split/"+ticket)) {
				if !m.fail(m.syncPanes()) {
					m.restoreSplits(m.active)
				}
				return
			}
			info.Session, info.Owner = tmux.Park, "split/"+ticket
			m.panes[pane] = info
		}
	}
	m.reader, m.description = tmux.WindowPane{}, tmux.WindowPane{}
	if m.shown != target {
		m.swapWork(target, id)
	} else {
		m.rememberWork(id, target)
	}
	if m.shown != target {
		if !m.fail(m.syncPanes()) {
			m.restoreSplits(m.active)
		}
		return
	}
	if m.active != "" && m.active != id {
		m.previous = m.active
	}
	m.active = id
	m.visit++
	m.recallHunk(id, target)
	m.restoreSplits(id)
}

func (m *Model) restoreSplits(id string) {
	var splits []string
	var preview string
	for pane, info := range m.panes {
		if info.Session != tmux.Park || info.Owner != "split/"+id {
			continue
		}
		// Process-free previews can report pane_dead on older tmux versions.
		if info.DescriptionSHA != "" {
			preview = pane
		} else if !info.Dead {
			splits = append(splits, pane)
		}
	}
	// Each join splits the remaining work pane. Leave room for later splits.
	slices.Sort(splits)
	for i, pane := range splits {
		if m.fail(m.deps.Tmux.Join(bgctx(), pane, m.shown, len(splits)-i+1)) {
			continue
		}
		if ticket := m.panes[pane].ReaderTicket; ticket != "" {
			m.reader = tmux.WindowPane{ID: pane, ReaderTicket: ticket}
		}
	}
	if preview != "" && !m.fail(m.deps.Tmux.Join(bgctx(), preview, m.shown, 0)) {
		m.description = tmux.WindowPane{ID: preview, DescriptionSHA: m.panes[preview].DescriptionSHA}
	}
	if id != "" {
		m.fail(m.deps.Tmux.RestoreLayout(bgctx(), m.deps.SidebarPane, m.shown, id))
	}
}
