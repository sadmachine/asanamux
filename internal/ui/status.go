package ui

import (
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/status"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// statusEvery is how often an unchanged status is written again, so
// readers can tell a running sidebar from a stale file.
const statusEvery = time.Minute

// loadStatus reads the status the last sidebar published and the tmux
// server's ID, and forgets stored panes when the server has restarted.
// Only the sidebar calls it: summaries share New.
func (m *Model) loadStatus() {
	ctx := bgctx()
	if f, ok, err := status.Read(m.deps.Store.Dir); err == nil {
		m.prev, m.prevOK = f, ok
	}
	m.server, _ = m.deps.Tmux.ServerID(ctx)
	if m.prevOK && m.prev.Server != "" && m.server != "" && m.prev.Server != m.server {
		_, err := m.deps.Store.Update(func(s *state.State) error { s.ForgetPanes(); return nil })
		m.restarted = !m.fail(err)
	}
}

// publishStatus writes status.json when it changed or a minute passed.
func (m *Model) publishStatus() {
	m.trackSince()
	f := m.statusFile()
	now := m.deps.Now()
	if f.Same(m.published) && now.Sub(m.publishedAt) < statusEvery {
		return
	}
	if err := status.Write(m.deps.Store.Dir, f); err != nil {
		if m.refreshErr == "" {
			m.refreshErr = "status: " + err.Error()
		}
		return
	}
	m.published, m.publishedAt = f, now
}

// statusFile is every open ticket's evaluated status.
func (m *Model) statusFile() status.File {
	f := status.File{UpdatedAt: m.deps.Now(), Server: m.server, Counts: map[string]int{}, Tickets: []status.Ticket{}}
	for g := range groupNames {
		f.Counts[g.Key()] = 0
	}
	for i := range m.st.Tickets {
		t := &m.st.Tickets[i]
		if t.Archived {
			continue
		}
		v := m.views[t.ID]
		st := status.Ticket{ID: t.ID, Title: t.Title, URL: t.URL, Branch: t.Branch, Group: v.Group.Key(), Stage: v.Stage,
			Reason: m.reason(t), Since: m.since[t.ID], Dirty: m.dirty[t.ID]}
		for _, c := range t.Chats {
			st.Chats = append(st.Chats, status.Chat{ID: c.ID, Provider: c.Provider, Live: m.alive(c.Pane), Suspended: m.chatSuspended(c)})
		}
		f.Counts[st.Group]++
		f.Tickets = append(f.Tickets, st)
	}
	return f
}

func (m *Model) reason(t *state.Ticket) string { return ansi.Strip(m.attention(t).text) }

// sinceKey is what must change for a ticket's age to restart. Only
// Needs-you reasons count: other groups' reasons carry their own elapsed
// time, which changes every minute.
func sinceKey(group, reason string) string {
	if group != workflow.NeedsYou.Key() {
		return group
	}
	return group + "\x00" + reason
}

// trackSince restarts a ticket's age when its group or reason changes. A
// ticket first seen keeps the previous sidebar's age when nothing changed.
func (m *Model) trackSince() {
	now := m.deps.Now()
	for i := range m.st.Tickets {
		t := &m.st.Tickets[i]
		if t.Archived {
			continue
		}
		key := sinceKey(m.views[t.ID].Group.Key(), m.reason(t))
		old, seen := m.sinceKey[t.ID]
		if seen && old == key {
			continue
		}
		at := now
		if p := m.prev.Ticket(t.ID); !seen && p != nil && !p.Since.IsZero() && sinceKey(p.Group, p.Reason) == key {
			at = p.Since
		}
		m.since[t.ID], m.sinceKey[t.ID] = at, key
	}
}
