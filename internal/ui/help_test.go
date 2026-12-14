package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

// The status line names the keys the config binds, not the defaults.
func TestStatusLineUsesConfiguredKeys(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.deps.Cfg.Keys["chat"] = []string{"C"}
	if right := m.statusRight(); !strings.Contains(right, "]C#[default] #[dim]new chat") || !strings.Contains(right, "keys") {
		t.Fatalf("status right %q", right)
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

// A commit row switches the status line to review keys.
func TestStatusLineFollowsRow(t *testing.T) {
	m, _, _ := reviewModel(t)
	selectRow(t, m, CommitRow, "aaaaaaa1")
	if left, right := m.statusLeft(), m.statusRight(); !strings.Contains(left, "REVIEW") || !strings.Contains(right, "reviewed") {
		t.Fatalf("status %q / %q", left, right)
	}
}

// With help unbound, the status line leaves it out.
func TestStatusLineWithoutHelpKey(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.deps.Cfg.Keys["help"] = nil
	if right := m.statusRight(); strings.Contains(right, "keys") {
		t.Fatalf("status right %q", right)
	}
}

// Ticket text reaches tmux escaped, so a title cannot run a command or a
// time format.
func TestStatusLineEscapesTicketText(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "#(touch /tmp/x) 100%", Profile: "default"})
	selectRow(t, m, TicketRow, "42")
	if left := m.statusLeft(); !strings.Contains(left, "##(touch /tmp/x) 100%%") {
		t.Fatalf("status left %q", left)
	}
}

// The sidebar sets up the session's look once, then sets only what changed.
func TestChromeSetsOnlyChanges(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"}, state.Ticket{ID: "43", Title: "u", Profile: "default"})
	press(m, "j")
	press(m, "j")
	sets := ft.called("tmux set-option")
	if len(sets) < 2 || !strings.Contains(sets[0], "pane-border-status top") || !strings.Contains(sets[0], "status-left") {
		t.Fatalf("sets: %q", sets)
	}
	if len(ft.called("tmux bind-key -n M-s")) != 1 {
		t.Fatalf("focus key bound %d times", len(ft.called("tmux bind-key")))
	}
	before := len(ft.called("tmux set-option"))
	m.Update(spinMsg{})
	if after := len(ft.called("tmux set-option")); after != before {
		t.Fatalf("an animation frame set tmux options: %q", ft.called("tmux set-option")[before:])
	}
}
