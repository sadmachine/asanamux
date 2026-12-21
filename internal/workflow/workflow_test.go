package workflow

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
)

func fuse(t *testing.T) config.Profile {
	t.Helper()
	c, err := config.Load("../config/testdata/fuse.toml")
	if err != nil {
		t.Fatal(err)
	}
	return c.Profiles[0]
}

func repo(rel string, unpushed int, shas ...string) gitfacts.Repo {
	r := gitfacts.Repo{Path: "/w/" + rel, Rel: rel, Unpushed: shas[len(shas)-unpushed:]}
	for _, s := range shas {
		r.Commits = append(r.Commits, gitfacts.Commit{SHA: s, Subject: "s " + s})
	}
	return r
}

func statuses(v View) string {
	var parts []string
	for _, s := range v.Steps {
		st := string(s.Status)
		if s.Hidden {
			st += "(hidden)"
		}
		parts = append(parts, s.Key+"="+st)
	}
	return strings.Join(parts, " ")
}

func done(keys ...string) map[string]state.StepState {
	m := map[string]state.StepState{}
	for _, k := range keys {
		m[k] = state.StepState{Status: state.StatusDone}
	}
	return m
}

func TestExploreOnlyTicket(t *testing.T) {
	v := Evaluate(fuse(t), state.Ticket{ID: "1"}, Facts{})
	want := "fix=available review=pending(hidden) dev push=pending(hidden) ticket comment=pending(hidden) mr=pending(hidden)"
	if got := statuses(v); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if v.Stage != "fix" || v.Group != NeedsYou {
		t.Fatalf("%+v", v)
	}
}

func TestCommitsMakeReviewAvailable(t *testing.T) {
	v := Evaluate(fuse(t), state.Ticket{ID: "1"}, Facts{Repos: []gitfacts.Repo{repo(".", 2, "a", "b")}})
	if got := statuses(v); got != "fix=available review=available dev push=pending ticket comment=pending mr=pending" {
		t.Fatal(got)
	}
	if v.Unreviewed != 2 {
		t.Fatalf("unreviewed %d", v.Unreviewed)
	}
}

func TestReviewedAndDoneMakesDevPushAvailable(t *testing.T) {
	tk := state.Ticket{ID: "1", Steps: done("fix", "review"), Reviewed: []string{"a"}}
	v := Evaluate(fuse(t), tk, Facts{Repos: []gitfacts.Repo{repo(".", 1, "a")}})
	if got := statuses(v); got != "fix=done review=done dev push=available ticket comment=pending mr=pending" {
		t.Fatal(got)
	}
	if v.Stage != "dev push" {
		t.Fatal(v.Stage)
	}
}

func TestNewCommitsReopenReview(t *testing.T) {
	tk := state.Ticket{ID: "1", Steps: done("fix", "review"), Reviewed: []string{"a"}}
	v := Evaluate(fuse(t), tk, Facts{Repos: []gitfacts.Repo{repo(".", 0, "a", "b")}})
	if v.Steps[1].Status != Available || v.Unreviewed != 1 {
		t.Fatalf("%s %d", statuses(v), v.Unreviewed)
	}
	if !reflect.DeepEqual(v.Reasons, []string{"1 new commit since review"}) || v.Group != NeedsYou {
		t.Fatalf("%v %v", v.Reasons, v.Group)
	}
}

func TestUnpushedBlocksMR(t *testing.T) {
	tk := state.Ticket{ID: "1", Steps: done("fix", "review", "dev push", "ticket comment"), Reviewed: []string{"a", "c"}}
	f := Facts{Repos: []gitfacts.Repo{repo(".", 0, "a"), repo("vendor/imarc/cpa-tech", 1, "c")}}
	if v := Evaluate(fuse(t), tk, f); v.Steps[4].Status != Pending {
		t.Fatal(statuses(v))
	}
	f.Repos[1].Unpushed = nil
	if v := Evaluate(fuse(t), tk, f); v.Steps[4].Status != Available {
		t.Fatal(statuses(v))
	}
}

func TestStoredStatusWins(t *testing.T) {
	tk := state.Ticket{ID: "1", Steps: map[string]state.StepState{
		"fix": {Status: state.StatusSkipped}, "review": {Status: state.StatusRunning}, "dev push": {Status: state.StatusFailed, Detail: "exit 1"},
	}}
	v := Evaluate(fuse(t), tk, Facts{Repos: []gitfacts.Repo{repo(".", 0, "a")}})
	if got := statuses(v); got != "fix=skipped review=running dev push=failed ticket comment=pending mr=available" {
		t.Fatal(got)
	}
	if v.Steps[2].Detail != "exit 1" || !reflect.DeepEqual(v.Reasons, []string{"dev push failed"}) || v.Group != NeedsYou {
		t.Fatalf("%+v", v)
	}
}

func TestAfterUnlocksStep(t *testing.T) {
	p := config.Profile{Steps: []config.Step{{Type: "chat", Name: "fix"}, {Type: "review"}, {Type: "command", Name: "lint", Run: []string{"x"}, After: "fix"}}}
	v := Evaluate(p, state.Ticket{Steps: done("fix")}, Facts{Repos: []gitfacts.Repo{repo(".", 0, "a")}})
	if v.Steps[2].Status != Available {
		t.Fatal(statuses(v))
	}
}

func TestDoneButUnpushed(t *testing.T) {
	tk := state.Ticket{Steps: done("fix", "review", "dev push", "ticket comment", "mr"), Reviewed: []string{"a", "b"}}
	v := Evaluate(fuse(t), tk, Facts{Repos: []gitfacts.Repo{repo(".", 2, "a", "b")}})
	if v.Stage != "" || !reflect.DeepEqual(v.Reasons, []string{"done but 2 unpushed"}) || v.Group != NeedsYou {
		t.Fatalf("%+v", v)
	}
}

func TestDraftReason(t *testing.T) {
	v := Evaluate(fuse(t), state.Ticket{Draft: true}, Facts{})
	if !reflect.DeepEqual(v.Reasons, []string{"draft waiting"}) {
		t.Fatal(v.Reasons)
	}
}

func TestGroups(t *testing.T) {
	p := fuse(t)
	chats := []state.Chat{{ID: "c1"}}
	working := Facts{Agents: map[string]agentsrc.Row{"c1": {State: agentsrc.Working}}}
	if v := Evaluate(p, state.Ticket{Chats: chats}, working); v.Group != Working {
		t.Fatalf("working agent: %v", v.Group)
	}
	idle := Facts{Agents: map[string]agentsrc.Row{"c1": {State: agentsrc.Idle}}}
	if v := Evaluate(p, state.Ticket{Chats: chats}, idle); v.Group != NeedsYou {
		t.Fatalf("idle agent: %v", v.Group)
	}
	running := state.Ticket{Steps: map[string]state.StepState{"fix": {Status: state.StatusDone}, "review": {Status: state.StatusRunning}}}
	if v := Evaluate(p, running, Facts{}); v.Group != Working {
		t.Fatalf("running step: %v", v.Group)
	}
	all := state.Ticket{Steps: done("fix", "review", "dev push", "ticket comment", "mr")}
	if v := Evaluate(p, all, Facts{}); v.Group != DoneGroup {
		t.Fatalf("done: %v", v.Group)
	}
}

func TestPassiveWaitPriority(t *testing.T) {
	p := config.Profile{Steps: []config.Step{{Type: config.StepMR}}}
	tk := state.Ticket{ID: "1", Chats: []state.Chat{{ID: "c1"}}, Steps: map[string]state.StepState{
		"mr": {Status: state.StatusRunning, Links: map[string]string{"repo": "https://example.org/1"}},
	}}
	for _, tc := range []struct {
		checks, merge, agent string
		want                 Group
	}{
		{"passing", "", agentsrc.Idle, Waiting},
		{"pending", "", agentsrc.Idle, Working},
		{"failing", "", agentsrc.Idle, NeedsYou},
		{"passing", "conflict", agentsrc.Idle, NeedsYou},
		{"passing", "", agentsrc.Working, Working},
		{"passing", "", agentsrc.Waiting, NeedsYou},
	} {
		f := Facts{
			PRs:    []prs.PR{{TicketGID: tk.ID, URL: tk.Steps["mr"].Links["repo"], State: "open", Checks: tc.checks, MergeStatus: tc.merge}},
			Agents: map[string]agentsrc.Row{"c1": {State: tc.agent}},
		}
		if got := Evaluate(p, tk, f).Group; got != tc.want {
			t.Errorf("checks %q, merge %q, agent %q: group %v, want %v", tc.checks, tc.merge, tc.agent, got, tc.want)
		}
	}
}

// An agent waiting on the user needs them even while a step runs, such as
// a draft step whose agent stopped to ask something.
func TestWaitingAgentNeedsYou(t *testing.T) {
	tk := state.Ticket{Chats: []state.Chat{{ID: "c1"}}, Steps: map[string]state.StepState{"fix": {Status: state.StatusDone}, "review": {Status: state.StatusRunning}}}
	v := Evaluate(fuse(t), tk, Facts{Agents: map[string]agentsrc.Row{"c1": {State: agentsrc.Waiting}}})
	if v.Group != NeedsYou || !reflect.DeepEqual(v.Reasons, []string{"agent waiting"}) {
		t.Fatalf("group %v, reasons %v", v.Group, v.Reasons)
	}
}

func TestLabels(t *testing.T) {
	p := fuse(t)
	both := []gitfacts.Repo{repo(".", 0, "a"), repo("vendor/imarc/cpa-tech", 0, "b")}
	if got := Labels(p, both); !reflect.DeepEqual(got, []string{"xplat", "society"}) {
		t.Fatal(got)
	}
	if got := Labels(p, both[1:]); !reflect.DeepEqual(got, []string{"xplat"}) {
		t.Fatal(got)
	}
	if got := Labels(p, nil); got != nil {
		t.Fatal(got)
	}
	v := Evaluate(p, state.Ticket{}, Facts{Repos: both})
	if !reflect.DeepEqual(v.Labels, []string{"xplat", "society"}) {
		t.Fatal(v.Labels)
	}
}

func TestNewTipReopensDevPushWithoutLosingMR(t *testing.T) {
	tk := state.Ticket{Steps: done("fix", "review", "ticket comment"), Reviewed: []string{"a"}}
	tk.Steps["dev push"] = state.StepState{Status: "done", Tips: map[string]string{".": "a"}}
	tk.Steps["mr"] = state.StepState{Status: "running", Links: map[string]string{".": "url"}}
	f := Facts{Repos: []gitfacts.Repo{repo(".", 1, "a", "b")}}
	v := Evaluate(fuse(t), tk, f)
	if v.Stage != "review" || v.Steps[2].Status != Pending || v.Steps[4].Blocked != "1 unpushed commit" {
		t.Fatal(v)
	}
	tk.Reviewed = append(tk.Reviewed, "b")
	v = Evaluate(fuse(t), tk, f)
	if v.Stage != "dev push" || v.Steps[2].Status != Available || v.Steps[3].Status != Done || v.Steps[4].Status != Running || v.Group != NeedsYou {
		t.Fatal(v)
	}
}

func TestGroupKey(t *testing.T) {
	want := map[Group]string{NeedsYou: "needs_you", Working: "working", Waiting: "waiting", WaitingFeedback: "waiting_feedback", DoneGroup: "done"}
	for g, key := range want {
		if got := g.Key(); got != key {
			t.Errorf("%d.Key() = %q, want %q", g, got, key)
		}
	}
}
