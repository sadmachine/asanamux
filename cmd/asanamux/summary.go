package main

import (
	"fmt"
	"io"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

// writeSummary prints what the work pane shows for a ticket without a live
// pane of its own.
func writeSummary(w io.Writer, t state.Ticket) {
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
}
