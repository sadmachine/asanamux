package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sadmachine/asanamux/internal/status"
)

var statusNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// writeStatus publishes a file with one Needs-you and one Working ticket.
func writeStatus(t *testing.T, updated time.Time) string {
	t.Helper()
	dir := t.TempDir()
	f := status.File{UpdatedAt: updated, Counts: map[string]int{"needs_you": 1, "working": 1},
		Tickets: []status.Ticket{
			{ID: "1200000000003141", Title: "Fix nav overflow", Group: "needs_you", Reason: "claude idle · fix", Since: statusNow.Add(-3 * time.Hour)},
			{ID: "2", Title: strings.Repeat("long title ", 6), Group: "working", Reason: "fix running"},
		}}
	if err := status.Write(dir, f); err != nil {
		t.Fatal(err)
	}
	return dir
}

func statusOut(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	var b strings.Builder
	err := runStatus(args, dir, statusNow, &b)
	return b.String(), err
}

func TestStatusTable(t *testing.T) {
	out, err := statusOut(t, writeStatus(t, statusNow))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "GROUP") {
		t.Fatalf("table:\n%s", out)
	}
	for _, want := range []string{"needs_you", "3h", "·3141", "Fix nav overflow", "claude idle · fix"} {
		if !strings.Contains(lines[1], want) {
			t.Fatalf("missing %q in %q", want, lines[1])
		}
	}
	if !strings.Contains(lines[2], " - ") || !strings.Contains(lines[2], "…") {
		t.Fatalf("working row: %q", lines[2])
	}
}

func TestStatusJSONFiltersIDs(t *testing.T) {
	out, err := statusOut(t, writeStatus(t, statusNow), "--json", "2")
	if err != nil {
		t.Fatal(err)
	}
	var f status.File
	if err := json.Unmarshal([]byte(out), &f); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	if len(f.Tickets) != 1 || f.Tickets[0].ID != "2" || f.Counts["needs_you"] != 1 {
		t.Fatalf("%+v", f)
	}
}

func TestStatusStaleWarning(t *testing.T) {
	out, _ := statusOut(t, writeStatus(t, statusNow.Add(-5*time.Minute)))
	if first, _, _ := strings.Cut(out, "\n"); first != "asanamux sidebar is not running; status from 5m ago" {
		t.Fatalf("first line %q", first)
	}
}

func TestStatusMissing(t *testing.T) {
	if _, err := statusOut(t, t.TempDir()); err == nil || err.Error() != "no status yet; open asanamux" {
		t.Fatalf("err %v", err)
	}
}
