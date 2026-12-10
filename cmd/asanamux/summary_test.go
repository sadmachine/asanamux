package main

import (
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

func TestSummaryNoTicket(t *testing.T) {
	var b strings.Builder
	writeSummary(&b, state.Ticket{})
	if !strings.Contains(b.String(), "Select a ticket") {
		t.Fatalf("%q", b.String())
	}
}

func TestSummaryTicket(t *testing.T) {
	var b strings.Builder
	writeSummary(&b, state.Ticket{ID: "42", Title: "Fix nav", URL: "https://x/42", Branch: "update/42", Worktree: "/w"})
	for _, want := range []string{"42 Fix nav", "https://x/42", "update/42", "/w"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q in %q", want, b.String())
		}
	}
}
