package steps

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/gittest"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

type env struct {
	r       Runner
	run     *cmdrun.Fake
	panes   map[string]tmux.PaneInfo
	replies map[string]cmdrun.Result
	wt      string
}

var profile = config.Profile{Name: "p", Labels: []config.Label{{Path: "vendor/*", Label: "xplat"}, {Path: ".", Label: "society"}},
	Steps: []config.Step{
		{Type: "chat", Name: "fix"},
		{Type: "agent", Name: "dev push", Prompt: "/fuse-dev-push for {labels}", Check: []string{"check-dev", "{branch}"}},
		{Type: "command", Name: "lint", Run: []string{"lint", "{id}"}},
		{Type: "draft", Name: "comment", Prompt: "This is a {labels} change."},
		{Type: "command", Name: "auto", Run: []string{"autorun"}, Auto: true},
	}}

func setup(t *testing.T, chats ...state.Chat) *env {
	t.Helper()
	e := &env{panes: map[string]tmux.PaneInfo{}, replies: map[string]cmdrun.Result{}, wt: t.TempDir()}
	for _, c := range chats {
		e.panes[c.Pane] = tmux.PaneInfo{}
	}
	e.run = &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "tmux" {
			switch c.Argv[1] {
			case "list-panes":
				var b strings.Builder
				for id, p := range e.panes {
					dead := "0"
					if p.Dead {
						dead = "1"
					}
					b.WriteString(id + "\t" + dead + "\t0\tasanamux-park\t\t80x24\t@1\t\t\t\n")
				}
				return cmdrun.Result{Stdout: b.String()}, nil
			case "new-window", "new-session":
				return cmdrun.Result{Stdout: "%50\n"}, nil
			}
			return cmdrun.Result{}, nil
		}
		return e.replies[c.Argv[0]], nil
	}}
	cfg := config.Default()
	cfg.Profiles = []config.Profile{profile}
	cfg.Comment.Draft = []string{"save-draft", "{id}"}
	cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"claude"}}}
	st := state.Store{Dir: t.TempDir()}
	_, _ = st.Update(func(s *state.State) error {
		s.Tickets = []state.Ticket{{ID: "42", Branch: "fix/42", Repo: t.TempDir(), Worktree: e.wt, Profile: "p", Chats: chats,
			Steps: map[string]state.StepState{"fix": {Status: "done"}}}}
		return nil
	})
	tm := tmux.Client{Run: e.run}
	e.r = Runner{Cfg: cfg, Store: st, Tmux: tm, Run: e.run, Git: gitfacts.Git{Run: e.run}, Chats: chat.Starter{Cfg: cfg, Store: st, Tmux: tm, Run: e.run}}
	return e
}

// done marks steps done.
func (e *env) done(keys ...string) {
	_, _ = e.r.Store.Update(func(s *state.State) error {
		for _, k := range keys {
			s.Ticket("42").Steps[k] = state.StepState{Status: "done"}
		}
		return nil
	})
}

func (e *env) step(t *testing.T, key string) state.StepState {
	t.Helper()
	s, _ := e.r.Store.Load()
	return s.Ticket("42").Steps[key]
}

func (e *env) calls(prefix string) []cmdrun.Cmd {
	var out []cmdrun.Cmd
	for _, c := range e.run.Recorded() {
		if strings.HasPrefix(strings.Join(c.Argv, " "), prefix) {
			out = append(out, c)
		}
	}
	return out
}

var repos = []gitfacts.Repo{{Path: "/w", Rel: "."}, {Path: "/w/vendor/x", Rel: "vendor/x"}}

func TestStepEnv(t *testing.T) {
	got := StepEnv(state.Ticket{ID: "42", Branch: "b", Worktree: "/w"}, repos, []string{"xplat", "society"}, map[string]string{"ASANAMUX_TARGET": "next"})
	want := []string{"ASANAMUX_TICKET_ID=42", "ASANAMUX_BRANCH=b", "ASANAMUX_WORKTREE=/w", "ASANAMUX_REPOS=/w\n/w/vendor/x", "ASANAMUX_LABELS=xplat, society", "ASANAMUX_TARGET=next"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestAgentPastesToLiveFixChat(t *testing.T) {
	e := setup(t, state.Chat{ID: "old", Kind: "fix", Pane: "%3"}, state.Chat{ID: "x", Kind: "explore", Pane: "%4"}, state.Chat{ID: "new", Kind: "fix", Pane: "%5"})
	pane, err := e.r.Start(context.Background(), "42", "dev push", "")
	if err != nil {
		t.Fatal(err)
	}
	load := e.calls("tmux load-buffer")
	if pane != "%5" || len(load) != 1 || cmdrun.StdinText(load[0]) != "/fuse-dev-push for " {
		t.Fatalf("pane %q, load %v", pane, load)
	}
	pasted := e.calls("tmux if-shell -F -t %5")
	if len(pasted) != 1 || !strings.Contains(strings.Join(pasted[0].Argv, " "), "paste-buffer -p -d -b asanamux-%5 -t %5") || len(e.calls("tmux send-keys -t %5 Enter")) != 1 {
		t.Fatal("not pasted and sent to the newest fix chat")
	}
	if e.step(t, "dev push").Status != "running" {
		t.Fatal("not running")
	}
}

func TestAgentStartsChatWhenNone(t *testing.T) {
	e := setup(t, state.Chat{ID: "dead", Kind: "fix", Pane: "%3"})
	e.panes["%3"] = tmux.PaneInfo{Dead: true}
	pane, err := e.r.Start(context.Background(), "42", "dev push", "")
	if err != nil {
		t.Fatal(err)
	}
	if pane != "%50" || len(e.calls("tmux load-buffer")) != 0 {
		t.Fatalf("pane %q", pane)
	}
	s, _ := e.r.Store.Load()
	chats := s.Ticket("42").Chats
	b, _ := os.ReadFile(filepath.Join(e.r.Store.Dir, "tickets", "42", "chats", chats[1].ID, "prompt.md"))
	if len(chats) != 2 || !strings.HasSuffix(string(b), "/fuse-dev-push for") {
		t.Fatalf("%d chats, prompt %q", len(chats), b)
	}
}

func TestAgentCheckCompletes(t *testing.T) {
	e := setup(t, state.Chat{ID: "c", Kind: "fix", Pane: "%5"})
	_, _ = e.r.Start(context.Background(), "42", "dev push", "")
	e.replies["check-dev"] = cmdrun.Result{ExitCode: 1}
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, true)
	if e.step(t, "dev push").Status != "running" {
		t.Fatal("finished on a failing check")
	}
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
	if n := len(e.calls("check-dev")); n != 1 {
		t.Fatalf("check ran %d times; want only on checkAgents", n)
	}
	e.replies["check-dev"] = cmdrun.Result{}
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, true)
	if e.step(t, "dev push").Status != "done" {
		t.Fatal("not done")
	}
	check := e.calls("check-dev")[1]
	if check.Dir != e.wt || check.Argv[1] != "fix/42" || !slices.Contains(check.Env, "ASANAMUX_REPOS=/w\n/w/vendor/x") {
		t.Fatalf("%+v", check)
	}
}

func TestCommandPaneExit(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   state.StepState
	}{{0, state.StepState{Status: "done"}}, {2, state.StepState{Status: "failed", Detail: "exit 2"}}} {
		e := setup(t)
		e.done("dev push")
		pane, err := e.r.Start(context.Background(), "42", "lint", "")
		if err != nil || pane != "%50" {
			t.Fatal(pane, err)
		}
		respawn := e.calls("tmux respawn-pane")
		if len(respawn) != 1 || !strings.HasSuffix(strings.Join(respawn[0].Argv, " "), "lint 42") {
			t.Fatalf("%v", respawn)
		}
		e.panes["%50"] = tmux.PaneInfo{}
		_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
		if e.step(t, "lint").Status != "running" {
			t.Fatal("finished while running")
		}
		e.panes["%50"] = tmux.PaneInfo{Dead: true, ExitStatus: tc.status}
		_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
		if got := e.step(t, "lint"); got.Status != tc.want.Status || got.Detail != tc.want.Detail {
			t.Fatalf("status %d: %+v", tc.status, got)
		}
	}
}

func TestCommandPaneGone(t *testing.T) {
	e := setup(t)
	e.done("dev push")
	_, _ = e.r.Start(context.Background(), "42", "lint", "")
	_, _ = e.r.Poll(context.Background(), "42", map[string]tmux.PaneInfo{}, repos, false)
	if got := e.step(t, "lint"); got.Status != "failed" || !strings.Contains(got.Detail, "closed") {
		t.Fatalf("%+v", got)
	}
}

func TestDraftSavesAndBadges(t *testing.T) {
	e := setup(t, state.Chat{ID: "c", Kind: "fix", Pane: "%5"})
	e.done("dev push", "lint")
	if _, err := e.r.Start(context.Background(), "42", "comment", ""); err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(e.r.Store.Dir, "tickets", "42", "draft.md")
	sent := cmdrun.StdinText(e.calls("tmux load-buffer")[0])
	if !strings.Contains(sent, "This is a  change.") || !strings.Contains(sent, draft) {
		t.Fatalf("prompt %q", sent)
	}
	if saved, err := e.r.Poll(context.Background(), "42", e.panes, repos, false); err != nil || saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	if len(e.calls("save-draft")) != 0 {
		t.Fatal("saved before the agent wrote the file")
	}
	_ = os.WriteFile(draft, []byte("@PM on dev and branch!"), 0o600)
	if saved, err := e.r.Poll(context.Background(), "42", e.panes, repos, false); err != nil || !saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	save := e.calls("save-draft")
	if len(save) != 1 || cmdrun.StdinText(save[0]) != "@PM on dev and branch!" || save[0].Argv[1] != "42" {
		t.Fatalf("%v", save)
	}
	s, _ := e.r.Store.Load()
	if s.Ticket("42").Steps["comment"].Status != "done" || !s.Ticket("42").Draft {
		t.Fatalf("%+v", s.Ticket("42"))
	}
	if _, err := os.Stat(draft); !os.IsNotExist(err) {
		t.Fatal("draft file kept after saving")
	}
}

func TestDraftCommandFails(t *testing.T) {
	e := setup(t, state.Chat{ID: "c", Kind: "fix", Pane: "%5"})
	e.done("dev push", "lint")
	_, _ = e.r.Start(context.Background(), "42", "comment", "")
	draft := filepath.Join(e.r.Store.Dir, "tickets", "42", "draft.md")
	_ = os.WriteFile(draft, []byte("text"), 0o600)
	e.replies["save-draft"] = cmdrun.Result{ExitCode: 1, Stderr: "asanamate: draft: a draft already exists for 42\nmore"}
	if saved, err := e.r.Poll(context.Background(), "42", e.panes, repos, false); err != nil || saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	got := e.step(t, "comment")
	if got.Status != "failed" || got.Detail != "asanamate: draft: a draft already exists for 42" {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(draft); err != nil {
		t.Fatal("draft file removed after a failed save")
	}
}

func TestDraftStartClearsOldFile(t *testing.T) {
	e := setup(t, state.Chat{ID: "c", Kind: "fix", Pane: "%5"})
	e.done("dev push", "lint")
	dir, _ := e.r.Store.TicketDir("42")
	_ = os.WriteFile(filepath.Join(dir, "draft.md"), []byte("stale"), 0o600)
	_, _ = e.r.Start(context.Background(), "42", "comment", "")
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
	if len(e.calls("save-draft")) != 0 {
		t.Fatal("saved a stale draft")
	}
}

func TestStartAcknowledgesReply(t *testing.T) {
	e := setup(t)
	_, _ = e.r.Store.Update(func(s *state.State) error {
		s.Ticket("42").Feedback = &state.Feedback{CommentID: "c1", Reply: "Victoria"}
		return nil
	})
	if _, err := e.r.Start(context.Background(), "42", "dev push", ""); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.r.Store.Load(); s.Ticket("42").Feedback != nil {
		t.Fatalf("reply not acknowledged: %+v", s.Ticket("42").Feedback)
	}
}

func TestAutoStepStarts(t *testing.T) {
	e := setup(t)
	_, _ = e.r.Store.Update(func(s *state.State) error {
		s.Ticket("42").Steps = map[string]state.StepState{"fix": {Status: "done"}, "dev push": {Status: "done"}, "lint": {Status: "done"}, "comment": {Status: "skipped"}}
		s.Ticket("42").Feedback = &state.Feedback{}
		return nil
	})
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
	if len(e.calls("tmux respawn-pane")) != 0 {
		t.Fatal("auto step started while waiting for feedback")
	}
	_, _ = e.r.Store.Update(func(s *state.State) error { s.Ticket("42").Feedback = nil; return nil })
	_, _ = e.r.Poll(context.Background(), "42", e.panes, repos, false)
	if len(e.calls("tmux respawn-pane")) != 1 || e.step(t, "auto").Status != "running" {
		t.Fatalf("auto step not started: %+v", e.step(t, "auto"))
	}
}

func TestPromptPlaceholders(t *testing.T) {
	got := expandText("A {labels} change on {branch} for {id}", state.Ticket{ID: "42", Branch: "b"}, []string{"xplat", "society"})
	if got != "A xplat, society change on b for 42" {
		t.Fatalf("%q", got)
	}
}

func TestStartRejectsUnavailable(t *testing.T) {
	e := setup(t)
	if _, err := e.r.Start(context.Background(), "42", "comment", ""); err == nil {
		t.Fatal("started a pending step")
	}
	if _, err := e.r.Start(context.Background(), "42", "nope", ""); err == nil {
		t.Fatal("started an unknown step")
	}
}

var mrStep = config.Step{Type: "mr", Targets: []string{"next", "release"}, Create: []string{"glab", "mr", "create", "--source-branch", "{branch}", "--target-branch", "{target}"}}

func mrTicket(e *env) ticket {
	s, _ := e.r.Store.Load()
	return ticket{t: *s.Ticket("42"), p: profile, repos: []gitfacts.Repo{
		{Path: "/w", Rel: ".", Commits: []gitfacts.Commit{{SHA: "a"}}},
		{Path: "/w/vendor/x", Rel: "vendor/x", Commits: []gitfacts.Commit{{SHA: "b"}}},
	}}
}

func TestMRCreatesPerRepo(t *testing.T) {
	e := setup(t)
	e.replies["glab"] = cmdrun.Result{Stdout: "Creating merge request...\nhttps://gitlab/x/-/merge_requests/1\n"}
	if _, err := e.r.start(context.Background(), mrTicket(e), mrStep, "next"); err != nil {
		t.Fatal(err)
	}
	calls := e.calls("glab")
	if len(calls) != 2 || calls[0].Dir != "/w" || calls[1].Dir != "/w/vendor/x" {
		t.Fatalf("%+v", calls)
	}
	if strings.Join(calls[0].Argv, " ") != "glab mr create --source-branch fix/42 --target-branch next" || !slices.Contains(calls[0].Env, "ASANAMUX_TARGET=next") {
		t.Fatalf("%q %q", calls[0].Argv, calls[0].Env)
	}
	got := e.step(t, "mr")
	if got.Status != "running" || got.Links["."] != "https://gitlab/x/-/merge_requests/1" || got.Links["vendor/x"] == "" {
		t.Fatalf("%+v", got)
	}
}

func TestMRPartialFailureRetriesOnlyFailed(t *testing.T) {
	e := setup(t)
	e.run.Reply = func(orig func(cmdrun.Cmd) (cmdrun.Result, error)) func(cmdrun.Cmd) (cmdrun.Result, error) {
		return func(c cmdrun.Cmd) (cmdrun.Result, error) {
			if c.Argv[0] == "glab" && c.Dir == "/w/vendor/x" {
				return cmdrun.Result{ExitCode: 1, Stdout: "creating MR", Stderr: "403 Forbidden\n\x1b[31mdetails\x1b[0m https://user:secret@example.org/repo"}, nil
			}
			if c.Argv[0] == "glab" {
				return cmdrun.Result{Stdout: "https://gitlab/site/1\n"}, nil
			}
			return orig(c)
		}
	}(e.run.Reply)
	if _, err := e.r.start(context.Background(), mrTicket(e), mrStep, "next"); err == nil {
		t.Fatal("want error")
	}
	got := e.step(t, "mr")
	if got.Status != "failed" || got.Links["."] != "https://gitlab/site/1" || !strings.Contains(got.Detail, "vendor/x: 403 Forbidden") {
		t.Fatalf("%+v", got)
	}
	for _, want := range []string{"vendor/x", "exit 1", "creating MR", "403 Forbidden\ndetails"} {
		if !strings.Contains(got.MROutput, want) {
			t.Fatalf("missing %q in %q", want, got.MROutput)
		}
	}
	if got.MRTarget != "next" || strings.Contains(got.MROutput, "secret") || strings.Contains(got.MROutput, "\x1b") {
		t.Fatalf("%+v", got)
	}
	tk := mrTicket(e)
	e.run.Reply = func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: "https://gitlab/vendor/x/2"}, nil
	}
	if _, err := e.r.start(context.Background(), tk, mrStep, "next"); err != nil {
		t.Fatal(err)
	}
	if retry := e.step(t, "mr"); retry.MROutput != "" || retry.MRTarget != "" || len(retry.Links) != 2 {
		t.Fatalf("%+v", retry)
	}
	n := 0
	for _, c := range e.calls("glab") {
		if c.Dir == "/w" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("site MR created %d times", n)
	}
}

func TestMRPushRecovery(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("LC_ALL", "C")
	for _, mode := range []string{"behind", "diverged", "conflict", "dirty", "wrong branch", "retry limit"} {
		t.Run(mode, func(t *testing.T) {
			e := setup(t)
			e.r.Run = cmdrun.Exec{}
			dir := e.wt
			gittest.CloneAt(t, dir)
			git := func(args ...string) string { return gittest.Git(t, dir, args...) }
			git("config", "user.name", "Test")
			git("config", "user.email", "test@example.com")
			git("checkout", "-qb", "fix/42")
			gittest.Commit(t, dir, "remote")
			remote := strings.TrimSpace(git("rev-parse", "HEAD"))
			git("push", "-q", "origin", "fix/42")
			git("reset", "--hard", "HEAD~1")
			switch mode {
			case "diverged":
				gittest.Commit(t, dir, "local")
			case "conflict", "dirty":
				if err := os.WriteFile(filepath.Join(dir, "remote.txt"), []byte("local"), 0644); err != nil {
					t.Fatal(err)
				}
				if mode == "conflict" {
					git("add", ".")
					git("commit", "-qm", "local")
				}
			case "wrong branch":
				git("checkout", "-qb", "other")
			}
			head, status := strings.TrimSpace(git("rev-parse", "HEAD")), git("status", "--porcelain")
			tk := mrTicket(e)
			tk.repos = []gitfacts.Repo{{Path: dir, Rel: "."}}
			step := mrStep
			step.Create = []string{"sh", "-c", `git push origin HEAD:fix/42 && echo https://gitlab/mr/1`}
			if mode == "retry limit" {
				step.Create = []string{"sh", "-c", `echo attempt >> .git/attempts
echo '! [rejected] HEAD -> fix/42 (fetch first)' >&2
exit 1`}
			}
			err := e.r.mr(context.Background(), tk, step, "next")
			if mode == "retry limit" {
				attempts, readErr := os.ReadFile(filepath.Join(dir, ".git", "attempts"))
				if err == nil || readErr != nil || string(attempts) != "attempt\nattempt\n" {
					t.Fatalf("attempts %q, read error %v, MR error %v", attempts, readErr, err)
				}
				return
			}
			if mode == "behind" || mode == "diverged" {
				if err != nil || e.step(t, "mr").Links["."] != "https://gitlab/mr/1" {
					t.Fatalf("MR failed: %v", err)
				}
				for _, commit := range []string{head, remote} {
					git("merge-base", "--is-ancestor", commit, "origin/fix/42")
				}
			} else if err == nil || !strings.Contains(e.step(t, "mr").MROutput, "Automatic recovery") ||
				strings.TrimSpace(git("rev-parse", "HEAD")) != head || git("status", "--porcelain") != status {
				t.Fatalf("unsafe recovery: %+v", e.step(t, "mr"))
			}
		})
	}
}

func TestMRRejectsUnknownTarget(t *testing.T) {
	e := setup(t)
	if _, err := e.r.start(context.Background(), mrTicket(e), mrStep, "main"); err == nil || len(e.calls("glab")) != 0 {
		t.Fatal("ran with an unlisted target")
	}
}

func TestMRWaitsForClosureThenRelease(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e := setup(t)
	ctx := context.Background()
	e.r.Run = cmdrun.Exec{}
	e.r.Git = gitfacts.Git{Run: e.r.Run}
	example, err := config.Load("../../examples/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	fuse, _ := example.Profile("fuse")
	e.r.Cfg.Profiles = []config.Profile{{Name: "p", Base: fuse.Base, Repos: []string{"vendor/x"}, Steps: []config.Step{{Type: "review"}, mrStep, fuse.Steps[5]}}}
	p, _ := e.r.Cfg.Profile("p")
	nested := filepath.Join(e.wt, "vendor/x")
	origins := map[string]string{}
	var reviewed []string
	for _, path := range []string{e.wt, nested} {
		origins[path] = gittest.CloneAt(t, path)
		gittest.Git(t, path, "push", "-q", "origin", "main:release")
		gittest.Git(t, path, "checkout", "-qb", "fix/42")
		gittest.Commit(t, path, "fix")
		reviewed = append(reviewed, strings.TrimSpace(gittest.Git(t, path, "rev-parse", "HEAD")))
		gittest.Git(t, path, "push", "-q", "origin", "fix/42:next")
	}
	// Legacy tickets recorded creation as done.
	_, err = e.r.Store.Update(func(s *state.State) error {
		tk := s.Ticket("42")
		tk.Reviewed = reviewed
		tk.Steps["review"] = state.StepState{Status: state.StatusDone}
		tk.Steps["mr"] = state.StepState{Status: state.StatusDone, Links: map[string]string{".": "a", "vendor/x": "b"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		read := func() []gitfacts.Repo {
			repos, err := e.r.Git.Touched(ctx, e.wt, "fix/42", p.Base, p.Repos)
			if err != nil {
				t.Fatal(err)
			}
			return repos
		}
		if _, err := e.r.Poll(ctx, "42", nil, read(), true); err != nil {
			t.Fatal(err)
		}
		s, err := e.r.Store.Load()
		if err != nil {
			t.Fatal(err)
		}
		v := workflow.Evaluate(p, *s.Ticket("42"), workflow.Facts{Repos: read()})
		if v.Stage != want || len(v.Steps) != 3 || v.Steps[2].Hidden || (want == "") != (v.Group == workflow.DoneGroup) {
			t.Fatalf("want stage %q, got %+v", want, v)
		}
	}
	e.r.PRs = []prs.PR{{TicketGID: "42", URL: "a", State: "merged"}, {TicketGID: "99", URL: "b", State: "closed"}}
	check("mr")
	e.r.PRs[1] = prs.PR{TicketGID: "42", URL: "b", State: "draft"}
	check("mr")
	e.r.PRs[1].State = "closed"
	check("release")
	// Advance only the bare origins so verification must fetch each repo.
	gittest.Git(t, origins[e.wt], "update-ref", "refs/heads/release", "refs/heads/next")
	check("release")
	gittest.Git(t, origins[nested], "update-ref", "refs/heads/release", "refs/heads/next")
	check("")
	e.r.PRs[1].State = "open"
	check("mr")
}

func TestAutoCheckRecoversFromSavedFailure(t *testing.T) {
	e := setup(t)
	e.r.Cfg.Profiles[0].Steps = []config.Step{{Type: "check", Name: "release", Auto: true, Check: []string{"probe"}}}
	_, err := e.r.Store.Update(func(s *state.State) error {
		s.Ticket("42").Steps["release"] = state.StepState{Status: state.StatusFailed, Detail: "offline"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	poll := func(code int, wantStatus, wantDetail string) {
		t.Helper()
		e.replies["probe"] = cmdrun.Result{ExitCode: code, Stderr: "unreachable\r\ndetails"}
		if _, err := e.r.Poll(context.Background(), "42", nil, nil, true); err != nil {
			t.Fatal(err)
		}
		if got := e.step(t, "release"); got.Status != wantStatus || got.Detail != wantDetail {
			t.Fatalf("exit %d: %+v", code, got)
		}
	}
	poll(2, state.StatusRunning, "unreachable")
	poll(1, state.StatusRunning, "")
	poll(2, state.StatusRunning, "unreachable")
	poll(0, state.StatusDone, "")
}

func TestCheckExitStatusAndRetry(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.r.Cfg.Profiles[0].Steps = []config.Step{{Type: "check", Name: "ready", Check: []string{"probe", "{branch}"}}}
	start := func() {
		t.Helper()
		if pane, err := e.r.Start(ctx, "42", "ready", ""); err != nil || pane != "" {
			t.Fatalf("pane %q, error %v", pane, err)
		}
	}
	e.replies["probe"] = cmdrun.Result{ExitCode: 1}
	start()
	if got := e.step(t, "ready"); got.Status != state.StatusRunning {
		t.Fatalf("exit 1: %+v", got)
	}
	if _, err := e.r.Poll(ctx, "42", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if calls := e.calls("probe"); len(calls) != 1 || calls[0].Dir != e.wt || calls[0].Argv[1] != "fix/42" {
		t.Fatalf("calls after fast poll: %+v", calls)
	}
	e.replies["probe"] = cmdrun.Result{ExitCode: 2, Stderr: "unreachable\ndetails"}
	if _, err := e.r.Poll(ctx, "42", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := e.step(t, "ready"); got.Status != state.StatusFailed || got.Detail != "unreachable" {
		t.Fatalf("exit 2: %+v", got)
	}
	e.replies["probe"] = cmdrun.Result{}
	start()
	if got := e.step(t, "ready"); got.Status != state.StatusDone || got.Detail != "" {
		t.Fatalf("exit 0: %+v", got)
	}
}

func TestMRFailureAfterGitDestination(t *testing.T) {
	e := setup(t)
	e.replies["glab"] = cmdrun.Result{ExitCode: 1, Stderr: "To gitlab.example:team/repo.git\n ! [rejected] fix/42 (non-fast-forward)\nerror: failed to push some refs"}
	_, err := e.r.start(context.Background(), mrTicket(e), mrStep, "next")
	got := e.step(t, "mr")
	if err == nil || !strings.Contains(got.Detail, "[rejected]") || !strings.Contains(got.MROutput, "error: failed to push") {
		t.Fatalf("%+v", got)
	}
}

func TestPushReviewedPinsConfirmedCommits(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e := setup(t)
	e.r.Git = gitfacts.Git{Run: cmdrun.Exec{}}
	e.r.Run = cmdrun.Exec{}
	gittest.CloneAt(t, e.wt)
	gittest.Git(t, e.wt, "checkout", "-qb", "fix/42")
	gittest.Commit(t, e.wt, "first")
	ctx := context.Background()
	tk, err := e.r.load(ctx, "42")
	if err != nil {
		t.Fatal(err)
	}
	push := func() error { return e.r.PushReviewed(ctx, "42", "fix/42", tk.repos) }
	if push() == nil {
		t.Fatal("pushed unreviewed commit")
	}
	sha := tk.repos[0].Commits[0].SHA
	_, err = e.r.Store.Update(func(s *state.State) error { s.Ticket("42").Reviewed = []string{sha}; return nil })
	if err != nil {
		t.Fatal(err)
	}
	gittest.Commit(t, e.wt, "second")
	if push() == nil {
		t.Fatal("pushed changed branch")
	}
	gittest.Git(t, e.wt, "reset", "--hard", sha)
	if err := push(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gittest.Git(t, e.wt, "rev-parse", "origin/fix/42")); got != sha {
		t.Fatal(got)
	}
}

func TestFollowupMRAfterClosureResetsDependentChecks(t *testing.T) {
	e := setup(t)
	tk := mrTicket(e)
	tk.p.Steps = []config.Step{mrStep, {Type: "check", Name: "release", After: "mr"}}
	tk.t.Steps["mr"] = state.StepState{Status: "done", Closed: true, Links: map[string]string{".": "old"}}
	e.done("release")
	e.replies["glab"] = cmdrun.Result{Stdout: "https://gitlab/new"}
	if err := e.r.mr(context.Background(), tk, mrStep, "next"); err != nil {
		t.Fatal(err)
	}
	if got := e.step(t, "mr"); got.Links["."] != "https://gitlab/new" || got.Closed || got.Status != "running" || e.step(t, "release").Status != "" {
		t.Fatal(got)
	}
}

func TestPushReviewedChecksEveryRepoBeforePublishing(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e := setup(t)
	e.r.Run = cmdrun.Exec{}
	e.r.Git = gitfacts.Git{Run: e.r.Run}
	e.r.Cfg.Profiles = []config.Profile{{Name: "p", Repos: []string{"vendor/x"}}}
	nested := filepath.Join(e.wt, "vendor/x")
	var reviewed []string
	for _, dir := range []string{e.wt, nested} {
		gittest.CloneAt(t, dir)
		gittest.Git(t, dir, "checkout", "-qb", "fix/42")
		gittest.Commit(t, dir, "initial")
		gittest.Git(t, dir, "push", "-q", "origin", "fix/42")
		gittest.Commit(t, dir, "second-"+filepath.Base(dir))
		reviewed = append(reviewed, strings.TrimSpace(gittest.Git(t, dir, "rev-parse", "HEAD")))
	}
	ctx := context.Background()
	tk, err := e.r.load(ctx, "42")
	if err != nil {
		t.Fatal(err)
	}
	if ReviewedPush(tk.repos, reviewed[:1]) {
		t.Fatal("accepted incomplete review")
	}
	_, err = e.r.Store.Update(func(s *state.State) error { s.Ticket("42").Reviewed = reviewed; return nil })
	if err != nil {
		t.Fatal(err)
	}
	origin := strings.TrimSpace(gittest.Git(t, nested, "remote", "get-url", "origin"))
	gittest.Git(t, origin, "update-ref", "-d", "refs/heads/fix/42")
	if err := e.r.PushReviewed(ctx, "42", "fix/42", tk.repos); err == nil || !strings.Contains(err.Error(), "origin changed") {
		t.Fatal(err)
	}
	if strings.Contains(gittest.Git(t, e.wt, "ls-remote", "origin", "refs/heads/fix/42"), reviewed[0]) {
		t.Fatal("published before preflight finished")
	}
}

func TestFollowUpDraftRemembersStartingTips(t *testing.T) {
	e := setup(t, state.Chat{ID: "c", Kind: "fix", Pane: "%5"})
	e.done("comment")
	tk := mrTicket(e)
	step := profile.Steps[3]
	ctx := context.Background()
	if _, err := e.r.start(ctx, tk, step, ""); err != nil {
		t.Fatal(err)
	}
	if prompt := cmdrun.StdinText(e.calls("tmux load-buffer")[0]); !strings.Contains(prompt, "follow-up") {
		t.Fatal(prompt)
	}
	file, err := e.r.draftFile("42")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("Updated on dev"), 0600); err != nil {
		t.Fatal(err)
	}
	tk.repos[0].Commits = append(tk.repos[0].Commits, gitfacts.Commit{SHA: "new"})
	if saved, err := e.r.Poll(ctx, "42", e.panes, tk.repos, false); err != nil || !saved {
		t.Fatal(saved, err)
	}
	if got := e.step(t, "comment"); got.Status != "done" || got.Tips["."] != "a" || got.Tips["vendor/x"] != "b" {
		t.Fatal(got)
	}
}
