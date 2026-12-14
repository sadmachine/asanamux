package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
)

func summaryOf(t *testing.T, width int) string {
	t.Helper()
	m, _, _ := reviewModel(t)
	s := NewSummary(m.deps, "42")
	s.m.apply(snapshotMsg{state: m.st, repos: map[string][]gitfacts.Repo{"42": m.repos["42"]}})
	s.Update(tea.WindowSizeMsg{Width: width, Height: 50})
	return ansi.Strip(s.View().Content)
}

// The summary card shows the steps, what comes next, and the ticket's
// repos, commits, chats, and merge requests, within the pane.
func TestSummaryCard(t *testing.T) {
	for _, width := range []int{160, 80} {
		view := summaryOf(t, width)
		for _, want := range []string{"fix", "review", "Next", "Repos", "Commits", "0/2 reviewed", "one", "Chats", "Merge requests", "Ticket"} {
			if !strings.Contains(view, want) {
				t.Fatalf("width %d: missing %q in\n%s", width, want, view)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("width %d: line %q is %d cells", width, line, lipgloss.Width(line))
			}
		}
	}
}

// With no ticket, the summary welcomes the user with a setup check.
func TestSummaryWelcome(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft)
	s := NewSummary(m.deps, "")
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	s.Update(s.Init()())
	view := ansi.Strip(s.View().Content)
	for _, want := range []string{"Welcome to asanamux", "Setup check", "tmux", "Moving around", "M-s"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
}
