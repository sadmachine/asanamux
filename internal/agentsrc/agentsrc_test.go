package agentsrc

import (
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

func TestParseRealLine(t *testing.T) {
	line := "/w/site\tcompleted\tbef57fbd\tFix it [asana:42]\tfix/42\t/r/site\t42\tclaude\tsess-1\n"
	rows := Parse(line, nil)
	if len(rows) != 1 {
		t.Fatalf("%+v", rows)
	}
	r := rows[0]
	if r.Path != "/w/site" || r.State != "completed" || r.Target != "bef57fbd" || r.Branch != "fix/42" ||
		r.Repo != "/r/site" || r.TaskID != "42" || r.Provider != "claude" || r.SessionID != "sess-1" {
		t.Fatalf("%+v", r)
	}
}

func TestParseShortLine(t *testing.T) {
	rows := Parse("/w\tWorking\n\nbad\n", nil)
	if len(rows) != 1 || rows[0].State != "working" || rows[0].Status != "Working" {
		t.Fatalf("%+v", rows)
	}
}

func TestParseStateMapping(t *testing.T) {
	rows := Parse("/w\tbusy\n/x\tweird\n", map[string][]string{"working": {"busy"}})
	if rows[0].State != "working" || rows[1].State != "unknown" {
		t.Fatalf("%+v", rows)
	}
}

func TestMatchBySession(t *testing.T) {
	chats := []state.Chat{{ID: "c1", Dir: "/w", SessionID: "s2"}}
	rows := []Row{{Path: "/w", SessionID: "s1"}, {Path: "/w", SessionID: "s2", State: "idle"}}
	m := Match(chats, rows)
	if m["c1"].SessionID != "s2" {
		t.Fatalf("%+v", m)
	}
}

func TestMatchByPathUnique(t *testing.T) {
	chats := []state.Chat{{ID: "c1", Dir: "/w"}, {ID: "c2", Dir: "/x", SessionID: "s9"}}
	rows := []Row{{Path: "/w", SessionID: "s1"}, {Path: "/x", SessionID: "s9"}}
	m := Match(chats, rows)
	if m["c1"].SessionID != "s1" || m["c2"].SessionID != "s9" {
		t.Fatalf("%+v", m)
	}
}

func TestMatchPathSkipsClaimed(t *testing.T) {
	chats := []state.Chat{{ID: "c1", Dir: "/w"}, {ID: "c2", Dir: "/w", SessionID: "s2"}}
	rows := []Row{{Path: "/w", SessionID: "s1"}, {Path: "/w", SessionID: "s2"}}
	m := Match(chats, rows)
	if m["c1"].SessionID != "s1" {
		t.Fatalf("%+v", m)
	}
}

func TestMatchAmbiguousPath(t *testing.T) {
	chats := []state.Chat{{ID: "c1", Dir: "/w"}}
	rows := []Row{{Path: "/w", SessionID: "s1"}, {Path: "/w", SessionID: "s2"}}
	if _, ok := Match(chats, rows)["c1"]; ok {
		t.Fatal("matched an ambiguous path")
	}
}
