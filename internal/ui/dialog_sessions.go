package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type conversation struct {
	Provider, Title, Activity string
	Session                   string `json:"session_id"`
	Ticket                    string `json:"task_gid"`
	Updated                   string `json:"updated_at"`
	Archived                  bool
}

type sessionsDialog struct {
	id      string
	cursor  int
	rows    []conversation
	message string
}

type sessionsMsg struct {
	dialog *sessionsDialog
	rows   []conversation
	err    error
}

func (m *Model) openSessions(id string) tea.Cmd {
	d := &sessionsDialog{id: id, message: "Loading linked chats…"}
	m.openDialog(d)
	run := m.deps.Run
	return func() tea.Msg {
		out, err := commandOutput(run, "asana-sessions", "list", id, "--json")
		var result struct {
			Version       int
			Conversations []conversation
			Diagnostics   []struct{ Message string }
		}
		if err == nil {
			err = json.Unmarshal([]byte(out), &result)
		}
		if err == nil && result.Version != 1 {
			err = fmt.Errorf("unsupported asana-sessions response version %d", result.Version)
		}
		for _, c := range result.Conversations {
			if c.Ticket != id || c.Session == "" || (c.Provider != "claude" && c.Provider != "codex") {
				err = fmt.Errorf("invalid linked chat for %s", id)
				break
			}
		}
		if err == nil && len(result.Conversations) == 0 && len(result.Diagnostics) > 0 {
			err = fmt.Errorf("asana-sessions: %s", singleLine(result.Diagnostics[0].Message))
		}
		return sessionsMsg{d, result.Conversations, err}
	}
}

func (d *sessionsDialog) title() string { return "Linked chats · " + d.id }

func (d *sessionsDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "up", "k":
		d.cursor = max(0, d.cursor-1)
	case "down", "j":
		d.cursor = max(0, min(len(d.rows)-1, d.cursor+1))
	case "enter":
		if len(d.rows) == 0 {
			return nil
		}
		row := d.rows[d.cursor]
		m.closeDialog()
		t := m.ticket(d.id)
		if t == nil || t.Archived {
			m.status = "Ticket no longer open"
			return nil
		}
		if m.fail(m.syncPanes()) {
			return nil
		}
		for _, c := range t.Chats {
			if c.Provider == row.Provider && c.SessionID == row.Session && m.alive(c.Pane) {
				return m.show(Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID})
			}
		}
		if row.Activity == "active" {
			m.status = "Chat active in another process"
			return nil
		}
		m.status = "resuming linked chat…"
		s := m.starter()
		return func() tea.Msg {
			c, err := s.ResumeLinked(bgctx(), d.id, row.Provider, row.Session)
			return chatStartedMsg{d.id, c, err}
		}
	}
	return nil
}

func (d *sessionsDialog) render(width, height int, sym symbolSet) string {
	if len(d.rows) == 0 {
		return truncate(d.message, width) + "\n\n" + keyHints(sym, "esc", "close")
	}
	var lines []string
	count := max(1, height-3)
	start := max(0, d.cursor-count+1)
	for i := start; i < min(start+count, len(d.rows)); i++ {
		c := d.rows[i]
		when := strings.Replace(c.Updated, "T", " ", 1)
		label := fmt.Sprintf("%s  %s  %s", c.Provider, when[:min(16, len(when))], c.Activity)
		if c.Archived {
			label += " archived"
		}
		line := truncate(singleLine(label+"  "+cmp.Or(c.Title, c.Session)), width-2)
		if i == d.cursor {
			line = accent.Render(sym.cursor + " " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n") + "\n\n" + keyHints(sym, "↑↓", "choose", "enter", "resume", "esc", "cancel")
}
