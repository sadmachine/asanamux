package prs

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

var tickets = []TicketRef{{GID: "42", URL: "https://x/42", Branch: "fix/42",
	Repos: []RepoRef{{Path: "/r", Remotes: []Remote{{Name: "origin", URL: "git@gitlab.com:a/b.git"}}}}}}

func TestLookupRequestShape(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: `{"pull_requests":[]}`}, nil
	}}
	if _, err := Lookup(context.Background(), f, [][]string{{"provider"}}, tickets); err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal([]byte(cmdrun.StdinText(f.Recorded()[0])), &req); err != nil {
		t.Fatal(err)
	}
	tk := req["tickets"].([]any)[0].(map[string]any)
	repo := tk["repos"].([]any)[0].(map[string]any)
	if req["version"].(float64) != 1 || req["operation"] != "lookup" || tk["gid"] != "42" || tk["branch"] != "fix/42" ||
		repo["path"] != "/r" || repo["remotes"].([]any)[0].(map[string]any)["name"] != "origin" {
		t.Fatalf("%v", req)
	}
}

func TestLookupMergesAndDedups(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "a" {
			return cmdrun.Result{Stdout: `{"pull_requests":[{"ticket_gid":"42","url":"https://g/1","title":"t","state":"merged","repo":"/r","branch":"fix/42"}]}`}, nil
		}
		return cmdrun.Result{Stdout: `{"pull_requests":[
			{"ticket_gid":"42","url":"https://g/1","title":"dup","state":"open"},
			{"ticket_gid":"42","url":"https://g/2","title":"t2","state":"open"},
			{"ticket_gid":"42","url":"https://g/3","title":"t3","state":"weird"},
			{"ticket_gid":"99","url":"https://g/4","title":"t4","state":"open"}]}`}, nil
	}}
	got, err := Lookup(context.Background(), f, [][]string{{"a"}, {"b"}}, tickets)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].State != "merged" || got[0].Repo != "/r" || got[1].URL != "https://g/2" {
		t.Fatalf("%+v", got)
	}
}

func TestLookupOneFails(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "bad" {
			return cmdrun.Result{ExitCode: 1, Stderr: "boom"}, nil
		}
		return cmdrun.Result{Stdout: `{"pull_requests":[{"ticket_gid":"42","url":"https://g/1","title":"t","state":"open"}]}`}, nil
	}}
	got, err := Lookup(context.Background(), f, [][]string{{"bad"}, {"good"}}, tickets)
	if err == nil || !strings.Contains(err.Error(), "boom") || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestLookupNothingToDo(t *testing.T) {
	f := &cmdrun.Fake{}
	if got, err := Lookup(context.Background(), f, nil, tickets); err != nil || got != nil || len(f.Recorded()) != 0 {
		t.Fatal("ran without commands")
	}
	if _, err := Lookup(context.Background(), f, [][]string{{"a"}}, nil); err != nil || len(f.Recorded()) != 0 {
		t.Fatal("ran without tickets")
	}
}
