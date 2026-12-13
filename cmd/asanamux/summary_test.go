package main

import (
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
)

func TestSummaryNoTicket(t *testing.T) {
	var b strings.Builder
	writeSummary(&b, state.Ticket{}, workflow.View{}, nil)
	if !strings.Contains(b.String(), "Select a ticket") {
		t.Fatalf("%q", b.String())
	}
}

func TestSummaryTicket(t *testing.T) {
	var b strings.Builder
	v := workflow.View{Stage: "review", Labels: []string{"xplat", "society"}, Reasons: []string{"draft waiting"},
		Steps: []workflow.StepView{{Key: "fix", Status: workflow.Done}, {Key: "review", Status: workflow.Available}, {Key: "mr", Status: workflow.Pending, Hidden: true}}}
	repos := []gitfacts.Repo{{Rel: "vendor/imarc/cpa-tech", Commits: []gitfacts.Commit{{SHA: "9f8e7d6aa", Subject: "Expose"}}, Unpushed: 1}}
	writeSummary(&b, state.Ticket{ID: "42", Title: "Fix nav", URL: "https://x/42", Branch: "update/42", Worktree: "/w"}, v, repos)
	out := b.String()
	for _, want := range []string{"42 Fix nav", "https://x/42", "update/42", "/w", "xplat + society", "stage review", "draft waiting",
		"done       fix", "available  review", "vendor/imarc/cpa-tech  1 commits, 1 unpushed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "mr") {
		t.Fatalf("hidden step shown:\n%s", out)
	}
}

// The merge requests a step opened are listed under it, so their links are
// one click away.
func TestSummaryListsMergeRequests(t *testing.T) {
	var b strings.Builder
	v := workflow.View{Steps: []workflow.StepView{{Key: "mr", Status: workflow.Done}}}
	tk := state.Ticket{ID: "42", Title: "Fix nav", Steps: map[string]state.StepState{"mr": {Status: "done",
		Links: map[string]string{"vendor/imarc/cpa-tech": "https://git/cpa/1", ".": "https://git/site/2"}}}}
	writeSummary(&b, tk, v, nil)
	out := b.String()
	site, cpa := strings.Index(out, ".  https://git/site/2"), strings.Index(out, "vendor/imarc/cpa-tech  https://git/cpa/1")
	if site < 0 || cpa < site {
		t.Fatalf("links missing or unsorted:\n%s", out)
	}
}
