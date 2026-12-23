package ui

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
)

func stepModel(t *testing.T, steps map[string]state.StepState) (*Model, *fakeTmux) {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "p", Repo: t.TempDir(), Steps: steps})
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{
		{Type: "chat", Name: "fix"}, {Type: "command", Name: "lint", Run: []string{"lint"}}}}}
	m.evaluate()
	selectRow(t, m, TicketRow, "42")
	return m, ft
}

func TestNextStartsFirstAvailable(t *testing.T) {
	m, ft := stepModel(t, map[string]state.StepState{"fix": {Status: "done"}})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if cmd == nil {
		t.Fatal("no start command")
	}
	m.Update(cmd())
	if got := ft.called("tmux respawn-pane"); len(got) != 1 || !strings.HasSuffix(got[0], " lint") {
		t.Fatalf("%v", got)
	}
	s, _ := m.deps.Store.Load()
	if s.Ticket("42").Steps["lint"].Status != "running" {
		t.Fatal("lint not running")
	}
	if m.shown == "%2" {
		t.Fatal("step pane not shown")
	}
}

func TestNextWithoutChatSuggestsStartingOne(t *testing.T) {
	m, _ := stepModel(t, nil)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if cmd != nil || !strings.Contains(m.status, "fix") {
		t.Fatalf("status %q", m.status)
	}
}

func devPushModel(t *testing.T) (*Model, *fakeTmux, *cmdrun.Fake) {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, run := newTestModel(t, ft, state.Ticket{
		ID: "42", Profile: "p", Reviewed: []string{"a"},
		Steps: map[string]state.StepState{"review": {Status: "done"}},
		Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}},
	})
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{
		{Type: "chat", Name: "fix"}, {Type: "review"},
		{Type: "agent", Name: "dev push", Prompt: "/fuse-dev-push"},
	}}}
	m.repos["42"] = []gitfacts.Repo{{Commits: []gitfacts.Commit{{SHA: "a"}}}}
	m.evaluate()
	selectRow(t, m, StepRow, "dev push")
	press(m, "n")
	if m.dialog == nil || !strings.Contains(m.dialog.render(80, m.height-2, m.sym), "Mark fix done and start dev push?") {
		t.Fatalf("missing confirmation: %v", m.dialog)
	}
	return m, ft, run
}

func TestConfirmFixStartsDevPushInFixChat(t *testing.T) {
	m, ft, run := devPushModel(t)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("no start command")
	}
	m.Update(cmd())
	s, _ := m.deps.Store.Load()
	steps := s.Ticket("42").Steps
	if steps["fix"].Status != "done" || steps["dev push"].Status != "running" {
		t.Fatalf("steps %v, status %q", steps, m.status)
	}
	var load cmdrun.Cmd
	for _, c := range run.Recorded() {
		if len(c.Argv) > 1 && c.Argv[1] == "load-buffer" {
			load = c
		}
	}
	if got, pastes := cmdrun.StdinText(load), ft.pastes(); got != "/fuse-dev-push" || len(pastes) != 1 || !strings.Contains(pastes[0], "-t %9 ") {
		t.Fatalf("prompt %q, calls %v", got, ft.calls)
	}
}

func TestCancelFixLeavesStepsUnchanged(t *testing.T) {
	m, ft, _ := devPushModel(t)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	s, _ := m.deps.Store.Load()
	if m.dialog != nil || cmd != nil || len(ft.pastes()) != 0 {
		t.Fatal("cancel did not close cleanly")
	}
	for _, ticket := range []*state.Ticket{m.ticket("42"), s.Ticket("42")} {
		if len(ticket.Steps) != 1 || ticket.Steps["review"].Status != "done" {
			t.Fatalf("cancel changed steps: %v", ticket.Steps)
		}
	}
}

func TestConfirmFixRechecksReviewBeforeDevPush(t *testing.T) {
	m, _, _ := devPushModel(t)
	// A new commit arrives while the confirmation is open.
	m.repos["42"][0].Commits = append(m.repos["42"][0].Commits, gitfacts.Commit{SHA: "b"})
	m.evaluate()
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if cmd != nil || m.views["42"].Stage != "review" || m.ticket("42").Steps["dev push"].Status != "" {
		t.Fatalf("expected review to block dev push: %v", m.views["42"])
	}
}

func TestMarkDoneAndSkip(t *testing.T) {
	m, _ := stepModel(t, nil)
	selectRow(t, m, StepRow, "fix")
	press(m, "x")
	press(m, "d")
	s, _ := m.deps.Store.Load()
	if s.Ticket("42").Steps["fix"].Status != "done" {
		t.Fatal("not done")
	}
	selectRow(t, m, StepRow, "lint")
	press(m, "x")
	press(m, "s")
	s, _ = m.deps.Store.Load()
	if s.Ticket("42").Steps["lint"].Status != "skipped" {
		t.Fatal("not skipped")
	}
	m.expanded["42"] = true // done tickets start collapsed
	m.rebuild()
	selectRow(t, m, StepRow, "lint")
	press(m, "x")
	press(m, "c")
	s, _ = m.deps.Store.Load()
	if _, ok := s.Ticket("42").Steps["lint"]; ok {
		t.Fatal("not cleared")
	}
}

func TestMarkAcknowledgesReply(t *testing.T) {
	m, _ := stepModel(t, nil)
	_, _ = m.deps.Store.Update(func(s *state.State) error {
		s.Ticket("42").Feedback = &state.Feedback{CommentID: "c1", Reply: "Victoria"}
		return nil
	})
	m.st, _ = m.deps.Store.Load()
	m.evaluate()
	selectRow(t, m, StepRow, "fix")
	press(m, "x")
	press(m, "d")
	if s, _ := m.deps.Store.Load(); s.Ticket("42").Feedback != nil {
		t.Fatalf("reply not acknowledged: %+v", s.Ticket("42").Feedback)
	}
}

func TestDismissDraft(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Draft: true})
	selectRow(t, m, TicketRow, "42")
	press(m, "d")
	s, _ := m.deps.Store.Load()
	if s.Ticket("42").Draft {
		t.Fatal("draft badge not dismissed")
	}
}

func chatStepModel(t *testing.T, chats ...state.Chat) (*Model, *fakeTmux) {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%8": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "p", Repo: t.TempDir(), Chats: chats})
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{{Type: "chat", Name: "fix"}}}}
	m.evaluate()
	return m, ft
}

func TestEnterOnStepOpensNewestChat(t *testing.T) {
	m, ft := chatStepModel(t, state.Chat{ID: "c1", Kind: "fix", Pane: "%8"}, state.Chat{ID: "c2", Kind: "fix", Pane: "%9"})
	selectRow(t, m, StepRow, "fix")
	press(m, "enter")
	if got := ft.called("tmux swap-pane"); len(got) != 1 || !strings.HasPrefix(got[0], "tmux swap-pane -d -s %9 -t %2 ;") {
		t.Fatalf("%v", got)
	}
}

func TestStepsRenderAsChecklistWithChatsNested(t *testing.T) {
	m, _ := chatStepModel(t, state.Chat{ID: "c1", Kind: "fix", Provider: "claude", Pane: "%8"}, state.Chat{ID: "c2", Kind: "explore", Provider: "codex", Pane: "%9"})
	m.width = 60
	view := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, "")
	for _, want := range []string{"> fix", "? claude running", "chats", "? explore · codex"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in view:\n%s", want, view)
		}
	}
	if strings.Contains(view, "fix · claude") {
		t.Fatalf("nested chat repeats its kind:\n%s", view)
	}
}

// Enter on a ready step shows it without running it; n on that row runs it.
func TestEnterShowsReadyStepAndNRunsIt(t *testing.T) {
	m, ft := stepModel(t, map[string]state.StepState{"fix": {Status: "done"}})
	selectRow(t, m, StepRow, "lint")
	press(m, "enter")
	runs := func() (n int) {
		for _, c := range ft.called("tmux respawn-pane") {
			if strings.HasSuffix(c, " lint") {
				n++
			}
		}
		return n
	}
	if runs() != 0 {
		t.Fatal("enter ran the step")
	}
	pressRun(m, "n")
	if runs() != 1 {
		t.Fatalf("n did not run lint: %v", ft.called("tmux respawn-pane"))
	}
}

func TestBlockedMRSelectedBeforeOtherReadySteps(t *testing.T) {
	m, _ := stepModel(t, nil)
	p := &m.deps.Cfg.Profiles[0]
	p.Steps = append(p.Steps, config.Step{Type: "mr", Targets: []string{"main"}})
	m.repos["42"] = []gitfacts.Repo{{Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}}, Unpushed: []string{"a"}}}
	for _, reviewed := range []bool{false, true} {
		if reviewed {
			m.ticket("42").Reviewed = []string{"a"}
		}
		m.evaluate()
		selectRow(t, m, StepRow, "mr")
		press(m, "n")
		if m.dialog == nil {
			t.Fatal("no blocker dialog")
		}
		body := m.dialog.render(80, 20, m.sym)
		if !strings.Contains(body, "1 unpushed commit") || strings.Contains(body, "Push") != reviewed {
			t.Fatal(body)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
		if (cmd != nil) != reviewed {
			t.Fatalf("push authorized with reviewed=%v", reviewed)
		}
		if !reviewed {
			press(m, "esc")
		}
	}
}

func TestRepeatStepKeepsLaterProgress(t *testing.T) {
	m, ft := stepModel(t, map[string]state.StepState{"fix": {Status: "done"}, "lint": {Status: "done"}, "mr": {Status: "running", Links: map[string]string{".": "url"}}})
	selectRow(t, m, StepRow, "lint")
	press(m, "n")
	if _, ok := m.dialog.(*repeatDialog); !ok {
		t.Fatalf("dialog %T", m.dialog)
	}
	press(m, "esc")
	if len(ft.called("tmux respawn-pane")) != 0 {
		t.Fatal("cancel ran command")
	}
	press(m, "n")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("no repeat")
	}
	m.Update(cmd())
	st, _ := m.deps.Store.Load()
	got := st.Ticket("42").Steps
	if got["lint"].Status != "running" || got["mr"].Links["."] != "url" {
		t.Fatal(got)
	}
}

func TestOptionalCommentFollowsBranchWithoutBlockingMR(t *testing.T) {
	m, _ := stepModel(t, map[string]state.StepState{"comment": {Status: "done", Tips: map[string]string{".": "a"}}})
	m.deps.Cfg.Profiles[0].Steps = []config.Step{{Type: "draft", Name: "comment"}, {Type: "mr", Targets: []string{"main"}}}
	change := func(sha string) {
		m.repos["42"] = []gitfacts.Repo{{Rel: ".", Commits: []gitfacts.Commit{{SHA: sha}}}}
		m.evaluate()
		selectRow(t, m, StepRow, "comment")
	}
	change("a")
	if m.views["42"].Steps[0].FollowUp {
		t.Fatal("unchanged branch")
	}
	change("b")
	v := m.views["42"]
	glyph, _, _ := m.stepLook(m.ticket("42"), v.Steps[0])
	if !strings.Contains(glyph, "?") || v.Stage != "mr" || !v.Steps[0].CanRepeat {
		t.Fatal(v, glyph)
	}
	press(m, "n")
	press(m, "s")
	if m.views["42"].Steps[0].FollowUp || m.dialog != nil {
		t.Fatal("skip did not dismiss suggestion")
	}
	change("c")
	if !m.views["42"].Steps[0].FollowUp {
		t.Fatal("skip suppressed future changes")
	}
	press(m, "n")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("follow-up did not start")
	}
}
