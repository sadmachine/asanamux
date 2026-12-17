package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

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
	press(m, "n")
	d, ok := m.dialog.(*mrDialog)
	if !ok {
		t.Fatalf("dialog %T, status %q", m.dialog, m.status)
	}
	view := m.View().Content
	for _, want := range []string{"> next", "default", "Opens 2 merge requests", "cpa-tech", "fix/42 → next"} {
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

func TestMRFailureDetails(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	step := state.StepState{Status: "failed", Detail: "vendor/x: To gitlab", MRTarget: "release",
		MROutput: "vendor/x · exit 1\nTo gitlab\n" + strings.Repeat("progress\n", 15) + "non-fast-forward",
		Links:    map[string]string{".": "https://gitlab/site/1"}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "p", Branch: "fix/42", Steps: map[string]state.StepState{"mr": step}})
	m.width, m.height = 80, 14
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{{Type: "mr", Targets: []string{"next", "release"}}}}}
	m.repos = map[string][]gitfacts.Repo{"42": {{Path: "/w/site", Rel: "."}, {Path: "/w/site/vendor/x", Rel: "vendor/x", Commits: []gitfacts.Commit{{SHA: "b"}}}}}
	m.evaluate()
	selectRow(t, m, StepRow, "mr")
	press(m, "enter")
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"fix/42 → release", "Fetch the remote branch", "vendor/x · exit 1", "choose target"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	for range 30 {
		press(m, "down")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "non-fast-forward") {
		t.Fatal(view)
	}
	press(m, "n")
	d, ok := m.dialog.(*mrDialog)
	if !ok || d.target() != "release" || len(d.repos) != 1 || d.repos[0] != "x" {
		t.Fatalf("%+v", m.dialog)
	}
	press(m, "esc")
	m.ticket("42").Steps["mr"] = state.StepState{Status: "failed", Detail: step.Detail}
	m.evaluate()
	press(m, "enter")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, step.Detail) || !strings.Contains(view, "Only the summary") {
		t.Fatal(view)
	}
}

func TestClosedMRShowsFollowupTarget(t *testing.T) {
	m, _ := stepModel(t, map[string]state.StepState{"mr": {Status: "done", Closed: true, Links: map[string]string{".": "old"}}})
	m.deps.Cfg.Profiles[0].Steps = []config.Step{{Type: "mr", Targets: []string{"next"}}}
	m.repos["42"] = []gitfacts.Repo{{Path: "/w/site", Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}}}}
	m.evaluate()
	selectRow(t, m, StepRow, "mr")
	press(m, "n")
	d, ok := m.dialog.(*mrDialog)
	if !ok || !d.followup || len(d.repos) != 1 {
		t.Fatalf("no follow-up dialog: %#v", m.dialog)
	}
}
