package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cleanup"
)

func cleanupModel(t *testing.T) *Model {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft)
	m.width, m.height = 100, 30
	m.Update(cleanupFoundMsg{cands: []cleanup.Candidate{
		{TicketID: "3098", Title: "Event filters", Worktree: "/w/a"},
		{TicketID: "3087", Title: "CE tracker", Worktree: "/w/b"},
	}})
	return m
}

func TestCleanupDialogAllSelected(t *testing.T) {
	m := cleanupModel(t)
	d, ok := m.dialog.(*cleanupDialog)
	if !ok {
		t.Fatalf("dialog %T", m.dialog)
	}
	if got := d.selected(); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Remove merged worktrees", "x 3098 Event filters", "Branches are kept."} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	press(m, "space")
	if got := d.selected(); len(got) != 1 || got[0].TicketID != "3087" {
		t.Fatalf("%+v", got)
	}
}

func TestToggleAll(t *testing.T) {
	m := cleanupModel(t)
	d := m.dialog.(*cleanupDialog)
	press(m, "a")
	if len(d.selected()) != 0 {
		t.Fatal("a did not clear all")
	}
	press(m, "a")
	if len(d.selected()) != 2 {
		t.Fatal("a did not select all")
	}
}

func TestCleanupEscPostpones(t *testing.T) {
	m := cleanupModel(t)
	press(m, "esc")
	if m.dialog != nil {
		t.Fatal("dialog still open")
	}
}

func TestCleanupNotShownOverOtherDialog(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft)
	m.dialog = &noteDialog{}
	m.Update(cleanupFoundMsg{cands: []cleanup.Candidate{{TicketID: "1"}}})
	if _, ok := m.dialog.(*noteDialog); !ok {
		t.Fatal("cleanup replaced an open dialog")
	}
}
