package ui

import (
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
