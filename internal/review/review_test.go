package review

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/gitfacts"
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

// sessionsJSON is `hunk session list --json` with two windows on /repo.
const sessionsJSON = `{"sessions":[
 {"sessionId":"s3","repoRoot":"/repo","terminal":{"locations":[{"source":"tty","tty":"/dev/ttys1"},{"source":"tmux","paneId":"%3"}]}},
 {"sessionId":"s4","repoRoot":"/repo","terminal":{"locations":[{"source":"tmux","paneId":"%4"}]}}]}`

// hunkFake answers session list with sessionsJSON and context with reply.
func hunkFake(reply string) *cmdrun.Fake {
	return &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[2] == "list" {
			return cmdrun.Result{Stdout: sessionsJSON}, nil
		}
		return cmdrun.Result{Stdout: reply}, nil
	}}
}

func TestSessions(t *testing.T) {
	got, err := Hunk{Run: hunkFake("")}.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Session{{ID: "s3", Repo: "/repo", Pane: "%3"}, {ID: "s4", Repo: "/repo", Pane: "%4"}}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestContextParsesFixture(t *testing.T) {
	fixture, err := os.ReadFile("testdata/context.json")
	if err != nil {
		t.Fatal(err)
	}
	f := hunkFake(string(fixture))
	loc, err := Hunk{Run: f}.Context(context.Background(), "%4")
	if err != nil {
		t.Fatal(err)
	}
	if loc.SHA != "f8fe5fd717c2148d349e3674cbdf8715139dd736" || loc.File != "f.txt" || loc.Line != 1 {
		t.Fatalf("%+v", loc)
	}
	if got := strings.Join(f.Recorded()[1].Argv, " "); got != "hunk session context s4 --json" {
		t.Fatal(got)
	}
}

func TestNoSessionInPane(t *testing.T) {
	_, err := Hunk{Run: hunkFake("")}.Context(context.Background(), "%9")
	if err == nil || !strings.Contains(err.Error(), "no Hunk window in pane %9") {
		t.Fatalf("err = %v", err)
	}
}

// Two windows on one repo: reload targets the one in the given pane.
func TestReloadTargetsPane(t *testing.T) {
	f := hunkFake("")
	if err := (Hunk{Run: f}).Reload(context.Background(), "%4", "abc"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Recorded()[1].Argv, " "); got != "hunk session reload s4 -- show abc" {
		t.Fatal(got)
	}
}

func TestDisposable(t *testing.T) {
	const list = `{"sessions":[{"sessionId":"s4","review":{"revision":"abc"},"terminal":{"locations":[{"source":"tmux","paneId":"%4"}]}}]}`
	for name, tc := range map[string]struct {
		pane, sha, comments string
		want                bool
	}{
		"no notes":       {"%4", "abc", `{"comments":[]}`, true},
		"a note":         {"%4", "abc", `{"comments":[{"noteId":"user:1"}]}`, false},
		"unknown reply":  {"%4", "abc", `{}`, false},
		"another commit": {"%4", "def", `{"comments":[]}`, false},
		"another pane":   {"%5", "abc", `{"comments":[]}`, false},
	} {
		run := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
			if c.Argv[2] == "list" {
				return cmdrun.Result{Stdout: list}, nil
			}
			return cmdrun.Result{Stdout: tc.comments}, nil
		}}
		if got, err := (Hunk{Run: run}).Disposable(t.Context(), tc.pane, tc.sha); got != tc.want || err != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}
