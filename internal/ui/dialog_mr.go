package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
)

// mrDialog picks the merge request target; the step's first target is the
// default.
type mrDialog struct {
	ticketID, key, branch string
	targets               []string
	pick                  int
	repos                 []string
}

func (m *Model) openMRDialog(ticketID string, s config.Step) {
	t := m.ticket(ticketID)
	if t == nil {
		return
	}
	d := &mrDialog{ticketID: ticketID, key: s.Key(), branch: t.Branch, targets: s.Targets}
	for _, r := range m.repos[ticketID] {
		d.repos = append(d.repos, filepath.Base(r.Path))
	}
	m.openDialog(d)
}

func (d *mrDialog) target() string { return d.targets[d.pick] }

func (d *mrDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "up", "k":
		d.pick = (d.pick + len(d.targets) - 1) % len(d.targets)
	case "down", "j":
		d.pick = (d.pick + 1) % len(d.targets)
	case "enter":
		m.closeDialog()
		return m.startStep(d.ticketID, d.key, d.target())
	}
	return nil
}

func (d *mrDialog) title() string {
	return "Open merge requests · " + strings.TrimPrefix(shortID(d.ticketID), "·")
}

func (d *mrDialog) render(width, height int, sym symbolSet) string {
	var b strings.Builder
	b.WriteString("  Target branch\n")
	for i, t := range d.targets {
		line := "    " + t
		if i == d.pick {
			line = accent.Render("  " + sym.cursor + " " + t)
		}
		if i == 0 {
			line += muted.Render("   default")
		}
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "\n  %s\n", muted.Render(fmt.Sprintf("Opens %d merge requests:", len(d.repos))))
	for _, name := range d.repos {
		fmt.Fprintf(&b, "    %-12s %s\n", truncate(name, 12), truncate(d.branch+" → "+d.target(), width-18))
	}
	b.WriteString("\n" + keyHints(sym, "enter", "open", "↑↓", "choose", "esc", "cancel"))
	return b.String()
}
