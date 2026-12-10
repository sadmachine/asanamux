package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

func TestMRDialogDefaultFirst(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "p", Branch: "fix/42",
		Steps: map[string]state.StepState{"fix": {Status: "done"}}})
	m.width, m.height = 100, 30
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{{Type: "chat", Name: "fix"},
		{Type: "mr", Targets: []string{"next", "release", "testing", "dev"}, Create: []string{"glab"}}}}}
	m.repos = map[string][]gitfacts.Repo{"42": {{Path: "/w/site", Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}}},
		{Path: "/w/site/vendor/imarc/cpa-tech", Rel: "vendor/imarc/cpa-tech", Commits: []gitfacts.Commit{{SHA: "b"}}}}}
	m.evaluate()
	selectRow(t, m, StepRow, "mr")
	press(m, "enter")
	d, ok := m.dialog.(*mrDialog)
	if !ok {
		t.Fatalf("dialog %T, status %q", m.dialog, m.status)
	}
	view := m.View().Content
	for _, want := range []string{"▶ next", "default", "Opens 2 merge requests", "cpa-tech", "fix/42 → next"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	press(m, "down")
	if d.target() != "release" || !strings.Contains(m.View().Content, "fix/42 → release") {
		t.Fatal("down did not pick release")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || m.dialog != nil {
		t.Fatal("enter did not start the step")
	}
}
