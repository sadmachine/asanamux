package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/tmuxtest"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// suspendWorld is a sidebar model on a private tmux server. Ticket 1 waits on
// a check, with a chat in the work pane and its reader beside it; ticket 2 has
// a chat of its own.
type suspendWorld struct {
	*tmuxtest.World
	m                          *Model
	side, chat, reader, second string
	dir                        string
	ahead                      time.Duration
}

func (w *suspendWorld) deps(store state.Store) Deps {
	cfg := w.Config()
	cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{{Type: config.StepChat, Name: "fix"}, {Type: config.StepCheck, Name: "release"}}}}
	return Deps{Cfg: cfg, Store: store, Tmux: w.Tmux, Run: w, Git: gitfacts.Git{Run: w}, Self: "/bin/asanamux", SidebarPane: w.side,
		Now: func() time.Time { return time.Now().Add(w.ahead) }}
}

// reload starts a new sidebar process's model over the same tmux server.
func (w *suspendWorld) reload(t *testing.T, active string) {
	t.Helper()
	var store state.Store
	if w.m != nil {
		store = w.m.deps.Store
	}
	w.m = New(w.deps(store))
	w.m.active = active
	w.refresh()
}

func (w *suspendWorld) refresh() { w.m.Update(w.m.deps.snapshot(bgctx(), false, nil)) }

// shows waits for text in pane, however the pane's width wraps it.
func (w *suspendWorld) shows(t *testing.T, pane, text string) {
	t.Helper()
	joined := func(s string) string { return strings.Join(strings.Fields(s), "") }
	tmuxtest.Wait(t, text, func() bool { return strings.Contains(joined(w.Text(t, pane)), joined(text)) })
}

// open puts the cursor on a ticket, as moving through the list does, and
// returns the restore that schedules.
func (w *suspendWorld) open(id string) tea.Cmd {
	w.m.reveal(id)
	_, cmd := w.m.Update(nil)
	return cmd
}

func newSuspendWorld(t *testing.T) *suspendWorld {
	t.Helper()
	tw, side, first := tmuxtest.New(t)
	w := &suspendWorld{World: tw, side: side, dir: t.TempDir()}
	agent := func() string {
		p, err := w.Tmux.NewParkedPane(t.Context(), tmux.PaneSpec{Dir: w.dir, Argv: []string{"agent"}})
		if err != nil {
			t.Fatal(err)
		}
		w.shows(t, p, "❯")
		return p
	}
	w.chat, w.second = agent(), agent()
	w.SetAgents(tmuxtest.Agent{Dir: w.dir, State: "completed", Provider: "claude", Session: "s1"},
		tmuxtest.Agent{Dir: w.dir, State: "idle", Provider: "claude", Session: "s2"})
	ticket := func(id, pane, session string, steps map[string]state.StepState) state.Ticket {
		return state.Ticket{ID: id, Title: "ticket " + id, Repo: w.dir, Profile: "p", Steps: steps,
			Chats: []state.Chat{{ID: "c" + id, Kind: state.KindFix, Provider: "claude", SessionID: session, Dir: w.dir, Pane: pane}}}
	}
	store := tmuxtest.Store(t,
		ticket("1", w.chat, "s1", map[string]state.StepState{"fix": {Status: state.StatusDone}, "release": {Status: state.StatusRunning}}),
		ticket("2", w.second, "s2", nil))
	w.m = New(w.deps(store))
	w.m.shown = first
	w.refresh()
	w.open("1")
	if err := w.m.openTicket("1", false); err != nil {
		t.Fatal(err)
	}
	if err := w.m.syncReader(); err != nil {
		t.Fatal(err)
	}
	w.reader = w.m.reader.ID
	w.shows(t, w.reader, "reader 1")
	if w.m.status != "" || w.m.shown != w.chat || w.reader == "" {
		t.Fatalf("setup: %q shown %s reader %q", w.m.status, w.m.shown, w.reader)
	}
	return w
}

// geometry is where ticket 1's panes sit on screen.
func (w *suspendWorld) geometry(t *testing.T) string {
	t.Helper()
	out := ""
	for _, p := range []string{w.side, w.chat, w.reader} {
		out += w.Format(t, p, "#{session_name} #{pane_id} #{pane_left},#{pane_top} #{pane_width}x#{pane_height}") + "\n"
	}
	return out
}

// suspend leaves ticket 1 and lets the sidebar's sweep suspend its panes.
func (w *suspendWorld) suspend(t *testing.T) {
	t.Helper()
	w.open("2")
	w.ahead = 2 * time.Minute
	w.refresh()
	w.m.Update(w.m.sweep()())
	w.refresh()
	if w.m.status != "" || !w.m.panes[w.chat].Suspended() || !w.m.panes[w.reader].Suspended() || w.m.panes[w.second].Suspended() {
		t.Fatalf("status %q, panes %+v", w.m.status, w.m.panes)
	}
}

func TestSuspendedTicketComesBackAfterReload(t *testing.T) {
	w := newSuspendWorld(t)
	for _, args := range [][2]string{{w.side, "31"}, {w.reader, "27"}} {
		w.resize(t, args[0], args[1])
	}
	before, group := w.geometry(t), w.m.views["1"].Group
	if group != workflow.Waiting {
		t.Fatalf("group %v", group)
	}
	w.suspend(t)
	w.reload(t, "2")
	if got := w.m.views["1"].Group; got != group {
		t.Fatalf("suspending moved the ticket to %v", got)
	}
	f := w.m.statusFile().Tickets[0].Chats[0]
	if !f.Live || !f.Suspended {
		t.Fatalf("status %+v", f)
	}

	// Passing over the ticket wakes nothing.
	passing := w.open("1")
	if passing == nil || w.m.scheduleRestore() != nil {
		t.Fatal("restore not scheduled once")
	}
	if got := w.geometry(t); got != before {
		t.Fatalf("layout with placeholders:\n%swant:\n%s", got, before)
	}
	w.open("2")
	w.m.Update(passing())
	if strings.Count(w.Log("reader"), "1") != 1 {
		t.Fatalf("reader restarted: %q", w.Log("reader"))
	}

	// Staying on it restores the reader, but not the chat.
	w.m.Update(w.open("1")())
	w.shows(t, w.reader, "reader 1")
	w.refresh()
	if !w.m.panes[w.chat].Suspended() || !w.m.panes[w.reader].Restoring() {
		t.Fatalf("panes %+v", w.m.panes)
	}
	w.shows(t, w.chat, "enter to resume")

	// Enter on the chat does.
	msg := w.m.show(Row{Kind: ChatRow, TicketID: "1", ChatID: "c1"})()
	w.m.Update(msg)
	w.shows(t, w.chat, "welcome")
	w.ahead += time.Minute
	w.refresh()
	w.refresh()
	for _, p := range []string{w.chat, w.reader} {
		if info := w.m.panes[p]; info.Dead || !info.SuspendedAt.IsZero() {
			t.Fatalf("%s not restored: %+v", p, info)
		}
	}
	if got := w.geometry(t); got != before || w.m.status != "" {
		t.Fatalf("status %q, layout:\n%swant:\n%s", w.m.status, got, before)
	}
	if !strings.HasSuffix(w.Log("agent"), "--resume s1") {
		t.Fatalf("agent runs: %q", w.Log("agent"))
	}
}

func (w *suspendWorld) resize(t *testing.T, pane, width string) {
	t.Helper()
	if err := exec.Command("tmux", "-L", w.Tmux.Socket, "resize-pane", "-t", pane, "-x", width).Run(); err != nil {
		t.Fatal(err)
	}
}

func TestNextTicketShowsSuspendedChat(t *testing.T) {
	w := newSuspendWorld(t)
	w.suspend(t)
	if _, err := w.m.deps.Store.Update(func(s *state.State) error {
		s.PendingNext = true
		s.Ticket("1").Steps = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.refresh()
	if w.m.views["1"].Group != workflow.NeedsYou || w.m.st.PendingNext {
		t.Fatalf("group %v", w.m.views["1"].Group)
	}
	if w.m.shown != w.chat || !w.m.panes[w.chat].Suspended() {
		t.Fatalf("shown %s", w.m.shown)
	}
}

func TestFailedRestoreShowsReason(t *testing.T) {
	w := newSuspendWorld(t)
	w.suspend(t)
	w.Fail(t, "reader", true)
	w.m.Update(w.open("1")())
	tmuxtest.Wait(t, "exit", func() bool { return w.Panes(t)[w.reader].Dead })
	w.refresh()
	w.shows(t, w.reader, "reader broke (exit 3)")
	w.refresh()
	if w.m.scheduleRestore() != nil {
		t.Fatal("restore retried in a loop")
	}
	// Coming back to the ticket tries again.
	w.Fail(t, "reader", false)
	w.open("2")
	w.m.Update(w.open("1")())
	w.shows(t, w.reader, "reader 1")
}

func TestNoteResumesSuspendedFixChat(t *testing.T) {
	w := newSuspendWorld(t)
	w.suspend(t)
	hunk, err := w.Tmux.NewParkedPane(t.Context(), tmux.PaneSpec{Argv: []string{"hunk"}})
	if err != nil {
		t.Fatal(err)
	}
	w.SetHunks(tmuxtest.Window{Pane: hunk, Repo: w.dir, Revision: "abcdef123"})
	w.refresh()
	w.m.hunk["1"] = hunkPane{pane: hunk, repo: w.dir, sha: "abcdef123"}
	cmd := w.m.sendNote("1", "rename this")
	if cmd == nil {
		t.Fatalf("status %q", w.m.status)
	}
	w.m.Update(cmd())
	if !strings.Contains(w.m.status, "note pasted") {
		t.Fatalf("status %q", w.m.status)
	}
	w.shows(t, w.chat, "rename this")
	if b, _ := os.ReadFile(filepath.Join(w.Dir, "input.log")); len(b) != 0 {
		t.Fatalf("note was sent: %q", b)
	}
}

// A restarted tmux server loses every pane, suspended or not.
func TestSuspendedChatOfferedAfterServerRestart(t *testing.T) {
	w := newSuspendWorld(t)
	w.suspend(t)
	w.m.publishStatus()
	w.m = New(w.m.deps)
	w.m.loadStatus()
	w.m.st, _ = w.m.deps.Store.Load()
	w.m.restarted = true
	w.m.offerResume()
	d, ok := w.m.dialog.(*resumeDialog)
	if !ok || len(d.chats) != 2 || d.chats[0].chatID != "c1" {
		t.Fatalf("dialog %+v", w.m.dialog)
	}
}

func TestSweepOffStartsNothing(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	m.deps.Cfg.Suspend.After.Duration, m.deps.Cfg.Suspend.MaxRunning = 0, 0
	if m.sweep() != nil {
		t.Fatal("swept with both limits off")
	}
}

// A reader on screen is parked when its archived ticket leaves the sidebar,
// so it closes after that.
func TestArchiveClosesPanesOnScreen(t *testing.T) {
	w := newSuspendWorld(t)
	w.m.deps.Self = filepath.Join(w.Dir, "hunk") // any program that stays up
	w.m.Update(w.m.archive("1")())
	if w.m.active != "2" || w.Panes(t)[w.reader].Session == tmux.Main {
		t.Fatalf("still on ticket %s, status %q", w.m.active, w.m.status)
	}
	w.m.Update(w.m.closePanes()())
	panes := w.Panes(t)
	for _, p := range []string{w.chat, w.reader} {
		if _, ok := panes[p]; ok {
			t.Errorf("%s still open", p)
		}
	}
	if panes[w.second].Session != tmux.Main || panes[w.side].Dead {
		t.Fatalf("other ticket's pane is gone: %+v", panes)
	}
}
