package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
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

// A reply waiting on the ticket names the ticket key once, not again as a
// standing hint.
func TestSummaryNextHintsOnce(t *testing.T) {
	m, _, _ := reviewModel(t)
	m.st.Ticket("42").Feedback = &state.Feedback{Reply: "Victoria Andersen"}
	s := NewSummary(m.deps, "42")
	s.m.apply(snapshotMsg{state: m.st, repos: map[string][]gitfacts.Repo{"42": m.repos["42"]}})
	s.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	view := ansi.Strip(s.View().Content)
	if !strings.Contains(view, "Reply from Victoria Andersen") || strings.Count(view, "open the ticket") != 1 {
		t.Fatalf("want one ticket hint in\n%s", view)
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

// A ticket with uncommitted changes says so in the Repos card, even before
// it has commits.
func TestSummaryShowsUncommitted(t *testing.T) {
	m, _, _ := reviewModel(t)
	s := NewSummary(m.deps, "42")
	s.m.apply(snapshotMsg{state: m.st, dirty: map[string]bool{"42": true}})
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	view := ansi.Strip(s.View().Content)
	if !strings.Contains(view, "Repos") || !strings.Contains(view, "uncommitted changes") {
		t.Fatalf("want uncommitted changes in\n%s", view)
	}
}
