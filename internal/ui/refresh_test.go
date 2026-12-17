package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// A refresh asked for while one runs waits for it, so snapshots never race
// or land out of order.
func TestRefreshWhileOneRunsWaits(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	first := m.refresh()
	if first == nil {
		t.Fatal("no refresh")
	}
	if m.refresh() != nil {
		t.Fatal("second refresh ran alongside the first")
	}
	m.Update(first())
	if !m.refreshing {
		t.Fatal("the waiting refresh did not run after the first")
	}
}

// Only the newest timer refreshes, so refreshes started by actions do not
// each leave a refresh loop behind.
func TestActionRefreshKeepsOneTimer(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	m.Update(m.refresh()())
	stale := m.tickGen
	m.Update(m.refresh()())
	if _, cmd := m.Update(tickMsg{gen: stale}); cmd != nil {
		t.Fatal("a stale timer refreshed")
	}
	if _, cmd := m.Update(tickMsg{gen: m.tickGen}); cmd == nil {
		t.Fatal("the current timer did not refresh")
	}
}

// One step poll runs at a time, so an auto step is never started twice; an
// agent check skipped meanwhile runs with the next poll.
func TestStepPollsDoNotOverlap(t *testing.T) {
	m, _ := stepModel(t, map[string]state.StepState{"fix": {Status: "done"}, "lint": {Status: "running", Pane: "%9"}})
	first := m.pollSteps(false)
	if first == nil {
		t.Fatal("no poll")
	}
	if m.pollSteps(true) != nil {
		t.Fatal("second poll ran alongside the first")
	}
	m.Update(first())
	if m.polling || !m.pollAgents {
		t.Fatalf("polling %v, agent check kept %v", m.polling, m.pollAgents)
	}
	if m.pollSteps(false) == nil || m.pollAgents {
		t.Fatal("next poll did not take the skipped agent check")
	}
}

// Remotes feed only the merge request lookup, so a fast refresh skips them.
func TestFastRefreshSkipsRemotes(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Worktree: t.TempDir(), Branch: "b"})
	m.deps.Cfg.PullRequests.Commands = [][]string{{"prs"}}
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "git" && slices.Contains(c.Argv, "log") {
			return cmdrun.Result{Stdout: "abc\tsubject\n"}, nil
		}
		return ft.reply(c)
	}
	remotes := func() int {
		n := 0
		for _, c := range run.Recorded() {
			if slices.Contains(c.Argv, "remote") {
				n++
			}
		}
		return n
	}
	m.deps.snapshot(context.Background(), false, nil)
	if n := remotes(); n != 0 {
		t.Fatalf("fast refresh read remotes %d times", n)
	}
	m.deps.snapshot(context.Background(), true, nil)
	if remotes() == 0 {
		t.Fatal("slow refresh did not read remotes")
	}
}

// A refresh error shows until a refresh succeeds, and never replaces what an
// action said.
func TestRefreshErrorClearsWhenResolved(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	m.width = 60
	m.apply(snapshotMsg{state: m.st, errs: []string{"tmux: gone"}})
	if !strings.Contains(m.View().Content, "tmux: gone") {
		t.Fatal("refresh error not shown")
	}
	m.status = "note pasted"
	m.apply(snapshotMsg{state: m.st, errs: []string{"tmux: gone"}})
	if !strings.Contains(m.View().Content, "note pasted") {
		t.Fatal("refresh error replaced the action's message")
	}
	m.status = ""
	m.apply(snapshotMsg{state: m.st})
	if strings.Contains(m.View().Content, "tmux: gone") {
		t.Fatal("resolved refresh error still shown")
	}
}

// deadlineRunner records whether each command ran under a deadline.
type deadlineRunner struct {
	cmdrun.Runner
	bounded map[string]bool
}

func (r deadlineRunner) Run(ctx context.Context, c cmdrun.Cmd) (cmdrun.Result, error) {
	_, ok := ctx.Deadline()
	r.bounded[c.Argv[0]] = ok
	return r.Runner.Run(ctx, c)
}

// Refreshes run one at a time, so a hung draft check would stop them all;
// it gets a deadline like the agent check.
func TestDraftCheckHasDeadline(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Draft: true})
	m.deps.Cfg.Comment.DraftExists = []string{"draft-exists", "{id}"}
	r := deadlineRunner{Runner: run, bounded: map[string]bool{}}
	m.deps.Run = r
	m.deps.snapshot(context.Background(), true, nil)
	if bounded, ran := r.bounded["draft-exists"]; !ran || !bounded {
		t.Fatalf("ran %v, under a deadline %v", ran, bounded)
	}
}

func TestRefreshChecksLinkedMRWhenNoCommitsRemain(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	tk := state.Ticket{ID: "42", Profile: "default", Worktree: t.TempDir(), Branch: "fix/42",
		Steps: map[string]state.StepState{"mr": {Status: state.StatusRunning, Links: map[string]string{"vendor/x": "https://x/1"}}}}
	m, run := newTestModel(t, ft, tk)
	m.deps.Cfg.Profiles[0].Steps = []config.Step{{Type: config.StepMR}}
	m.deps.Cfg.PullRequests.Commands = [][]string{{"prs"}}
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "prs" {
			return cmdrun.Result{Stdout: `{"pull_requests":[{"ticket_gid":"42","url":"https://x/1","state":"merged"}]}`}, nil
		}
		return ft.reply(c)
	}
	m.apply(m.deps.snapshot(context.Background(), true, nil))
	if len(m.repos[tk.ID]) != 0 || len(ft.called("git -C "+tk.Worktree+"/vendor/x remote -v")) != 1 {
		t.Fatal("expected lookup of the linked repo with no commits ahead")
	}
	poll := m.pollSteps(true)
	if poll == nil {
		t.Fatal("no MR poll")
	}
	if msg := poll().(pollMsg); msg.err != nil {
		t.Fatal(msg.err)
	}
	m.apply(m.deps.snapshot(context.Background(), false, nil))
	if got := m.ticket(tk.ID).Steps["mr"]; got.Status != state.StatusDone || !got.Closed {
		t.Fatalf("MR after provider lookup: %+v", got)
	}
}

func TestFeedback(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	answer := `{"id":"1","author":"Sam","created_at":"2026-10-01T10:00:00Z"}`
	calls := 0
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if slices.Equal(c.Argv, []string{"asanamate", "show", "--format", "feedback", "42"}) {
			calls++
			return cmdrun.Result{Stdout: answer}, nil
		}
		return ft.reply(c)
	}
	refresh := func(slow bool) { m.apply(m.deps.snapshot(context.Background(), slow, nil)) }
	pressRun(m, "w")
	refresh(false)
	if calls != 1 || m.views["42"].Group != workflow.WaitingFeedback {
		t.Fatalf("start: %d %+v", calls, m.views["42"])
	}
	refresh(true)
	answer = "broken"
	refresh(true)
	if m.refreshErr == "" || m.views["42"].Group != workflow.WaitingFeedback {
		t.Fatal("failed poll lost wait or hid error")
	}
	answer = `{"id":"2","author":"Alex","created_at":"2026-10-01T11:00:00Z"}`
	refresh(true)
	if m.views["42"].Group != workflow.NeedsYou || !strings.Contains(m.attention(m.ticket("42")).text, "Alex") {
		t.Fatal("missing reply")
	}
	refresh(true)
	if calls != 4 {
		t.Fatalf("got %d lookups", calls)
	}
	pressRun(m, "w")
	if m.ticket("42").Feedback == nil || !strings.Contains(m.status, "acknowledge") {
		t.Fatalf("w cleared a reply: %q", m.status)
	}
	pressRun(m, "a")
	refresh(true)
	if m.ticket("42").Feedback != nil || calls != 4 {
		t.Fatal("acknowledgment did not stick")
	}
	answer = "null"
	pressRun(m, "w")
	pressRun(m, "w")
	refresh(true)
	if m.ticket("42").Feedback != nil || calls != 5 {
		t.Fatal("cancel did not stick")
	}
}

func TestFeedbackStalePoll(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Feedback: &state.Feedback{}})
	old := *m.ticket("42")
	pressRun(m, "w")
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: `{"id":"2","author":"Alex","created_at":"2026-10-01T11:00:00Z"}`}, nil
	}
	if err := m.deps.checkFeedback(context.Background(), &old); err != nil {
		t.Fatal(err)
	}
	st, err := m.deps.Store.Load()
	if err != nil || st.Ticket("42").Feedback != nil {
		t.Fatalf("stale reply restored watch: %+v %v", st, err)
	}
}
