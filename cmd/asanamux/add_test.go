package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	real, _ := filepath.EvalSymlinks(dir)
	return real
}

func add(t *testing.T, st state.Store, args ...string) error {
	t.Helper()
	return runAdd(context.Background(), args, st, config.Default(), cmdrun.Exec{}, &strings.Builder{})
}

func TestAddCreates(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	repo := gitRepo(t)
	if err := add(t, st, "--id", "42", "--title", "Fix nav", "--url", "https://x/42", "--branch", "update/42", "--repo", repo); err != nil {
		t.Fatal(err)
	}
	s, _ := st.Load()
	tk := s.Ticket("42")
	if tk == nil || tk.Title != "Fix nav" || tk.Branch != "update/42" || tk.Repo != repo || tk.Profile != "default" || tk.Added.IsZero() {
		t.Fatalf("%+v", tk)
	}
}

func TestAddResolvesTopLevel(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	repo := gitRepo(t)
	sub := filepath.Join(repo, "sub")
	_ = os.Mkdir(sub, 0o755)
	if err := add(t, st, "--id", "1", "--title", "t", "--repo", sub); err != nil {
		t.Fatal(err)
	}
	s, _ := st.Load()
	if s.Ticket("1").Repo != repo {
		t.Fatalf("repo = %q", s.Ticket("1").Repo)
	}
}

func TestAddIdempotentKeepsChats(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	repo := gitRepo(t)
	_ = add(t, st, "--id", "42", "--title", "Old", "--repo", repo)
	_, _ = st.Update(func(s *state.State) error {
		s.Ticket("42").Chats = []state.Chat{{ID: "c1"}}
		s.Ticket("42").Steps = map[string]state.StepState{"review": {Status: state.StatusDone}}
		return nil
	})
	if err := add(t, st, "--id", "42", "--title", "New", "--repo", repo); err != nil {
		t.Fatal(err)
	}
	s, _ := st.Load()
	if len(s.Tickets) != 1 || s.Ticket("42").Title != "New" || len(s.Ticket("42").Chats) != 1 || s.Ticket("42").Steps["review"].Status != "done" {
		t.Fatalf("%+v", s)
	}
}

func TestAddUnarchives(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	repo := gitRepo(t)
	_ = add(t, st, "--id", "42", "--title", "t", "--repo", repo)
	_, _ = st.Update(func(s *state.State) error { s.Ticket("42").Archived = true; return nil })
	_ = add(t, st, "--id", "42", "--title", "t", "--repo", repo)
	s, _ := st.Load()
	if s.Ticket("42").Archived {
		t.Fatal("still archived")
	}
}

func TestAddRejectsBadID(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	if err := add(t, st, "--id", "../x", "--title", "t", "--repo", gitRepo(t)); err == nil {
		t.Fatal("want error")
	}
	s, _ := st.Load()
	if len(s.Tickets) != 0 {
		t.Fatal("ticket saved")
	}
}

func TestAddRequiresFields(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	for _, args := range [][]string{
		{"--title", "t", "--repo", "/"},
		{"--id", "1", "--repo", "/"},
		{"--id", "1", "--title", "t"},
		{"--id", "1", "--title", "t", "--repo", "relative"},
	} {
		if err := add(t, st, args...); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestAddRequiresGitRepo(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	if err := add(t, st, "--id", "1", "--title", "t", "--repo", t.TempDir()); err == nil || !strings.Contains(err.Error(), "git") {
		t.Fatalf("err = %v", err)
	}
}

func TestAddCopiesContext(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	ctxFile := filepath.Join(t.TempDir(), "ticket.md")
	_ = os.WriteFile(ctxFile, []byte("# Ticket\nbody"), 0o644)
	if err := add(t, st, "--id", "42", "--title", "t", "--repo", gitRepo(t), "--context-file", ctxFile); err != nil {
		t.Fatal(err)
	}
	s, _ := st.Load()
	b, err := os.ReadFile(s.Ticket("42").ContextFile)
	if err != nil || string(b) != "# Ticket\nbody" {
		t.Fatalf("%q %v", b, err)
	}
	if fi, _ := os.Stat(s.Ticket("42").ContextFile); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestAddSelect(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	repo := gitRepo(t)
	for _, tc := range []struct {
		id           string
		selectTicket bool
		want         string
	}{
		{"1", false, ""},
		{"2", true, "2"},
		{"1", false, "2"},
		{"1", true, "1"},
	} {
		args := []string{"--id", tc.id, "--title", "Ticket", "--repo", repo}
		if tc.selectTicket {
			args = append(args, "--select")
		}
		if err := add(t, st, args...); err != nil {
			t.Fatal(err)
		}
		s, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		if s.PendingSelection != tc.want {
			t.Fatalf("add %v: pending selection = %q, want %q", args, s.PendingSelection, tc.want)
		}
	}
}

func TestSelectOpenTicket(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	before, err := st.Update(func(s *state.State) error {
		s.Tickets = []state.Ticket{{ID: "1", Title: "Keep me", Chats: []state.Chat{{ID: "live"}}}, {ID: "2", Archived: true}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runSelect([]string{"1"}, st); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"1", "2"}, {"../bad"}, {"2"}, {"missing"}} {
		if err := runSelect(args, st); err == nil {
			t.Fatalf("select %v succeeded", args)
		}
	}
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.PendingSelection != "1" || !reflect.DeepEqual(s.Tickets, before.Tickets) {
		t.Fatalf("unexpected state: %+v", s)
	}
}

func TestNewOnlyProtectsExistingTicket(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	args := []string{"--id", "42", "--repo", gitRepo(t), "--new-only", "--select", "--title"}
	if err := add(t, st, append(args, "original")...); err != nil {
		t.Fatal(err)
	}
	if err := add(t, st, append(args, "replacement")...); err == nil {
		t.Fatal("updated existing ticket")
	}
	s, _ := st.Load()
	if s.Ticket("42").Title != "original" || s.PendingSelection != "42" {
		t.Fatalf("%+v", s)
	}
}
