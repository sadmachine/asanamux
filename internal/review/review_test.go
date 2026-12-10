package review

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
)

func TestQueueOrderAndReviewed(t *testing.T) {
	repos := []gitfacts.Repo{
		{Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}, {SHA: "b"}}},
		{Rel: "vendor/x", Commits: []gitfacts.Commit{{SHA: "c"}}},
	}
	q := Queue(repos, []string{"b"})
	var got []string
	for _, it := range q {
		mark := "-"
		if it.Reviewed {
			mark = "+"
		}
		got = append(got, it.Repo.Rel+":"+it.Commit.SHA+mark)
	}
	if strings.Join(got, " ") != ".:a- .:b+ vendor/x:c-" {
		t.Fatal(got)
	}
}

func TestNoteText(t *testing.T) {
	got := NoteText("site", Location{SHA: "d4e5f6a1234", File: "nav.css", Line: 44}, "use 768px")
	if got != "Review: site d4e5f6a nav.css:44 — use 768px" {
		t.Fatalf("%q", got)
	}
	if got := NoteText(".", Location{SHA: "abc", File: "x"}, "n"); got != "Review: . abc x — n" {
		t.Fatalf("%q", got)
	}
}

func TestContextParsesFixture(t *testing.T) {
	fixture, err := os.ReadFile("testdata/context.json")
	if err != nil {
		t.Fatal(err)
	}
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) { return cmdrun.Result{Stdout: string(fixture)}, nil }}
	loc, err := Hunk{Run: f}.Context(context.Background(), "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if loc.SHA != "f8fe5fd717c2148d349e3674cbdf8715139dd736" || loc.File != "f.txt" || loc.Line != 1 {
		t.Fatalf("%+v", loc)
	}
	if strings.Join(f.Recorded()[0].Argv, " ") != "hunk session context --repo /repo --json" {
		t.Fatal(f.Recorded()[0].Argv)
	}
}

func TestContextNoSession(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{ExitCode: 1, Stderr: "No active Hunk session matches"}, nil
	}}
	if _, err := (Hunk{Run: f}).Context(context.Background(), "/repo"); err == nil || !strings.Contains(err.Error(), "No active Hunk session") {
		t.Fatalf("err = %v", err)
	}
}

func TestReloadArgv(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := (Hunk{Run: f}).Reload(context.Background(), "/repo", "abc"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.Recorded()[0].Argv, " ") != "hunk session reload --repo /repo -- show abc" {
		t.Fatal(f.Recorded()[0].Argv)
	}
}
