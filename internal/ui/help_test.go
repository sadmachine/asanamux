package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

// The footer names the keys the config binds, not the defaults.
func TestFooterUsesConfiguredKeys(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.width = 60
	m.deps.Cfg.Keys["chat"] = []string{"C"}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "C chat") || !strings.Contains(view, "? keys") {
		t.Fatalf("view:\n%s", view)
	}
}

// The help key lists every action with its configured keys; any key closes it.
func TestHelpListsEveryAction(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.width, m.height = 80, 30
	m.deps.Cfg.Keys["archive"] = []string{"A", "z"}
	press(m, "?")
	view := ansi.Strip(m.View().Content)
	for _, a := range actions {
		if !strings.Contains(view, a.help) {
			t.Fatalf("missing %q in\n%s", a.help, view)
		}
	}
	if !strings.Contains(view, "A/z") {
		t.Fatalf("archive keys missing:\n%s", view)
	}
	press(m, "j")
	if m.dialog != nil {
		t.Fatal("help stayed open")
	}
}

// A narrow sidebar drops hints from the end, never the help key.
func TestFooterFitsWidth(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.width = 36
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	foot := lines[len(lines)-1]
	if !strings.HasPrefix(foot, " enter show  c chat") || !strings.HasSuffix(foot, "? keys") || len(foot) > m.width {
		t.Fatalf("footer %q", foot)
	}
}

// With help unbound, the footer ends at its last hint.
func TestFooterWithoutHelpKey(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.deps.Cfg.Keys["help"] = nil
	m.width = 80
	if foot := m.footer(rowFooter); strings.HasSuffix(foot, " ") || strings.Contains(foot, "keys") {
		t.Fatalf("footer %q", foot)
	}
}
