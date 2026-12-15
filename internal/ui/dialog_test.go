package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

// A dialog floats over the faded sidebar instead of replacing it.
func TestDialogOverlaysSidebar(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	m.width, m.height = 40, 20
	selectRow(t, m, StepRow, "fix")
	press(m, "x")
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Mark fix") || !strings.Contains(view, "Needs you") {
		t.Fatalf("view:\n%s", view)
	}
	if got := len(strings.Split(m.View().Content, "\n")); got != m.height {
		t.Fatalf("view has %d lines, want %d", got, m.height)
	}
}
