package suspend

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/tmuxtest"
	"github.com/sadmachine/asanamux/internal/workflow"
)

type env struct {
	*tmuxtest.World
	m     Manager
	dir   string
	clock time.Duration // how far Now is ahead
}

func setup(t *testing.T, tickets ...state.Ticket) *env {
	t.Helper()
	w, _, _ := tmuxtest.New(t)
	e := &env{World: w, dir: t.TempDir()}
	e.m = Manager{Cfg: w.Config(), Store: tmuxtest.Store(t, tickets...), Tmux: w.Tmux, Run: w, Self: "/bin/asanamux",
		Now: func() time.Time { return time.Now().Add(e.clock) }}
	return e
}

// park starts argv in a parked pane, parked age ago, and tags it.
func (e *env) park(t *testing.T, age time.Duration, kind, ticket string, argv ...string) string {
	t.Helper()
	p, err := e.Tmux.NewParkedPane(t.Context(), tmux.PaneSpec{Dir: e.dir, Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	e.ParkedSince(t, p, age)
	if err := e.Tmux.SetOptions(t.Context(), tmux.PaneOption(p, tmux.KindOption, kind), tmux.PaneOption(p, tmux.TicketOption, ticket)); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) reader(t *testing.T, age time.Duration, ticket string) string {
	t.Helper()
	p := e.park(t, age, tmux.KindReader, ticket, "reader", ticket)
	tmuxtest.Wait(t, "reader", func() bool { return strings.Contains(e.Text(t, p), "reader "+ticket) })
	return p
}

// chat parks a chat for ticket and stores it.
func (e *env) chat(t *testing.T, age time.Duration, ticket, session string) string {
	t.Helper()
	p := e.park(t, age, "", "", "agent")
	tmuxtest.Wait(t, "agent", func() bool { return strings.Contains(e.Text(t, p), "❯") })
	_, err := e.m.Store.Update(func(s *state.State) error {
		tk := s.Ticket(ticket)
		tk.Chats = append(tk.Chats, state.Chat{ID: "c" + p, Kind: "fix", Provider: "claude", SessionID: session, Dir: e.dir, Pane: p})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) hunk(t *testing.T, age time.Duration, ticket, sha string) string {
	t.Helper()
	p := e.park(t, age, tmux.KindHunk, ticket, "hunk", "show", sha)
	if err := e.Tmux.SetOptions(t.Context(), tmux.PaneOption(p, tmux.RepoOption, e.dir), tmux.PaneOption(p, tmux.CommitOption, sha)); err != nil {
		t.Fatal(err)
	}
	tmuxtest.Wait(t, "hunk", func() bool { return strings.Contains(e.Text(t, p), "hunk show") })
	return p
}

func (e *env) sweep(t *testing.T, groups map[string]workflow.Group) {
	t.Helper()
	if _, err := e.m.Sweep(t.Context(), groups); err != nil {
		t.Fatal(err)
	}
}

// suspended lists which of panes hold placeholders.
func (e *env) suspended(t *testing.T, panes ...string) []string {
	t.Helper()
	all := e.Panes(t)
	return slices.DeleteFunc(slices.Clone(panes), func(p string) bool { return !all[p].Suspended() })
}

var done = map[string]workflow.Group{"1": workflow.DoneGroup, "2": workflow.DoneGroup}

const old = 3 * time.Hour

func TestEligibility(t *testing.T) {
	for name, tc := range map[string]struct {
		pane func(*testing.T, *env) string
		want bool
	}{
		"reader": {func(t *testing.T, e *env) string { return e.reader(t, old, "1") }, true},
		"reader from an older asanamux": {func(t *testing.T, e *env) string {
			p := e.reader(t, old, "1")
			_ = e.Tmux.SetOptions(t.Context(), tmux.PaneOption(p, tmux.KindOption, ""), tmux.PaneOption(p, tmux.TicketOption, ""), tmux.PaneOption(p, tmux.ReaderOption, "1"))
			return p
		}, true},
		"reader with an open comment": {func(t *testing.T, e *env) string {
			p := e.park(t, old, tmux.KindReader, "1", "sh", "-c", `printf '\033[?25lctrl+s submit  ctrl+d save draft  esc cancel'; exec sleep 600`)
			tmuxtest.Wait(t, "composer", func() bool { return strings.Contains(e.Text(t, p), "save draft") })
			return p
		}, false},
		"reader in an editor": {func(t *testing.T, e *env) string { return e.park(t, old, tmux.KindReader, "1", "sleep", "600") }, false},
		"draft editor":        {func(t *testing.T, e *env) string { return e.park(t, old, tmux.KindDraft, "1", "draft", "1") }, false},
		"manual split":        {func(t *testing.T, e *env) string { return e.park(t, old, "", "", "sleep", "600") }, false},
		"archived":            {func(t *testing.T, e *env) string { return e.reader(t, old, "9") }, false},
		"step": {func(t *testing.T, e *env) string {
			p := e.park(t, old, "", "", "sleep", "600")
			_, _ = e.m.Store.Update(func(s *state.State) error {
				s.Ticket("1").Steps = map[string]state.StepState{"lint": {Status: state.StatusRunning, Pane: p}}
				return nil
			})
			return p
		}, false},
		"finished step": {func(t *testing.T, e *env) string {
			p := e.park(t, old, "", "", "true")
			tmuxtest.Wait(t, "exit", func() bool { return e.Panes(t)[p].Dead })
			return p
		}, false},
		"hunk": {func(t *testing.T, e *env) string {
			p := e.hunk(t, old, "1", "abc")
			e.SetHunks(tmuxtest.Window{Pane: p, Revision: "abc"})
			return p
		}, true},
		"hunk with notes": {func(t *testing.T, e *env) string {
			p := e.hunk(t, old, "1", "abc")
			e.SetHunks(tmuxtest.Window{Pane: p, Revision: "abc", Notes: 1})
			return p
		}, false},
		"hunk on another commit": {func(t *testing.T, e *env) string {
			p := e.hunk(t, old, "1", "abc")
			e.SetHunks(tmuxtest.Window{Pane: p, Revision: "def"})
			return p
		}, false},
		"hunk that does not answer": {func(t *testing.T, e *env) string { return e.hunk(t, old, "1", "abc") }, false},
		"idle chat":                 {chatIn("idle", "s1"), true},
		"completed chat":            {chatIn("completed", "s1"), true},
		"working chat":              {chatIn("working", "s1"), false},
		"waiting chat":              {chatIn("waiting", "s1"), false},
		"unknown chat":              {chatIn("dreaming", "s1"), false},
		"chat on another session":   {chatIn("idle", "s2"), false},
		"chat without a session": {func(t *testing.T, e *env) string {
			e.SetAgents(tmuxtest.Agent{Dir: e.dir, State: "idle", Provider: "claude"})
			return e.chat(t, old, "1", "")
		}, false},
		"chat without a resume command": {func(t *testing.T, e *env) string {
			e.m.Cfg.Agent.Providers = nil
			return chatIn("idle", "s1")(t, e)
		}, false},
		"chat with a typed prompt": {func(t *testing.T, e *env) string {
			p := chatIn("idle", "s1")(t, e)
			e.Keys(t, p, "-l", "half a thought")
			tmuxtest.Wait(t, "typing", func() bool { return strings.Contains(e.Text(t, p), "thought") })
			return p
		}, false},
		"just parked": {func(t *testing.T, e *env) string { return e.reader(t, 10*time.Second, "1") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, state.Ticket{ID: "1"}, state.Ticket{ID: "9", Archived: true})
			p := tc.pane(t, e)
			pid := e.Format(t, p, "#{pane_pid}")
			e.sweep(t, map[string]workflow.Group{"1": workflow.Waiting})
			if got := len(e.suspended(t, p)) == 1; got != tc.want {
				t.Fatalf("suspended %v, want %v", got, tc.want)
			}
			if same := e.Format(t, p, "#{pane_pid}") == pid; same == tc.want {
				t.Fatalf("process kept %v", same)
			}
		})
	}
}

func chatIn(agentState, session string) func(*testing.T, *env) string {
	return func(t *testing.T, e *env) string {
		e.SetAgents(tmuxtest.Agent{Dir: e.dir, State: agentState, Provider: "claude", Session: session})
		return e.chat(t, old, "1", "s1")
	}
}

func TestVisiblePaneStays(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	p := e.reader(t, old, "1")
	was := e.Panes(t)[p]
	work := ""
	for id, info := range e.Panes(t) {
		if info.Session == tmux.Main {
			work = id
		}
	}
	// The pane comes on screen after it was found eligible.
	if err := e.Tmux.Swap(t.Context(), work, p); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.Tmux.Suspend(t.Context(), p, was, tmux.PaneSpec{Argv: []string{"sleep", "600"}}, time.Now()); ok || err != nil {
		t.Fatalf("suspended a visible pane: %v", err)
	}
}

func TestLimits(t *testing.T) {
	groups := map[string]workflow.Group{"1": workflow.DoneGroup, "2": workflow.NeedsYou, "3": workflow.WaitingFeedback}
	e := setup(t, state.Ticket{ID: "1"}, state.Ticket{ID: "2"}, state.Ticket{ID: "3"})
	oldest, older := e.reader(t, 5*time.Hour, "1"), e.reader(t, 4*time.Hour, "1")
	needs, recent := e.reader(t, 6*time.Hour, "2"), e.reader(t, time.Hour, "1")
	waiting := e.reader(t, 2*time.Minute, "3")
	manual := e.park(t, old, "", "", "sleep", "600")
	all := []string{oldest, older, needs, recent, waiting, manual}
	check := func(after time.Duration, most int, want ...string) {
		t.Helper()
		e.m.Cfg.Suspend.After.Duration, e.m.Cfg.Suspend.MaxRunning = after, most
		e.sweep(t, groups)
		if got := e.suspended(t, all...); !slices.Equal(got, want) {
			t.Fatalf("after %v, max %d: suspended %v, want %v of %v", after, most, got, want, all)
		}
	}
	check(0, 0)
	// Waiting tickets go first, and make room under max_running.
	check(0, 5, waiting)
	// Then the oldest pane of a ticket that needs nothing.
	check(0, 4, oldest, waiting)
	// Age never reaches a ticket that needs you.
	check(2*time.Hour, 0, oldest, older, waiting)
	// The cap does, last; the manual split may exceed it.
	check(0, 1, oldest, older, needs, recent, waiting)
	if e.Panes(t)[manual].Dead {
		t.Fatal("manual split closed")
	}
}

func TestPasteRestartsParkedTime(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	p := chatIn("idle", "s1")(t, e)
	was := e.Panes(t)[p]
	if err := e.Tmux.Paste(t.Context(), p, "do it", true); err != nil {
		t.Fatal(err)
	}
	// The agent source may still say idle.
	e.sweep(t, map[string]workflow.Group{"1": workflow.Waiting})
	ok, err := e.Tmux.Suspend(t.Context(), p, was, tmux.PaneSpec{Argv: []string{"sleep", "600"}}, time.Now())
	if ok || err != nil || len(e.suspended(t, p)) != 0 {
		t.Fatalf("lost a sent prompt: %v", err)
	}
}

func TestRestoreInPlace(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	e.SetAgents(tmuxtest.Agent{Dir: e.dir, State: "completed", Provider: "claude", Session: "s1"})
	reader, hunk, chat := e.reader(t, old, "1"), e.hunk(t, old, "1", "abc"), e.chat(t, old, "1", "s1")
	e.SetHunks(tmuxtest.Window{Pane: hunk, Revision: "abc"})
	all := []string{reader, hunk, chat}
	e.clock = -3 * time.Hour
	for _, p := range all {
		e.ParkedSince(t, p, 2*old)
	}
	e.sweep(t, done)
	e.clock = 0
	if got := e.suspended(t, all...); len(got) != 3 || e.Panes(t)[chat].AgentState != "completed" {
		t.Fatalf("suspended %v", got)
	}
	if err := e.m.Redraw(t.Context(), chat, Text(e.Panes(t)[chat], "claude", e.m.Now())); err != nil {
		t.Fatal(err)
	}
	tmuxtest.Wait(t, "placeholder", func() bool { return strings.Contains(e.Text(t, chat), "claude suspended 3h ago · enter to resume") })
	if err := e.Tmux.Paste(t.Context(), chat, "x", true); err != tmux.ErrSuspended {
		t.Fatalf("pasted into a placeholder: %v", err)
	}
	for _, p := range all {
		if err := e.m.Restore(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	tmuxtest.Wait(t, "commands", func() bool {
		return strings.HasSuffix(e.Log("reader"), "1\n1") && strings.HasSuffix(e.Log("hunk"), "show abc\nshow abc") && strings.HasSuffix(e.Log("agent"), "--resume s1")
	})
	if got := e.Format(t, hunk, "#{pane_start_path}"); !strings.HasSuffix(got, e.dir) {
		t.Fatalf("hunk in %q", got)
	}
	// Restoring twice starts nothing twice.
	if err := e.m.Restore(t.Context(), chat); err != nil || strings.Count(e.Log("agent"), "--resume") != 1 {
		t.Fatalf("resumed twice: %v\n%s", err, e.Log("agent"))
	}
	e.clock = proven
	if err := e.m.Settle(t.Context(), e.Panes(t), map[string]string{chat: "idle"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if info := e.Panes(t)[p]; info.Dead || info.Restoring() || !info.SuspendedAt.IsZero() {
			t.Fatalf("%s not settled: %+v", p, info)
		}
	}
}

func TestFailedRestoreCanRetry(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	e.SetAgents(tmuxtest.Agent{Dir: e.dir, State: "idle", Provider: "claude", Session: "s1"})
	reader, chat := e.reader(t, old, "1"), e.chat(t, old, "1", "s1")
	e.sweep(t, done)
	was := e.Panes(t)
	for program, p := range map[string]string{"reader": reader, "agent": chat} {
		e.Fail(t, program, true)
		if err := e.m.Restore(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		tmuxtest.Wait(t, "exit", func() bool { return e.Panes(t)[p].Dead })
		if err := e.m.Settle(t.Context(), e.Panes(t), nil); err != nil {
			t.Fatal(err)
		}
		info := e.Panes(t)[p]
		if !info.Suspended() || info.Kind != was[p].Kind || info.Ticket != "1" || !info.SuspendedAt.Equal(was[p].SuspendedAt) || !strings.Contains(info.Error, "(exit ") {
			t.Fatalf("%s lost its metadata: %+v", program, info)
		}
		tmuxtest.Wait(t, "reason", func() bool {
			text := e.Text(t, p)
			return strings.Contains(text, info.Error) && strings.Contains(text, "enter to try again")
		})
		e.Fail(t, program, false)
		if err := e.m.Restore(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if info := e.Panes(t)[p]; info.Suspended() || info.Error != "" {
			t.Fatalf("no retry: %+v", info)
		}
	}
	tmuxtest.Wait(t, "second resume", func() bool { return strings.Count(e.Log("agent"), "--resume s1") == 2 })
}

func TestRestoreRefusesMissingDirectory(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	p := chatIn("idle", "s1")(t, e)
	e.sweep(t, done)
	if err := os.RemoveAll(e.dir); err != nil {
		t.Fatal(err)
	}
	err := e.m.Restore(t.Context(), p)
	if info := e.Panes(t)[p]; err == nil || !info.Suspended() || !strings.Contains(info.Error, "is missing") {
		t.Fatalf("%v %+v", err, info)
	}
}

func TestNewDraft(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	p, err := e.m.NewDraft(t.Context(), "", "1")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.suspended(t, p); len(got) != 1 || e.Log("draft") != "" {
		t.Fatalf("draft not suspended: %+v", e.Panes(t)[p])
	}
	if err := e.m.Restore(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	tmuxtest.Wait(t, "draft", func() bool { return e.Log("draft") == "1" })
}

func TestTextCutsNothingUnsafe(t *testing.T) {
	if got := oneLine("\x1b[31mbad\x1b[0m\tthing\n\x07end"); got != "bad thing end" {
		t.Fatalf("%q", got)
	}
}

func TestSendResumesSuspendedChat(t *testing.T) {
	e := setup(t, state.Ticket{ID: "1"})
	p := chatIn("idle", "s1")(t, e)
	e.sweep(t, done)
	st, err := e.m.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	c := st.Ticket("1").Chats[0]
	if err := e.m.chats().Send(t.Context(), "1", c, "run the checks", true); err != nil {
		t.Fatal(err)
	}
	input := func() string { b, _ := os.ReadFile(e.Dir + "/input.log"); return string(b) }
	tmuxtest.Wait(t, "input", func() bool { return strings.Contains(input(), "run the checks") })
	if !strings.HasSuffix(e.Log("agent"), "--resume s1") || e.Panes(t)[p].Suspended() {
		t.Fatalf("not resumed in place: %q", e.Log("agent"))
	}
	st, _ = e.m.Store.Load()
	if got := st.Ticket("1").Chats; len(got) != 1 || got[0].Pane != p {
		t.Fatalf("chats changed: %+v", got)
	}
}

func TestSendWaitsForReadyAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		fail func(*env)
		want string
	}{
		"busy agent": {func(e *env) {
			e.SetAgents(tmuxtest.Agent{Dir: e.dir, State: "working", Provider: "claude", Session: "s1"})
		}, "not ready for input"},
		"dead agent":  {func(e *env) { e.Fail(t, "agent", true) }, "stopped while resuming"},
		"no resuming": {func(e *env) { _ = os.RemoveAll(e.dir) }, "is missing"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, state.Ticket{ID: "1"})
			chatIn("idle", "s1")(t, e)
			e.sweep(t, done)
			tc.fail(e)
			st, _ := e.m.Store.Load()
			s := e.m.chats()
			s.ReadyTimeout = 3 * time.Second
			err := s.Send(t.Context(), "1", st.Ticket("1").Chats[0], "lost", true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
			if b, _ := os.ReadFile(e.Dir + "/input.log"); len(b) != 0 {
				t.Fatalf("pasted %q", b)
			}
		})
	}
}
