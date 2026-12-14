package ui

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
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

func TestNextWithChatStepOnlySaysSo(t *testing.T) {
	m, _ := stepModel(t, nil)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if cmd != nil || !strings.Contains(m.status, "fix") {
		t.Fatalf("status %q", m.status)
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
	if got := ft.called("tmux swap-pane"); len(got) != 1 || got[0] != "tmux swap-pane -d -s %9 -t %2" {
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
