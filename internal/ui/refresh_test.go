package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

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
