package ui

import (
	"context"
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/steps"
	"github.com/sadmachine/asanamux/internal/workflow"
)

type stepStartedMsg struct {
	ticketID string
	pane     string
	err      error
}

type pollMsg struct {
	drafts []string
	err    error
}

func (m *Model) stepRunner() steps.Runner {
	return steps.Runner{Cfg: m.deps.Cfg, Store: m.deps.Store, Tmux: m.deps.Tmux, Run: m.deps.Run, Git: m.deps.Git, Chats: m.starter()}
}

func (m *Model) stepView(ticketID, key string) (workflow.StepView, config.Step, bool) {
	t := m.ticket(ticketID)
	if t == nil {
		return workflow.StepView{}, config.Step{}, false
	}
	p := m.deps.profile(*t)
	for i, s := range m.views[ticketID].Steps {
		if s.Key == key && i < len(p.Steps) {
			return s, p.Steps[i], true
		}
	}
	return workflow.StepView{}, config.Step{}, false
}

// nextStep runs the step on row r when it is ready, else the ticket's first
// ready step.
func (m *Model) nextStep(r Row) tea.Cmd {
	ticketID := r.TicketID
	if r.Kind == StepRow {
		if sv, _, ok := m.stepView(ticketID, r.StepKey); ok {
			if sv.Type == config.StepMR {
				return m.runStep(ticketID, sv.Key)
			}
			if sv.CanRepeat {
				m.openDialog(&repeatDialog{ticketID, sv.Key, sv.FollowUp})
				return nil
			}
			if sv.FollowUp {
				m.status = "finish earlier steps before drafting a follow-up"
				return nil
			}
			if sv.Status == workflow.Available || sv.Status == workflow.Failed {
				return m.runStep(ticketID, r.StepKey)
			}
		}
	}
	for _, s := range m.views[ticketID].Steps {
		if s.Hidden || s.Status != workflow.Available && s.Status != workflow.Failed {
			continue
		}
		return m.runStep(ticketID, s.Key)
	}
	for _, s := range m.views[ticketID].Steps {
		if !s.Hidden && s.Blocked != "" {
			return m.runStep(ticketID, s.Key)
		}
	}
	m.status = "no step is ready"
	return nil
}

// runStep starts a step; chat steps are marked by hand and mr steps ask for
// a target first.
func (m *Model) runStep(ticketID, key string) tea.Cmd {
	sv, cfg, ok := m.stepView(ticketID, key)
	if !ok {
		return nil
	}
	switch cfg.Type {
	case config.StepChat:
		m.openFinishChatDialog(ticketID, key)
		return nil
	case config.StepReview:
		m.openReview(ticketID)
		return nil
	case config.StepMR:
		switch {
		case sv.Blocked != "":
			m.openMRBlocker(ticketID, sv.Blocked)
		case sv.Status == workflow.Running:
			m.openDialog(&mrBlocker{reason: "Already tracking this branch. Pushing more commits updates the open request."})
		case sv.Status == workflow.Skipped:
			m.openDialog(&mrBlocker{reason: "Step skipped. Use " + m.keys("mark") + " to clear the override."})
		case sv.Status == workflow.Done && !m.ticket(ticketID).Steps[key].Closed:
			m.openDialog(&mrBlocker{reason: "Step marked done. Check existing requests before clearing the override."})
		case len(m.repos[ticketID]) == 0:
			m.openDialog(&mrBlocker{reason: "No commits ahead of the base. Commit changes first."})
		default:
			m.openMRDialog(ticketID, cfg)
		}
		return nil
	}
	return m.startStep(ticketID, key, "", false)
}

func (m *Model) startStep(ticketID, key, target string, repeat bool) tea.Cmd {
	m.status = "starting " + key + "…"
	r := m.stepRunner()
	start := r.Start
	if repeat {
		start = r.Repeat
	}
	return func() tea.Msg {
		pane, err := start(context.Background(), ticketID, key, target)
		return stepStartedMsg{ticketID, pane, err}
	}
}

func (m *Model) stepStarted(msg stepStartedMsg) tea.Cmd {
	if m.fail(msg.err) {
		return m.refresh()
	}
	m.status = ""
	if msg.pane != "" {
		m.panes[msg.pane] = paneAlive
		m.startedPane(msg.ticketID, msg.pane)
	}
	return m.refresh()
}

// showStep opens failed MR diagnostics, shows a running command's pane, else the step's newest chat,
// or falls back to the summary. It never starts a step: that is the next
// action's job.
func (m *Model) showStep(r Row) (tea.Cmd, bool) {
	sv, cfg, ok := m.stepView(r.TicketID, r.StepKey)
	if !ok {
		return nil, false
	}
	t := m.ticket(r.TicketID)
	if cfg.Type == config.StepMR && sv.Status == workflow.Failed {
		m.openMRFailure(t, cfg)
		return nil, true
	}
	if p := t.Steps[r.StepKey].Pane; p != "" && m.alive(p) || p != "" && m.panes[p].Dead {
		m.showFocused(p)
		return nil, true
	}
	for i := len(t.Chats) - 1; i >= 0; i-- {
		if t.Chats[i].Kind == r.StepKey {
			return m.show(Row{Kind: ChatRow, TicketID: r.TicketID, ChatID: t.Chats[i].ID}), true
		}
	}
	return nil, false
}

// pollSteps finishes running steps and starts auto steps in the background.
// While a poll runs it starts none, so an auto step never starts twice.
func (m *Model) pollSteps(slow bool) tea.Cmd {
	slow = slow || m.pollAgents
	if m.polling {
		m.pollAgents = slow
		return nil
	}
	var ids []string
	for _, t := range m.st.Tickets {
		if t.Archived {
			continue
		}
		p := m.deps.profile(t)
		need := false
		for _, s := range p.Steps {
			cur := t.Steps[s.Key()]
			if s.Auto || cur.Status == state.StatusRunning || slow && cur.Closed {
				need = true
				break
			}
		}
		if need {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	m.polling, m.pollAgents = true, false
	r, panes, repos := m.stepRunner(), maps.Clone(m.panes), maps.Clone(m.repos)
	r.PRs = m.prs
	return func() tea.Msg {
		var msg pollMsg
		for _, id := range ids {
			saved, err := r.Poll(context.Background(), id, panes, repos[id], slow)
			if saved {
				msg.drafts = append(msg.drafts, id)
			}
			if err != nil {
				msg.err = err
			}
		}
		return msg
	}
}

func (m *Model) setStepStatus(ticketID, key, status string) bool {
	var seen *state.Feedback
	if t := m.ticket(ticketID); t != nil {
		seen = t.Feedback
	}
	st, err := m.deps.Store.Update(func(s *state.State) error {
		t := s.Ticket(ticketID)
		if t == nil {
			return nil
		}
		t.AcknowledgeReply(seen)
		if status == "" {
			delete(t.Steps, key)
			return nil
		}
		if t.Steps == nil {
			t.Steps = map[string]state.StepState{}
		}
		step := state.StepState{Status: status}
		if sv, _, ok := m.stepView(ticketID, key); ok && sv.Type == config.StepDraft && status == state.StatusDone {
			step.Tips = gitfacts.Tips(m.repos[ticketID])
		}
		t.Steps[key] = step
		return nil
	})
	if m.fail(err) {
		return false
	}
	m.st = st
	m.evaluate()
	return true
}

func (m *Model) dismissDraft(ticketID string) {
	st, err := m.deps.Store.Update(func(s *state.State) error {
		if t := s.Ticket(ticketID); t != nil {
			t.Draft = false
		}
		return nil
	})
	if !m.fail(err) {
		m.st = st
		m.evaluate()
	}
}

type finishChatDialog struct{ ticketID, key, next string }

func (m *Model) openFinishChatDialog(ticketID, key string) {
	t := *m.ticket(ticketID)
	if !slices.ContainsFunc(t.Chats, func(c state.Chat) bool { return c.Kind == key }) {
		m.status = key + ": start a chat with c, then mark it done with x"
		return
	}
	// Preview completion without changing the ticket until the user confirms.
	steps := t.Steps
	t.Steps = make(map[string]state.StepState, len(steps)+1)
	maps.Copy(t.Steps, steps)
	t.Steps[key] = state.StepState{Status: state.StatusDone}
	d := &finishChatDialog{ticketID: ticketID, key: key}
	view := m.ticketView(t)
	for _, step := range view.Steps {
		if step.Key == view.Stage && !step.Hidden && step.Status == workflow.Available && step.Type != config.StepChat {
			d.next = step.Key
			break
		}
	}
	m.openDialog(d)
}

func (d *finishChatDialog) title() string { return "Finish " + d.key }

func (d *finishChatDialog) render(width, height int, sym symbolSet) string {
	question := "Mark " + d.key + " done"
	if d.next != "" {
		question += " and start " + d.next
	}
	return question + "?\n\n" + keyHints(sym, "enter", "yes", "esc", "cancel")
}

func (d *finishChatDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "n":
		m.closeDialog()
	case "y", "enter":
		m.closeDialog()
		if !m.setStepStatus(d.ticketID, d.key, state.StatusDone) || d.next == "" {
			return nil
		}
		// A refresh while the dialog was open may have changed what is ready.
		if s, _, ok := m.stepView(d.ticketID, d.next); ok && !s.Hidden && s.Status == workflow.Available {
			return m.runStep(d.ticketID, d.next)
		}
	}
	return nil
}

// markDialog marks a step done or skipped, or clears its stored status.
type markDialog struct{ ticketID, key, status string }

func (d *markDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	status, ok := map[string]string{"d": state.StatusDone, "s": state.StatusSkipped, "c": ""}[msg.String()]
	if ok || msg.String() == "esc" {
		m.closeDialog()
	}
	if ok {
		m.setStepStatus(d.ticketID, d.key, status)
	}
	return nil
}

func (d *markDialog) title() string { return "Mark " + d.key }

func (d *markDialog) render(width, height int, sym symbolSet) string {
	now := "Now " + d.status + "."
	return muted.Render(now) + "\n\n" + keyHints(sym, "d", "done", "s", "skip", "c", "let asanamux decide", "esc", "cancel")
}

type repeatDialog struct {
	ticketID, key string
	followUp      bool
}

func (d *repeatDialog) title() string { return "Repeat " + d.key }
func (d *repeatDialog) render(width, height int, sym symbolSet) string {
	if d.followUp {
		return "New commits since the last comment. Draft a follow-up?\n\n" + keyHints(sym, "enter", "draft", "s", "skip this time", "esc", "cancel")
	}
	return "Run " + d.key + " again? Later steps keep their progress.\n\n" + keyHints(sym, "enter", "run again", "esc", "cancel")
}
func (d *repeatDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "s":
		if d.followUp {
			m.closeDialog()
			if sv, _, ok := m.stepView(d.ticketID, d.key); ok && sv.FollowUp {
				m.setStepStatus(d.ticketID, d.key, state.StatusDone)
			}
		}
	case "esc", "n":
		m.closeDialog()
	case "enter", "y":
		m.closeDialog()
		if sv, _, ok := m.stepView(d.ticketID, d.key); ok && sv.CanRepeat {
			return m.startStep(d.ticketID, d.key, "", true)
		}
	}
	return nil
}
