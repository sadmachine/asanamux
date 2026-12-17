package cleanup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gittest"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/prs"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}

type fixture struct {
	c        Cleaner
	repo, wt string
}

// setup makes a checkout with a release branch on origin and a ticket
// worktree on fix/1 holding one commit, pushed.
func setup(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{repo: filepath.Join(root, "site"), wt: filepath.Join(root, "wt")}
	gittest.CloneAt(t, f.repo)
	gittest.Git(t, f.repo, "push", "-q", "origin", "main:release")
	gittest.Git(t, f.repo, "fetch", "-q", "origin")
	gittest.Git(t, f.repo, "worktree", "add", "-q", "-b", "fix/1", f.wt, "origin/release")
	gittest.Commit(t, f.wt, "fix")
	gittest.Git(t, f.wt, "push", "-q", "origin", "fix/1")
	f.wt, _ = filepath.EvalSymlinks(f.wt)
	cfg := config.Default()
	cfg.Cleanup.MergedInto = "origin/release"
	st := state.Store{Dir: t.TempDir()}
	_, _ = st.Update(func(s *state.State) error {
		s.Tickets = []state.Ticket{{ID: "1", Title: "Fix", Branch: "fix/1", Repo: f.repo, Worktree: f.wt, Profile: "default"}}
		return nil
	})
	run := cmdrun.Exec{}
	f.c = Cleaner{Cfg: cfg, Git: gitfacts.Git{Run: run}, Run: run, Store: st, Tmux: tmux.Client{Run: &cmdrun.Fake{}}}
	return f
}

func (f *fixture) merge(t *testing.T) {
	gittest.Git(t, f.wt, "push", "-q", "origin", "fix/1:release")
}

func (f *fixture) ticket(t *testing.T) state.Ticket {
	s, _ := f.c.Store.Load()
	return *s.Ticket("1")
}

func TestEligibleMergedClean(t *testing.T) {
	f := setup(t)
	f.merge(t)
	ok, why, err := f.c.Eligible(context.Background(), f.ticket(t), nil)
	if err != nil || !ok {
		t.Fatalf("%v %q %v", ok, why, err)
	}
}

func TestNotEligibleDirty(t *testing.T) {
	f := setup(t)
	f.merge(t)
	_ = os.WriteFile(filepath.Join(f.wt, "scratch.txt"), []byte("x"), 0o644)
	ok, why, _ := f.c.Eligible(context.Background(), f.ticket(t), nil)
	if ok || !strings.Contains(why, "uncommitted") {
		t.Fatalf("%v %q", ok, why)
	}
}

func TestNotEligibleUnmerged(t *testing.T) {
	f := setup(t)
	ok, why, _ := f.c.Eligible(context.Background(), f.ticket(t), nil)
	if ok || !strings.Contains(why, "not merged into origin/release") {
		t.Fatalf("%v %q", ok, why)
	}
}

func TestEligibleSquashMergedViaPR(t *testing.T) {
	f := setup(t)
	merged := []prs.PR{{TicketGID: "1", State: "merged", Repo: f.wt, URL: "https://x/1"}}
	ok, why, _ := f.c.Eligible(context.Background(), f.ticket(t), merged)
	if !ok {
		t.Fatalf("%q", why)
	}
	other := []prs.PR{{TicketGID: "2", State: "merged", Repo: f.wt}}
	if ok, _, _ := f.c.Eligible(context.Background(), f.ticket(t), other); ok {
		t.Fatal("another ticket's merge request counted")
	}
}

func TestFetchFailureBlocks(t *testing.T) {
	f := setup(t)
	f.merge(t)
	gittest.Git(t, f.repo, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	ok, why, _ := f.c.Eligible(context.Background(), f.ticket(t), nil)
	if ok || !strings.Contains(why, "fetch failed") {
		t.Fatalf("%v %q", ok, why)
	}
	removed, _, err := f.c.Archive(context.Background(), "1", nil)
	if err != nil || removed {
		t.Fatalf("%v %v", removed, err)
	}
	if _, err := os.Stat(f.wt); err != nil {
		t.Fatal("worktree removed while offline")
	}
	if !f.ticket(t).Archived {
		t.Fatal("not archived")
	}
}

func TestRemoveNeverDeletesBranch(t *testing.T) {
	f := setup(t)
	f.merge(t)
	cands, err := f.c.Candidates(context.Background(), []state.Ticket{f.ticket(t)}, nil)
	if err != nil || len(cands) != 1 || cands[0].TicketID != "1" || cands[0].Worktree != f.wt {
		t.Fatalf("%+v %v", cands, err)
	}
	if err := f.c.Remove(context.Background(), cands[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.wt); !os.IsNotExist(err) {
		t.Fatal("worktree still there")
	}
	gittest.Git(t, f.repo, "rev-parse", "--verify", "refs/heads/fix/1")
	tk := f.ticket(t)
	if !tk.Archived || tk.Worktree != "" {
		t.Fatalf("%+v", tk)
	}
}

func TestRemoveFailureKeepsTicket(t *testing.T) {
	f := setup(t)
	f.c.Cfg.Workspace.Remove = []string{"false"}
	err := f.c.Remove(context.Background(), Candidate{TicketID: "1", Worktree: f.wt})
	if err == nil || f.ticket(t).Archived {
		t.Fatalf("%v archived=%v", err, f.ticket(t).Archived)
	}
}

func TestArchiveUnmergedKeepsWorktree(t *testing.T) {
	f := setup(t)
	removed, why, err := f.c.Archive(context.Background(), "1", nil)
	if err != nil || removed || !strings.Contains(why, "not merged") {
		t.Fatalf("%v %q %v", removed, why, err)
	}
	if _, err := os.Stat(f.wt); err != nil || !f.ticket(t).Archived {
		t.Fatal("worktree gone or ticket not archived")
	}
}

func TestArchiveMergedRemovesWorktree(t *testing.T) {
	f := setup(t)
	f.merge(t)
	removed, _, err := f.c.Archive(context.Background(), "1", nil)
	if err != nil || !removed {
		t.Fatalf("%v %v", removed, err)
	}
	if _, err := os.Stat(f.wt); !os.IsNotExist(err) {
		t.Fatal("worktree still there")
	}
}

func TestCandidatesSkipArchivedAndWorktreeless(t *testing.T) {
	f := setup(t)
	f.merge(t)
	tk := f.ticket(t)
	archived, bare := tk, tk
	archived.Archived = true
	bare.Worktree = ""
	cands, _ := f.c.Candidates(context.Background(), []state.Ticket{archived, bare}, nil)
	if len(cands) != 0 {
		t.Fatalf("%+v", cands)
	}
}

// A new branch with no commits sits inside release, but holds no work yet,
// even once pushed to set its upstream.
func TestNotEligibleNewBranch(t *testing.T) {
	f := setup(t)
	wt := filepath.Join(t.TempDir(), "new")
	gittest.Git(t, f.repo, "worktree", "add", "-q", "-b", "fix/2", wt, "origin/release")
	gittest.Git(t, wt, "push", "-q", "-u", "origin", "fix/2")
	wt, _ = filepath.EvalSymlinks(wt)
	tk := state.Ticket{ID: "2", Branch: "fix/2", Repo: f.repo, Worktree: wt, Profile: "default"}
	ok, why, _ := f.c.Eligible(context.Background(), tk, nil)
	if ok || !strings.Contains(why, "no commits") {
		t.Fatalf("%v %q", ok, why)
	}
}

func TestTrackedMRNeedsVerifiedReleaseForCleanup(t *testing.T) {
	f := setup(t)
	f.c.Cfg.Profiles = []config.Profile{{Name: "default", Base: "origin/release", Steps: []config.Step{{Type: config.StepMR}, {Type: config.StepCheck, Name: "integration", After: "mr"}}}}
	tk := f.ticket(t)
	mr := state.StepState{Status: state.StatusDone, Closed: true, Links: map[string]string{".": "https://x/1"}}
	tk.Steps = map[string]state.StepState{"mr": mr}
	merged := []prs.PR{{TicketGID: tk.ID, State: "merged", Repo: f.wt, URL: mr.Links["."]}}
	check := func(want bool) {
		t.Helper()
		ok, why, err := f.c.Eligible(context.Background(), tk, merged)
		if err != nil || ok != want {
			t.Fatalf("eligible = %v, want %v: %s %v", ok, want, why, err)
		}
	}
	check(false)
	f.merge(t)
	check(false)
	tk.Steps["integration"] = state.StepState{Status: state.StatusDone}
	check(true)
	gittest.Commit(t, f.wt, "follow-up")
	check(false)
}

func TestFeedbackProtectsWorktree(t *testing.T) {
	f := setup(t)
	f.merge(t)
	ctx := context.Background()
	cand := Candidate{TicketID: "1", Worktree: f.wt}
	for _, reply := range []string{"", "Sam"} {
		st, err := f.c.Store.Update(func(s *state.State) error {
			s.Ticket("1").Feedback = &state.Feedback{Reply: reply}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if ok, _, err := f.c.Eligible(ctx, *st.Ticket("1"), nil); ok || err != nil {
			t.Fatalf("eligible %v, error %v", ok, err)
		}
		if err := f.c.Remove(ctx, cand); err == nil {
			t.Fatal("stale cleanup removed watched ticket")
		}
	}
}
