package chat

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

type env struct {
	starter  Starter
	run      *cmdrun.Fake
	worktree string
	repo     string
	creates  int
	showFail bool
}

func setup(t *testing.T, tk state.Ticket) *env {
	t.Helper()
	e := &env{worktree: t.TempDir(), repo: t.TempDir()}
	cfg := config.Default()
	cfg.Ticket.Show = []string{"show", "{id}"}
	cfg.Workspace.Create = []string{"mkwt", "{branch}"}
	cfg.Agent.Providers = map[string]config.Provider{
		"claude": {Command: []string{"claude"}, Resume: []string{"claude", "--resume", "{session_id}"}, SessionArg: []string{"--session-id", "{session_id}"}},
		"codex":  {Command: []string{"codex"}},
	}
	cfg.Profiles = []config.Profile{{Name: "p", Prompt: "Profile rules.", Env: map[string]string{"ASANA_SESSIONS_TASK": "{id}"},
		Options: []config.Option{{ID: "db", Prompt: "Sync the database."}}, Steps: []config.Step{{Type: "chat", Name: "fix"}}}}
	e.run = &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		switch c.Argv[0] {
		case "show":
			if e.showFail {
				return cmdrun.Result{ExitCode: 1, Stderr: "no token"}, nil
			}
			return cmdrun.Result{Stdout: "# Ticket " + c.Argv[1] + "\nBody text\n"}, nil
		case "mkwt":
			e.creates++
			return cmdrun.Result{Stdout: "Preparing...\n" + e.worktree + "\n"}, nil
		case "tmux":
			switch c.Argv[1] {
			case "new-window", "new-session":
				return cmdrun.Result{Stdout: "%7\n"}, nil
			}
		}
		return cmdrun.Result{}, nil
	}}
	st := state.Store{Dir: t.TempDir()}
	tk.Repo, tk.Profile = e.repo, "p"
	if _, err := st.Update(func(s *state.State) error { s.Tickets = []state.Ticket{tk}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.starter = Starter{Cfg: cfg, Store: st, Tmux: tmux.Client{Run: e.run}, Run: e.run}
	return e
}

func (e *env) respawn(t *testing.T) cmdrun.Cmd {
	t.Helper()
	var last cmdrun.Cmd
	for _, c := range e.run.Recorded() {
		if len(c.Argv) > 1 && c.Argv[1] == "respawn-pane" {
			last = c
		}
	}
	if last.Argv == nil {
		t.Fatal("no pane started")
	}
	return last
}

func flagValue(argv []string, flag, prefix string) string {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag && strings.HasPrefix(argv[i+1], prefix) {
			return strings.TrimPrefix(argv[i+1], prefix)
		}
	}
	return ""
}

func TestBuildPromptOrder(t *testing.T) {
	got := BuildPrompt("extra", "ticket", "handoff", "profile", []string{"opt1", "opt2"}, "step")
	want := "extra\n\nticket\n\nHandoff note from an earlier chat:\n\nhandoff\n\nprofile\n\nopt1\n\nopt2\n\nstep"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if got := BuildPrompt("", "ticket", "", "", nil, ""); got != "ticket" {
		t.Fatalf("empty parts kept: %q", got)
	}
}

func TestStartFixCreatesWorktreeOnce(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	ctx := context.Background()
	c1, err := e.starter.Start(ctx, StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.starter.Start(ctx, StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	if e.creates != 1 || c1.Dir != e.worktree || c1.Pane != "%7" {
		t.Fatalf("creates=%d chat=%+v", e.creates, c1)
	}
	s, _ := e.starter.Store.Load()
	tk := s.Ticket("42")
	if tk.Worktree != e.worktree || len(tk.Chats) != 2 || s.LastProvider != "codex" {
		t.Fatalf("%+v", s)
	}
	for _, c := range e.run.Recorded() {
		if c.Argv[0] == "mkwt" && (c.Dir != e.repo || c.Argv[1] != "fix/42") {
			t.Fatalf("workspace.create ran as %+v", c)
		}
	}
}

func TestStartFixNeedsBranch(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42"})
	if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "codex"}); err == nil {
		t.Fatal("want error")
	}
}

func TestStartExploreUsesRepo(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	c, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "codex", Model: "test-model", RememberModel: true, Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Dir != e.repo || e.creates != 0 {
		t.Fatalf("%+v creates=%d", c, e.creates)
	}
	argv := e.respawn(t).Argv
	if strings.Join(argv[len(argv)-5:], " ") != `codex --model test-model -c model_reasoning_effort="high"` {
		t.Fatalf("codex arguments: %q", argv)
	}
	st, err := e.starter.Store.Load()
	if err != nil || st.LastEffort != "high" || st.Ticket("42").Chats[0].Effort != "high" {
		t.Fatalf("saved effort: %+v, %v", st, err)
	}
	if st.LastModels["codex"] != "test-model" || st.Ticket("42").Chats[0].Model != "test-model" {
		t.Fatalf("saved model: %+v", st)
	}
	if flagValue(argv, "-c", "") != e.repo {
		t.Fatal("pane not started in repo")
	}
}

func TestStartRejectsBadWorkspaceOutput(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	e.worktree = "relative/path"
	if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "codex"}); err == nil {
		t.Fatal("want error")
	}
	s, _ := e.starter.Store.Load()
	if len(s.Ticket("42").Chats) != 0 || s.Ticket("42").Worktree != "" {
		t.Fatal("saved a chat after a failed worktree")
	}
}

func TestStartHostileTicket(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	hostile := "$(touch pwned) `id` ; rm -rf /\n" + strings.Repeat("x", 20*1024)
	e.run.Reply = func(orig func(cmdrun.Cmd) (cmdrun.Result, error)) func(cmdrun.Cmd) (cmdrun.Result, error) {
		return func(c cmdrun.Cmd) (cmdrun.Result, error) {
			if c.Argv[0] == "show" {
				return cmdrun.Result{Stdout: hostile}, nil
			}
			return orig(c)
		}
	}(e.run.Reply)
	c, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "codex", Extra: "$(also)"})
	if err != nil {
		t.Fatal(err)
	}
	argv := e.respawn(t).Argv
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "pwned") || strings.Contains(joined, "$(also)") || len(joined) > 2000 {
		t.Fatalf("ticket text on the command line: %q", joined[:min(len(joined), 300)])
	}
	tail := argv[len(argv)-5:]
	if strings.Join(tail, "|") != "sh|-c|"+launch+"|sh|codex" {
		t.Fatalf("launch argv %q", tail)
	}
	prompt, err := os.ReadFile(flagValue(argv, "-e", "ASANAMUX_PROMPT="))
	if err != nil || !strings.Contains(string(prompt), hostile) || !strings.HasPrefix(string(prompt), "$(also)") {
		t.Fatalf("prompt file: %v", err)
	}
	if fi, _ := os.Stat(flagValue(argv, "-e", "ASANAMUX_PROMPT=")); fi.Mode().Perm() != 0o600 {
		t.Fatal("prompt file not private")
	}
	_ = c
}

func TestStartEnv(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	argv := e.respawn(t).Argv
	for k, want := range map[string]string{"ASANAMUX_TICKET_ID=": "42", "ASANAMUX_BRANCH=": "fix/42", "ASANAMUX_WORKTREE=": e.worktree, "ASANA_SESSIONS_TASK=": "42"} {
		if got := flagValue(argv, "-e", k); got != want {
			t.Errorf("%s%q, want %q", k, got, want)
		}
	}
	if !strings.HasSuffix(flagValue(argv, "-e", "ASANAMUX_HANDOFF_FILE="), filepath.Join("tickets", "42", "handoff.md")) {
		t.Error("handoff file env")
	}
}

func TestStartPromptParts(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	dir, _ := e.starter.Store.TicketDir("42")
	_ = os.WriteFile(filepath.Join(dir, "handoff.md"), []byte("Found the cause."), 0o600)
	_, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "codex",
		Handoff: true, Options: map[string]bool{"db": true}, StepPrompt: "/fuse-dev-push"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(flagValue(e.respawn(t).Argv, "-e", "ASANAMUX_PROMPT="))
	want := "# Ticket 42\nBody text\n\nHandoff note from an earlier chat:\n\nFound the cause.\n\nProfile rules.\n\nSync the database.\n\n/fuse-dev-push"
	if string(b) != want {
		t.Fatalf("got %q", b)
	}
}

func TestStartSessionArg(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	c, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(c.SessionID) {
		t.Fatalf("session id %q", c.SessionID)
	}
	argv := e.respawn(t).Argv
	if strings.Join(argv[len(argv)-3:], " ") != "claude --session-id "+c.SessionID {
		t.Fatalf("%q", argv)
	}
}

func TestStartShowFails(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	e.showFail = true
	dir, _ := e.starter.Store.TicketDir("42")
	ctxFile := filepath.Join(dir, "context.md")
	_ = os.WriteFile(ctxFile, []byte("Saved ticket text"), 0o600)
	_, _ = e.starter.Store.Update(func(s *state.State) error { s.Ticket("42").ContextFile = ctxFile; return nil })
	if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(flagValue(e.respawn(t).Argv, "-e", "ASANAMUX_PROMPT="))
	if !strings.Contains(string(b), "Saved ticket text") || !strings.Contains(string(b), "no token") {
		t.Fatalf("%q", b)
	}
}

func TestStartUnknownProvider(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42"})
	if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "nope"}); err == nil {
		t.Fatal("want error")
	}
}

func TestResume(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Chats: []state.Chat{{ID: "c1", Kind: "fix", Provider: "claude", Model: "opus", Effort: "low", SessionID: "s-1", Dir: "/w", Pane: "%3"}}})
	c, err := e.starter.Resume(context.Background(), "42", "c1")
	if err != nil {
		t.Fatal(err)
	}
	argv := e.respawn(t).Argv
	if strings.Join(argv[len(argv)-7:], " ") != "claude --resume s-1 --model opus --effort low" || flagValue(argv, "-c", "") != "/w" || c.Pane != "%7" {
		t.Fatalf("%q %+v", argv, c)
	}
	s, _ := e.starter.Store.Load()
	if s.Ticket("42").Chats[0].Pane != "%7" {
		t.Fatal("pane not saved")
	}
}

func TestResumeNeedsSession(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Chats: []state.Chat{{ID: "c1", Provider: "codex", Dir: "/w"}}})
	if _, err := e.starter.Resume(context.Background(), "42", "c1"); err == nil {
		t.Fatal("want error")
	}
}

func TestStartAddsChatStepPrompt(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	e.starter.Cfg.Profiles[0].Steps[0].Prompt = "Commit when done."
	prompt := func(kind string) string {
		t.Helper()
		if _, err := e.starter.Start(context.Background(), StartRequest{TicketID: "42", Kind: kind, Provider: "codex", StepPrompt: "step"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(flagValue(e.respawn(t).Argv, "-e", "ASANAMUX_PROMPT="))
		return string(b)
	}
	if got := prompt(state.KindFix); !strings.HasSuffix(got, "Profile rules.\n\nCommit when done.\n\nstep") {
		t.Errorf("fix chat prompt %q", got)
	}
	if got := prompt(state.KindExplore); strings.Contains(got, "Commit when done.") {
		t.Errorf("explore chat got the fix step prompt: %q", got)
	}
}

func TestNoContextChat(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42", Branch: "fix/42"})
	file, err := HandoffFile(e.starter.Store, "42")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("Next steps"), 0600); err != nil {
		t.Fatal(err)
	}
	r := StartRequest{TicketID: "42", Kind: state.KindFix, Provider: "claude", NoContext: true, Extra: "Read this", Handoff: true, Options: map[string]bool{"db": true}, StepPrompt: "Hidden"}
	c, err := e.starter.Start(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	argv := e.respawn(t).Argv
	b, err := os.ReadFile(flagValue(argv, "-e", "ASANAMUX_PROMPT="))
	if err != nil || string(b) != "Read this\n\nHandoff note from an earlier chat:\n\nNext steps" {
		t.Fatalf("%q %v", b, err)
	}
	for _, cmd := range e.run.Recorded() {
		if cmd.Argv[0] == "show" {
			t.Fatal("fetched ticket")
		}
	}
	st, _ := e.starter.Store.Load()
	if c.SessionID == "" || len(c.Options) != 0 || c.Dir != e.worktree || st.Ticket("42").Chats[0].ID != c.ID || flagValue(argv, "-e", "ASANA_SESSIONS_TASK=") != "42" {
		t.Fatalf("%+v", c)
	}
	r.Extra, r.Handoff = "", false
	if _, err := e.starter.Start(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(e.respawn(t).Argv, " "), "$(cat") {
		t.Fatal("empty chat passed a prompt")
	}
}

func TestResumeLinked(t *testing.T) {
	e := setup(t, state.Ticket{ID: "42"})
	ctx := context.Background()
	c, err := e.starter.ResumeLinked(ctx, "42", "codex", "thread")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(e.respawn(t).Argv, " "), "asana-sessions open 42 --provider codex --session thread") {
		t.Fatal(e.respawn(t).Argv)
	}
	if _, err := e.starter.Resume(ctx, "42", c.ID); err != nil {
		t.Fatal(err)
	}
	again, err := e.starter.ResumeLinked(ctx, "42", "codex", "thread")
	st, _ := e.starter.Store.Load()
	if err != nil || again.ID != c.ID || len(st.Ticket("42").Chats) != 1 || !c.Linked {
		t.Fatalf("%+v %v", again, err)
	}
}
