package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
)

// writeSummary prints what the work pane shows for a ticket without a live
// pane of its own.
func writeSummary(w io.Writer, t state.Ticket, v workflow.View, repos []gitfacts.Repo) {
	if t.ID == "" {
		fmt.Fprintln(w, "Select a ticket in the sidebar.")
		return
	}
	fmt.Fprintf(w, "%s %s\n", t.ID, t.Title)
	for _, row := range [][2]string{{"url", t.URL}, {"branch", t.Branch}, {"repo", t.Repo}, {"worktree", t.Worktree}} {
		if row[1] != "" {
			fmt.Fprintf(w, "  %-9s %s\n", row[0], row[1])
		}
	}
	if len(v.Labels) > 0 {
		fmt.Fprintf(w, "  %-9s %s\n", "change", strings.Join(v.Labels, " + "))
	}
	if v.Stage != "" {
		fmt.Fprintf(w, "\nstage %s\n", v.Stage)
	}
	for _, r := range v.Reasons {
		fmt.Fprintf(w, "! %s\n", r)
	}
	fmt.Fprintln(w)
	for _, s := range v.Steps {
		if s.Hidden {
			continue
		}
		fmt.Fprintf(w, "  %-10s %s\n", s.Status, s.Key)
		links := t.Steps[s.Key].Links
		for _, rel := range slices.Sorted(maps.Keys(links)) {
			fmt.Fprintf(w, "             %s  %s\n", rel, links[rel])
		}
	}
	if len(repos) > 0 {
		fmt.Fprintln(w, "\nrepos")
		for _, r := range repos {
			fmt.Fprintf(w, "  %s  %d commits, %d unpushed\n", r.Rel, len(r.Commits), r.Unpushed)
		}
	}
}

// ticketFacts reads a ticket's touched repos and evaluates its workflow.
func ticketFacts(ctx context.Context, cfg config.Config, run cmdrun.Runner, t state.Ticket) (workflow.View, []gitfacts.Repo) {
	p, _ := cfg.Profile(t.Profile)
	var repos []gitfacts.Repo
	if t.Worktree != "" && t.Branch != "" {
		repos, _ = gitfacts.Git{Run: run}.Touched(ctx, t.Worktree, t.Branch, p.Base, p.Repos)
	}
	return workflow.Evaluate(p, t, workflow.Facts{Repos: repos}), repos
}
