package ui

import (
	"github.com/charmbracelet/x/ansi"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

func TestBuildRowsCommitsUnderOpenReview(t *testing.T) {
	repos := map[string][]gitfacts.Repo{"1": {{Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}, {SHA: "b"}}}}}
	open := workflow.View{Group: workflow.NeedsYou, Steps: []workflow.StepView{{Key: "fix"}, {Key: "review", Type: "review", Status: workflow.Available}, {Key: "mr"}}}
	if got := describe(buildRows([]state.Ticket{{ID: "1"}}, map[string]workflow.View{"1": open}, nil, repos, "1", false)); got != "#Needs you T1 Sfix Sreview Ra Rb Smr" {
		t.Fatal(got)
	}
	open.Steps[1].Status = workflow.Done
	if got := describe(buildRows([]state.Ticket{{ID: "1"}}, map[string]workflow.View{"1": open}, nil, repos, "1", false)); got != "#Needs you T1 Sfix Sreview Smr" {
		t.Fatal(got)
	}
}

// reviewModel has ticket 42 with two commits in its worktree and a fix chat
// in pane %9.
func reviewModel(t *testing.T) (*Model, *fakeTmux, *cmdrun.Fake) {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	wt := t.TempDir()
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Branch: "fix/42", Worktree: wt,
		Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9", Dir: wt}}})
	m.repos = map[string][]gitfacts.Repo{"42": {{Path: wt, Rel: ".", Commits: []gitfacts.Commit{{SHA: "aaaaaaa1", Subject: "one"}, {SHA: "bbbbbbb2", Subject: "two"}}}}}
	m.evaluate()
	return m, ft, run
}

func TestEnterCommitOpensHunkThenReloads(t *testing.T) {
	m, ft, _ := reviewModel(t)
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	started := ft.called("tmux respawn-pane")
	if len(started) != 1 || !strings.HasSuffix(started[0], "hunk show aaaaaaa1") {
		t.Fatalf("%v", started)
	}
	press(m, "]")
	if m.rows[m.cursor].SHA != "bbbbbbb2" {
		t.Fatal("] did not move to the next commit")
	}
	reload := ft.called("hunk session reload")
	if len(reload) != 1 || reload[0] != "hunk session reload h"+m.shown+" -- show bbbbbbb2" || len(ft.called("tmux respawn-pane")) != 1 {
		t.Fatalf("reload %v", reload)
	}
}

// enter focuses the Hunk window; ] moves on from the sidebar, keeping focus.
func TestEnterCommitFocusesHunk(t *testing.T) {
	m, ft, _ := reviewModel(t)
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	press(m, "]")
	if got := ft.called("tmux select-pane"); len(got) != 1 || got[0] != "tmux select-pane -t "+m.shown {
		t.Fatalf("%v", got)
	}
}

// After a sidebar restart, the Hunk window left open on the repo is reused,
// not joined by a second one.
func TestEnterCommitReusesHunkAfterRestart(t *testing.T) {
	m, ft, _ := reviewModel(t)
	ft.panes["%5"] = true
	ft.hunks = map[string]string{"%5": m.ticket("42").Worktree}
	m.panes["%5"] = tmuxPaneInfo{}
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	if got := ft.called("tmux respawn-pane"); len(got) != 0 {
		t.Fatalf("opened a second Hunk window: %v", got)
	}
	if got := ft.called("hunk session reload"); len(got) != 1 || got[0] != "hunk session reload h%5 -- show aaaaaaa1" || m.shown != "%5" {
		t.Fatalf("reload %v, shown %q", got, m.shown)
	}
}

func TestSpaceMarksReviewedAndCompletes(t *testing.T) {
	m, _, _ := reviewModel(t)
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "space")
	s, _ := m.deps.Store.Load()
	if got := s.Ticket("42").Reviewed; len(got) != 1 || got[0] != "aaaaaaa1" || s.Ticket("42").Steps["review"].Status == "done" {
		t.Fatalf("%+v", s.Ticket("42"))
	}
	selectRow(t, m, CommitRow, "bbbbbbb2")
	press(m, "space")
	s, _ = m.deps.Store.Load()
	if s.Ticket("42").Steps["review"].Status != "done" {
		t.Fatal("review not done after every commit was reviewed")
	}
}

func TestReviewKeyOpensFirstUnreviewed(t *testing.T) {
	m, ft, _ := reviewModel(t)
	_, _ = m.deps.Store.Update(func(s *state.State) error { s.Ticket("42").Reviewed = []string{"aaaaaaa1"}; return nil })
	m.st, _ = m.deps.Store.Load()
	m.evaluate()
	selectRow(t, m, TicketRow, "42")
	press(m, "r")
	if got := ft.called("tmux respawn-pane"); len(got) != 1 || !strings.HasSuffix(got[0], "hunk show bbbbbbb2") {
		t.Fatalf("%v", got)
	}
}

func TestNoteWithoutFixChat(t *testing.T) {
	m, ft, _ := reviewModel(t)
	delete(ft.panes, "%9")
	m.panes = map[string]tmuxPaneInfo{"%1": {}, "%2": {}}
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	press(m, "N")
	if m.dialog != nil || !strings.Contains(m.status, "no running fix chat") {
		t.Fatalf("status %q", m.status)
	}
}

func TestNotePastesIntoFixChat(t *testing.T) {
	m, ft, run := reviewModel(t)
	fixture, _ := os.ReadFile("../review/testdata/context.json")
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "hunk" && c.Argv[2] == "context" {
			return cmdrun.Result{Stdout: string(fixture)}, nil
		}
		return ft.reply(c)
	}
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	press(m, "N")
	typeText(m, "fix this")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("no paste: %q", m.status)
	}
	m.Update(cmd())
	var load cmdrun.Cmd
	for _, c := range run.Recorded() {
		if len(c.Argv) > 1 && c.Argv[1] == "load-buffer" {
			load = c
		}
	}
	if got := cmdrun.StdinText(load); got != "Review: . f8fe5fd f.txt:1 — fix this" {
		t.Fatalf("pasted %q", got)
	}
	if got := ft.pastes(); len(got) != 1 || !strings.Contains(got[0], "-t %9 ") || len(ft.called("tmux send-keys")) != 0 {
		t.Fatalf("%v", ft.calls)
	}
}

func TestCommitInOtherRepoReplacesShownHunk(t *testing.T) {
	m, ft, _ := reviewModel(t)
	wt := m.ticket("42").Worktree
	m.repos["42"] = append(m.repos["42"], gitfacts.Repo{Path: wt + "/vendor/imarc/cpa-tech", Rel: "vendor/imarc/cpa-tech",
		Commits: []gitfacts.Commit{{SHA: "ccccccc3", Subject: "three"}}})
	m.evaluate()
	selectRow(t, m, CommitRow, "bbbbbbb2")
	press(m, "enter")
	first := m.shown
	press(m, "]")
	if m.status != "" {
		t.Fatalf("status %q", m.status)
	}
	if m.shown == first || !ft.panes[m.shown] {
		t.Fatalf("shown %q (first %q), panes %v", m.shown, first, ft.panes)
	}
	if ft.panes[first] {
		t.Fatal("old Hunk pane left running")
	}
}

func TestEnterBeforeFirstRefreshDoesNotSplit(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	m.panes = map[string]tmuxPaneInfo{} // no refresh has landed yet
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if len(ft.called("tmux split-window")) != 0 || m.shown != "%9" {
		t.Fatalf("split %v, shown %q", ft.called("tmux split-window"), m.shown)
	}
}

// The note box sits at the sidebar's foot without zooming, so Hunk stays
// in sight, and names the chat the note goes to.
func TestNoteBoxLeavesHunkInSight(t *testing.T) {
	m, ft, _ := reviewModel(t)
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	press(m, "N")
	if _, ok := m.dialog.(*noteDialog); !ok {
		t.Fatalf("dialog %T, status %q", m.dialog, m.status)
	}
	if got := ft.called("tmux resize-pane -Z"); len(got) != 0 {
		t.Fatalf("zoomed: %v", got)
	}
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(lines) != m.height || !strings.Contains(strings.Join(lines[len(lines)-6:], "\n"), "Note → fix chat") {
		t.Fatalf("view:\n%s", strings.Join(lines, "\n"))
	}
}

func TestReviewDescription(t *testing.T) {
	m, ft, run := reviewModel(t)
	var preview string
	size := "90 12"
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		line := strings.Join(c.Argv, " ")
		switch {
		case strings.Contains(line, "--format=%b") && strings.Contains(line, "aaaaaaa1"):
			return cmdrun.Result{Stdout: "  first\n\nsecond\nthird\nlast\n"}, nil
		case strings.Contains(line, "#{pane_width}"):
			return cmdrun.Result{Stdout: size}, nil
		case strings.HasPrefix(line, "tmux split-window -d"):
			preview = cmdrun.StdinText(c)
		}
		return ft.reply(c)
	}
	selectRow(t, m, CommitRow, "aaaaaaa1")
	press(m, "enter")
	if preview != "\x1b[?25l    first\r\n  \r\n  second" || m.description.ID == "" {
		t.Fatalf("preview %q, pane %+v", preview, m.description)
	}
	old := m.description.ID
	m.panes[old] = tmuxPaneInfo{Size: "70x1"}
	m.panes[m.shown] = paneAlive
	size = "70 8"
	m.syncDescription()
	if ft.panes[old] || preview != "\x1b[?25l    first\r\n  " {
		t.Fatalf("resized preview %q, old pane alive %v", preview, ft.panes[old])
	}
	id := m.description.ID
	press(m, "]")
	if ft.panes[id] || m.description.ID != "" {
		t.Fatal("description survived subject-only commit")
	}
	press(m, "[")
	id = m.description.ID
	press(m, "+")
	if m.dialog == nil {
		t.Fatal("missing expanded description")
	}
	press(m, "end")
	if !strings.Contains(m.dialog.render(40, 5, m.sym), "last") {
		t.Fatal("last line unreachable")
	}
	press(m, "esc")
	m.display("%9")
	if ft.panes[id] || m.description.ID != "" {
		t.Fatal("description survived chat switch")
	}
}

func TestCommitText(t *testing.T) {
	got := commitText("\x1b[31mred\x1b[0m\n\n\titem\x07\x1b]52;c;cGFzdGU=\x07")
	if got != "red\n\n    item" {
		t.Fatalf("unsafe or damaged commit text %q", got)
	}
}
