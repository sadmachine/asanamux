package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamux/internal/workflow"
)

// chatRef names a chat to resume and how the dialog lists it.
type chatRef struct{ ticketID, chatID, label string }

// resumeDialog offers to resume the chats that were running before tmux
// restarted.
type resumeDialog struct{ chats []chatRef }

// offerResume runs once after a tmux restart. It offers the chats the
// previous status marked live that are still open and can resume.
func (m *Model) offerResume() {
	if !m.restarted || m.dialog != nil {
		return
	}
	m.restarted = false
	var refs []chatRef
	for _, pt := range m.prev.Tickets {
		t := m.ticket(pt.ID)
		if t == nil || t.Archived {
			continue
		}
		for _, pc := range pt.Chats {
			c := m.chat(t, pc.ID)
			if !pc.Live || c == nil || !m.resumable(*c) {
				continue
			}
			refs = append(refs, chatRef{t.ID, c.ID, ShortID(t.ID) + " › " + c.Kind + " · " + chatName(*c)})
		}
	}
	if len(refs) > 0 {
		m.openDialog(&resumeDialog{chats: refs})
	}
}

func (d *resumeDialog) title() string { return "Resume chats" }

func (d *resumeDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "enter":
		m.closeDialog()
		var cmds []tea.Cmd
		for _, ref := range d.chats {
			cmds = append(cmds, m.resumeChat(ref.ticketID, ref.chatID))
		}
		return tea.Batch(cmds...)
	}
	return nil
}

func (d *resumeDialog) render(width, height int, sym symbolSet) string {
	lines := []string{lipgloss.NewStyle().Width(width).Render("Resume " + workflow.Count(len(d.chats), "chat") + " that tmux was running before it restarted?"), ""}
	for _, ref := range d.chats {
		lines = append(lines, "  "+truncate(ref.label, width-2))
	}
	return strings.Join(lines, "\n") + "\n\n" + keyHints(sym, "enter", "resume", "esc", "skip")
}
