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
