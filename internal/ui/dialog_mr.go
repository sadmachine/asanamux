package ui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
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
	step := t.Steps[s.Key()]
	if i := slices.Index(s.Targets, step.MRTarget); i >= 0 {
		d.pick = i
	}
	for _, r := range m.repos[ticketID] {
		if step.Links[r.Rel] != "" {
			continue
		}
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
	fmt.Fprintf(&b, "\n  %s\n", muted.Render("Opens "+workflow.Count(len(d.repos), "merge request")+":"))
	for _, name := range d.repos {
		fmt.Fprintf(&b, "    %-12s %s\n", truncate(name, 12), truncate(d.branch+" → "+d.target(), width-18))
	}
	b.WriteString("\n" + keyHints(sym, "enter", "open", "↑↓", "choose", "esc", "cancel"))
	return b.String()
}

// mrFailure keeps the failed attempt visible while the sidebar refreshes.
type mrFailure struct {
	m                   *Model
	ticketID, key, body string
	offset              int
}

func (m *Model) openMRFailure(t *state.Ticket, cfg config.Step) {
	step := t.Steps[cfg.Key()]
	branch := t.Branch
	if step.MRTarget != "" {
		branch += " → " + step.MRTarget
	}
	output := step.MROutput
	if output == "" {
		output = step.Detail + "\n\nOnly the summary was saved. Check for an existing MR before retrying to capture more output."
	}
	body := bold.Render(branch) + "\n" + accent.Render(mrAdvice(output))
	if len(step.Links) > 0 {
		body += "\nRetry skips " + workflow.Count(len(step.Links), "linked repo") + "."
	}
	m.openDialog(&mrFailure{m: m, ticketID: t.ID, key: cfg.Key(), body: body + "\n\n" + output})
}

func mrAdvice(output string) string {
	msg := strings.ToLower(output)
	switch {
	case strings.Contains(msg, "automatic recovery stopped"):
		return "Review the recovery error below. Resolve it before retrying."
	case strings.Contains(msg, "non-fast-forward"), strings.Contains(msg, "fetch first"):
		return "Fetch the remote branch and reconcile divergent commits before pushing again."
	case strings.Contains(msg, "403 forbidden"), strings.Contains(msg, "401 unauthorized"), strings.Contains(msg, "permission denied"), strings.Contains(msg, "authentication failed"):
		return "Check Git and provider authentication, token scopes, and project push and MR permissions."
	case strings.Contains(msg, "merge request") && (strings.Contains(msg, "already exists") || strings.Contains(msg, "already an open merge request")):
		return "Check the existing MR and its target. Configure create to print its URL on the last line of stdout."
	case strings.Contains(msg, "no merge request URL"):
		return "Check whether the MR opened. The create command must print its URL on the last line of stdout."
	case strings.Contains(msg, "executable file not found"):
		return "Check the create executable and PATH in the tmux session."
	default:
		return "Check the remote branch and any existing MR. Verify the target and fix the reported error before retrying."
	}
}

func (d *mrFailure) title() string { return "Merge request failed · " + d.ticketID }

func (d *mrFailure) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "up", "k":
		d.offset--
	case "down", "j":
		d.offset++
	case "home":
		d.offset = 0
	case "end":
		d.offset = len(d.body)
	default:
		if m.action(msg.String()) == "next" {
			m.closeDialog()
			return m.runStep(d.ticketID, d.key)
		}
	}
	return nil
}

func (d *mrFailure) render(width, height int, sym symbolSet) string {
	style := lipgloss.NewStyle().Width(width)
	lines := strings.Split(style.Render(d.body), "\n")
	footer := style.Render(keyHints(sym, "↑↓", "scroll", "end", "last line", d.m.firstKey("next"), "choose target", "esc", "close"))
	room := max(1, d.m.height-3-lipgloss.Height(footer))
	d.offset = max(0, min(d.offset, len(lines)-room))
	return strings.Join(lines[d.offset:min(len(lines), d.offset+room)], "\n") + "\n\n" + footer
}
