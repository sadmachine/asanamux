package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/status"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// fakeTmux answers tmux commands from a table of live panes.
type fakeTmux struct {
	mu       sync.Mutex
	panes    map[string]bool // pane id -> alive
	reader   map[string]string
	owner    map[string]string
	visible  map[string]bool
	failSwap bool
	hunks    map[string]string // Hunk window pane -> repo
	summary  map[string]bool   // panes marked as summaries
	checkErr string            // stderr of a failing `asanamux check`
	server   string            // the tmux server ID display-message reports
	next     int
	calls    []string
}

func (f *fakeTmux) reply(c cmdrun.Cmd) (cmdrun.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(c.Argv, " ")
	f.calls = append(f.calls, line)
	if f.owner == nil {
		f.owner = map[string]string{}
	}
	if f.visible == nil {
		f.visible = map[string]bool{"%1": true, "%2": true}
	}
	for i, arg := range c.Argv {
		if arg == tmux.OwnerOption {
			f.owner[c.Argv[i-1]] = c.Argv[i+1]
		}
		if arg == "break-pane" {
			f.visible[c.Argv[i+3]] = false
		}
	}
	switch {
	case c.Argv[0] == "hunk" && c.Argv[2] == "list":
		var list []string
		for _, pane := range slices.Sorted(maps.Keys(f.hunks)) {
			if f.panes[pane] {
				list = append(list, fmt.Sprintf(`{"sessionId":"h%s","repoRoot":%q,"terminal":{"locations":[{"source":"tmux","paneId":%q}]}}`, pane, f.hunks[pane], pane))
			}
		}
		return cmdrun.Result{Stdout: `{"sessions":[` + strings.Join(list, ",") + `]}`}, nil
	case c.Argv[0] == "/bin/asanamux" && f.checkErr != "":
		return cmdrun.Result{ExitCode: 1, Stderr: f.checkErr}, nil
	case c.Argv[0] != "tmux":
		return cmdrun.Result{}, nil
	case c.Argv[1] == "display-message" && c.Argv[len(c.Argv)-1] == "#{pid}:#{start_time}":
		return cmdrun.Result{Stdout: f.server + "\n"}, nil
	case c.Argv[1] == "list-panes" && c.Argv[2] == "-t":
		var b strings.Builder
		for _, id := range slices.Sorted(maps.Keys(f.panes)) {
			if f.panes[id] && f.visible[id] {
				fmt.Fprintf(&b, "%s\t%s\n", id, f.reader[id])
			}
		}
		return cmdrun.Result{Stdout: b.String()}, nil
	case c.Argv[1] == "set-option" && slices.Contains(c.Argv, "@asanamux-reader"):
		if f.reader == nil {
			f.reader = map[string]string{}
		}
		i := slices.Index(c.Argv, "@asanamux-reader")
		f.reader[c.Argv[i-1]] = c.Argv[i+1]
		return cmdrun.Result{}, nil
	case c.Argv[1] == "set-option" && len(c.Argv) > 5 && c.Argv[5] == "@asanamux-summary":
		if f.summary == nil {
			f.summary = map[string]bool{}
		}
		f.summary[c.Argv[4]] = true
		return cmdrun.Result{}, nil
	case c.Argv[1] == "respawn-pane" && slices.Contains(c.Argv, "hunk"):
		if f.hunks == nil {
			f.hunks = map[string]string{}
		}
		f.hunks[c.Argv[4]] = c.Argv[6] // respawn-pane -k -t <pane> -c <dir>
		return cmdrun.Result{}, nil
	case c.Argv[1] == "list-panes" && c.Argv[2] == "-a":
		var b strings.Builder
		for id, alive := range f.panes {
			dead := "1"
			if alive {
				dead = "0"
			}
			mark := ""
			if f.summary[id] {
				mark = "1"
			}
			session := tmux.Park
			if f.visible[id] {
				session = tmux.Main
			}
			fmt.Fprintf(&b, "%s\t%s\t0\t%s\t%s\t80x24\t@1\t%s\t%s\t\n", id, dead, session, mark, f.owner[id], f.reader[id])
		}
		return cmdrun.Result{Stdout: b.String()}, nil
	case c.Argv[1] == "swap-pane" && (f.failSwap || !f.panes[c.Argv[4]] || !f.panes[c.Argv[6]]):
		return cmdrun.Result{ExitCode: 1, Stderr: "can't find pane"}, nil
	case c.Argv[1] == "swap-pane":
		f.visible[c.Argv[4]], f.visible[c.Argv[6]] = true, false
	case c.Argv[1] == "join-pane":
		f.visible[c.Argv[4]] = true
	case c.Argv[1] == "kill-pane":
		delete(f.panes, c.Argv[3])
		return cmdrun.Result{}, nil
	case c.Argv[1] == "new-window" || c.Argv[1] == "new-session" || c.Argv[1] == "split-window":
		f.next++
		id := "%" + string(rune('a'+f.next))
		f.panes[id] = true
		f.visible[id] = c.Argv[1] == "split-window"
		return cmdrun.Result{Stdout: id + "\n"}, nil
	}
	return cmdrun.Result{}, nil
}

func (f *fakeTmux) called(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// pastes lists the pastes, which tmux runs behind a check of the pane.
func (f *fakeTmux) pastes() []string {
	return slices.DeleteFunc(f.called("tmux if-shell"), func(c string) bool { return !strings.Contains(c, "paste-buffer") })
}

func newTestModel(t *testing.T, ft *fakeTmux, tickets ...state.Ticket) (*Model, *cmdrun.Fake) {
	t.Helper()
	st := state.Store{Dir: t.TempDir()}
	if _, err := st.Update(func(s *state.State) error { s.Tickets = tickets; return nil }); err != nil {
		t.Fatal(err)
	}
	run := &cmdrun.Fake{Reply: ft.reply}
	cfg := config.Default()
	cfg.Symbols = config.SymbolsASCII
	d := Deps{Cfg: cfg, Store: st, Tmux: tmux.Client{Run: run}, Run: run, Git: gitfacts.Git{Run: run}, Self: "/bin/asanamux", SidebarPane: "%1"}
	m := New(d)
	m.shown = "%2"
	m.apply(d.snapshot(context.Background(), false, nil))
	row, _ := m.selected()
	m.active = row.TicketID
	if ft.panes == nil {
		ft.panes = map[string]bool{}
	}
	ft.owner["%2"] = "work/" + m.active
	return m, run
}

func TestWaitingSection(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	m.deps.Cfg.Profiles[0].Steps = []config.Step{{Type: config.StepCheck, Name: "release"}}
	for _, id := range []string{"1", "2"} {
		m.st.Tickets = append(m.st.Tickets, state.Ticket{ID: id, Profile: "default",
			Steps: map[string]state.StepState{"release": {Status: state.StatusRunning}}})
	}
	m.evaluate()
	const folded = "#Waiting"
	const open = "#Waiting T1 T2"
	if got := describe(m.rows); got != folded || m.rows[0].Count != 2 {
		t.Fatalf("initial rows: %+v", m.rows)
	}
	if _, ok := m.selected(); ok {
		t.Fatal("waiting header should not expose ticket actions")
	}
	for _, tc := range []struct{ key, want string }{
		{"enter", open}, {"enter", folded}, {"right", open}, {"h", folded}, {"l", open},
	} {
		press(m, tc.key)
		m.evaluate()
		if got := describe(m.rows); got != tc.want {
			t.Fatalf("after %s and refresh: %s, want %s", tc.key, got, tc.want)
		}
	}
	press(m, "j")
	press(m, "h")
	if got := describe(m.rows); got != "#Waiting T1 T2" {
		t.Fatalf("folding first ticket: %s", got)
	}
	press(m, "k")
	press(m, "h")
	m.st.Tickets[1].Steps["release"] = state.StepState{Status: state.StatusFailed}
	m.evaluate()
	if got := describe(m.rows); got != "#Needs you T2 #Waiting" || m.rows[m.cursor].Count != 1 {
		t.Fatalf("failed release: %+v, cursor %d", m.rows, m.cursor)
	}
}

func TestWaitingPinnedBelowOtherGroups(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	m.width, m.height = 40, 14
	for _, tc := range []struct {
		id    string
		group workflow.Group
	}{
		{"first", workflow.Waiting}, {"last", workflow.Waiting},
		{"review", workflow.WaitingFeedback}, {"finished", workflow.DoneGroup},
	} {
		m.st.Tickets = append(m.st.Tickets, state.Ticket{ID: tc.id, Title: tc.id})
		m.views[tc.id] = workflow.View{Group: tc.group}
	}
	m.rebuild()
	check := func(row int, want string) {
		t.Helper()
		view := ansi.Strip(m.sidebarView())
		lines := strings.Split(view, "\n")
		if len(lines) != m.height || !strings.Contains(lines[row], want) {
			t.Fatalf("want %q on line %d in\n%s", want, row, view)
		}
	}
	check(0, "WAITING FOR FEEDBACK")
	check(5, "DONE")
	check(13, "+  WAITING 2")
	m.cursor = len(m.rows) - 1
	press(m, "enter")
	check(7, "-  WAITING 2")
	check(9, "first")
	check(12, "last")

	// Both lists overflow. Keep the header above the waiting tickets
	// and leave the final line for status messages.
	m.height = 8
	m.status = "status"
	m.cursor = len(m.rows) - 1
	check(3, "-  WAITING 2")
	check(5, "last")
	check(7, "status")
	m.cursor = 1
	check(1, "review")
	check(5, "last")

	// Even a pane too short for both lists must show the selected ticket.
	m.status = ""
	for height := 1; height <= 5; height++ {
		m.height = height
		for i, r := range m.rows {
			if r.Kind != TicketRow {
				continue
			}
			m.cursor = i
			view := ansi.Strip(m.sidebarView())
			if !strings.Contains(view, r.TicketID) || strings.Count(view, "\n") != height-1 {
				t.Fatalf("height %d, selected %s in\n%s", height, r.TicketID, view)
			}
		}
	}
}

func installTestReader(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "asanamate"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestTicketJumpsSkipTreesAndFilteredTickets(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{},
		state.Ticket{ID: "1", Title: "keep first", Profile: "default"},
		state.Ticket{ID: "2", Title: "hidden", Profile: "default"},
		state.Ticket{ID: "3", Title: "keep last", Profile: "default"})
	m.filter = "keep"
	m.rebuild()
	for _, tc := range []struct {
		key, id string
		kind    RowKind
	}{
		{"{", "1", TicketRow},
		{"l", "1", TicketRow},
		{"j", "1", StepRow},
		{"}", "3", TicketRow},
		{"}", "3", TicketRow},
		{"l", "3", TicketRow},
		{"j", "3", StepRow},
		{"{", "1", TicketRow},
	} {
		press(m, tc.key)
		if r, ok := m.selected(); !ok || r.TicketID != tc.id || r.Kind != tc.kind {
			t.Fatalf("after %q: got %+v, want ticket %s kind %v", tc.key, r, tc.id, tc.kind)
		}
	}
}

func TestChatFollowsTicketKeepingSidebarFocus(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%3": true, "%4": true, "%5": true}}
	m, _ := newTestModel(t, ft,
		state.Ticket{ID: "1", Chats: []state.Chat{{ID: "first", Pane: "%2"}}},
		state.Ticket{ID: "2", Chats: []state.Chat{
			{ID: "waiting", Pane: "%3"}, {ID: "newer", Pane: "%4"}, {ID: "closed", Pane: "%5"},
		}},
		state.Ticket{ID: "3", Chats: []state.Chat{{ID: "stopped", Pane: "%6", SessionID: "resume"}}})
	m.agents["waiting"] = agentsrc.Row{State: agentsrc.Waiting}
	press(m, "}")
	if m.shown != "%3" {
		t.Fatalf("waiting chat: shown %q", m.shown)
	}
	press(m, "{")
	if m.shown != "%2" {
		t.Fatalf("return to first chat: shown %q", m.shown)
	}
	delete(m.agents, "waiting")
	delete(ft.panes, "%5") // closed since the last snapshot
	press(m, "h")
	press(m, "j")
	if m.shown != "%3" {
		t.Fatalf("restored chat: shown %q", m.shown)
	}
	press(m, "}")
	if m.shown != m.summary["3"] || len(ft.called("tmux swap-pane")) != 4 || len(ft.called("tmux select-pane")) != 0 {
		t.Fatalf("expected four swaps without moving focus: %v", ft.calls)
	}
}

func TestTicketJumpReplacesSummary(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%3": true}, summary: map[string]bool{"%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1"}, state.Ticket{ID: "2", Chats: []state.Chat{{ID: "live", Pane: "%3"}}})
	press(m, "}")
	if m.shown != "%3" || ft.panes["%2"] {
		t.Fatalf("old summary: %v", ft.calls)
	}
}

func TestTicketSplitsSurviveSwitchAndReload(t *testing.T) {
	installTestReader(t)
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%7": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42"}, state.Ticket{ID: "73"})
	ft.visible["%7"] = true // manual split
	press(m, "T")
	reader := m.reader.ID
	press(m, "}")
	if ft.visible[reader] || ft.visible["%7"] || m.reader.ID != "" {
		t.Fatal("previous splits still visible")
	}
	press(m, "T")
	other := m.reader.ID
	m = New(m.deps)
	m.Update(m.deps.snapshot(context.Background(), false, nil))
	if m.shown != "%2" || m.reader.ID != reader || !ft.visible["%7"] || ft.visible[other] {
		t.Fatalf("reload: %v", ft.calls)
	}
	delete(ft.panes, reader)
	press(m, "}")
	if m.reader.ID != other {
		t.Fatal("lost second reader")
	}
	press(m, "{")
	if m.reader.ID != "" {
		t.Fatal("reopened manually closed reader")
	}
}

func TestTicketAndSavedDraftPanes(t *testing.T) {
	installTestReader(t)
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42"}, state.Ticket{ID: "73"})
	press(m, "T")
	m.Update(pollMsg{drafts: []string{"73"}})
	m.Update(pollMsg{})
	if ft.visible["%c"] || ft.owner["%c"] != "split/73" {
		t.Fatal("draft on wrong ticket")
	}
	press(m, "T")
	press(m, "}")
	if ft.panes["%b"] || !ft.visible["%c"] {
		t.Fatalf("draft missing: %v", ft.calls)
	}
}

func press(m *Model, key string) {
	var msg tea.KeyPressMsg
	switch key {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "up":
		msg = tea.KeyPressMsg{Code: tea.KeyUp}
	case "left":
		msg = tea.KeyPressMsg{Code: tea.KeyLeft}
	case "down":
		msg = tea.KeyPressMsg{Code: tea.KeyDown}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		msg = tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "right":
		msg = tea.KeyPressMsg{Code: tea.KeyRight}
	default:
		msg = tea.KeyPressMsg{Code: rune(key[0]), Text: key}
	}
	m.Update(msg)
}

func selectRow(t *testing.T, m *Model, kind RowKind, id string) {
	t.Helper()
	for i, r := range m.rows {
		if r.Kind == kind && (r.ChatID == id || r.TicketID == id && kind == TicketRow || r.StepKey == id || r.SHA == id) {
			m.cursor = i
			return
		}
	}
	t.Fatalf("no row %v %s in %s", kind, id, describe(m.rows))
}

func TestEnterSwapsChatPane(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if got := ft.called("tmux swap-pane"); len(got) != 1 || !strings.HasPrefix(got[0], "tmux swap-pane -d -s %9 -t %2 ;") {
		t.Fatalf("%v", got)
	}
	if m.shown != "%9" {
		t.Fatal(m.shown)
	}
	press(m, "enter")
	if len(ft.called("tmux swap-pane")) != 1 {
		t.Fatal("swapped the pane already shown")
	}
}

func TestEnterDeadPaneShowsSummary(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	created := ft.called("tmux respawn-pane")
	if len(created) != 1 || !strings.HasSuffix(created[0], "/bin/asanamux summary 42") {
		t.Fatalf("%v", created)
	}
	if !strings.Contains(m.View().Content, "ended") {
		t.Fatalf("view:\n%s", m.View().Content)
	}
	press(m, "enter")
	if len(ft.called("tmux respawn-pane")) != 1 {
		t.Fatal("summary pane not reused")
	}
}

func TestStoppedChatResumable(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9", SessionID: "s1", Provider: "claude"}}})
	m.deps.Cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"claude"}, Resume: []string{"claude", "--resume", "{session_id}"}}}
	m.width = 50 // ascii markers are three cells wide
	if !strings.Contains(m.View().Content, "stopped · resumable") {
		t.Fatalf("view:\n%s", m.View().Content)
	}
}

func TestSwapErrorDoesNotLoop(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}, failSwap: true}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if !strings.Contains(m.status, "can't find pane") {
		t.Fatalf("status %q", m.status)
	}
	m.apply(m.deps.snapshot(context.Background(), false, nil))
	if len(ft.called("tmux swap-pane")) != 1 {
		t.Fatal("refresh retried the swap")
	}
}

func TestMissingWorkPaneRecreated(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if len(ft.called("tmux split-window -h")) != 1 {
		t.Fatalf("calls %v", ft.calls)
	}
	if m.shown != "%9" {
		t.Fatal(m.shown)
	}
}

func TestDraftExistsClears(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, run := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Draft: true}, state.Ticket{ID: "43", Profile: "default", Draft: true})
	m.deps.Cfg.Comment.DraftExists = []string{"draft-exists", "{id}"}
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if c.Argv[0] == "draft-exists" {
			if c.Argv[1] == "42" {
				return cmdrun.Result{ExitCode: 1}, nil
			}
			return cmdrun.Result{}, nil
		}
		return ft.reply(c)
	}
	m.apply(m.deps.snapshot(context.Background(), true, nil))
	s, _ := m.deps.Store.Load()
	if s.Ticket("42").Draft || !s.Ticket("43").Draft {
		t.Fatalf("%+v", s.Tickets)
	}
}

func TestArchive(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	selectRow(t, m, TicketRow, "42")
	press(m, "A")
	pressRun(m, "y")
	s, _ := m.deps.Store.Load()
	if !s.Ticket("42").Archived {
		t.Fatal("not archived")
	}
	if got := describe(m.rows); got != "" {
		t.Fatalf("archived ticket still listed: %s", got)
	}
}

func TestKeysFromConfig(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default"})
	m.deps.Cfg.Keys["archive"] = []string{"z"}
	selectRow(t, m, TicketRow, "42")
	press(m, "A")
	if s, _ := m.deps.Store.Load(); s.Ticket("42").Archived {
		t.Fatal("old key still archives")
	}
	press(m, "z")
	pressRun(m, "y")
	if s, _ := m.deps.Store.Load(); !s.Ticket("42").Archived {
		t.Fatal("configured key ignored")
	}
}

func TestMoveVisitsHeaders(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft,
		state.Ticket{ID: "1", Profile: "default", Steps: map[string]state.StepState{"fix": {Status: "done"}, "review": {Status: "done"}}},
		state.Ticket{ID: "2", Profile: "default"})
	if m.rows[m.cursor].Kind == GroupHeader {
		t.Fatal("cursor starts on a header")
	}
	var seen []string
	for range len(m.rows) {
		seen = append(seen, describe(m.rows[m.cursor:m.cursor+1]))
		press(m, "down")
	}
	if !slices.Contains(seen, "#Done") {
		t.Fatalf("skipped a header: %v", seen)
	}
	if m.cursor != len(m.rows)-1 || m.rows[m.cursor].TicketID != "1" {
		t.Fatalf("did not reach the last row: %v", seen)
	}
}

type tmuxPaneInfo = tmux.PaneInfo

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// pressRun presses a key and runs the command it returns, once.
func pressRun(m *Model, key string) {
	_, cmd := m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
	if cmd != nil {
		m.Update(cmd())
	}
}

func TestEnterOnChatFocusesIt(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	press(m, "enter")
	if got := ft.called("tmux select-pane"); len(got) != 2 || got[0] != "tmux select-pane -t %9" {
		t.Fatalf("%v", got)
	}
}

// The summary takes no keys, so enter shows it and keeps focus in the
// sidebar, where its keys work.
func TestEnterOnTicketShowsSummaryKeepingFocus(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	selectRow(t, m, TicketRow, "42")
	press(m, "enter")
	if m.shown != m.summary["42"] || m.shown == "" {
		t.Fatalf("shown %q, summary %q", m.shown, m.summary["42"])
	}
	if got := ft.called("tmux select-pane"); len(got) != 0 {
		t.Fatalf("focused: %v", got)
	}
}

// A summary pane reads git every few seconds, so one swapped out of view is
// closed instead of parked; showing the ticket again starts a new one.
func TestSummaryClosedWhenSwappedOut(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, TicketRow, "42")
	press(m, "enter")
	summary := m.summary["42"]
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if got := ft.called("tmux kill-pane"); len(got) != 1 || got[0] != "tmux kill-pane -t "+summary {
		t.Fatalf("%v", got)
	}
	if _, ok := m.summary["42"]; ok {
		t.Fatal("closed summary still recorded")
	}
}

// The work pane a sidebar starts with may be a summary it did not open: the
// session's first one, or the one on screen before a reload. Its mark still
// closes it once swapped out.
func TestUntrackedSummaryClosedWhenSwappedOut(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}, summary: map[string]bool{"%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, ChatRow, "c1")
	press(m, "enter")
	if got := ft.called("tmux kill-pane"); len(got) != 1 || got[0] != "tmux kill-pane -t %2" {
		t.Fatalf("%v", got)
	}
}

// Reload restarts the summary on screen on the new binary and closes parked
// ones, which the new sidebar would not know; chats keep running.
func TestReloadRestartsSummaries(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%5": true, "%9": true}, summary: map[string]bool{"%5": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}}})
	selectRow(t, m, TicketRow, "42")
	press(m, "enter")
	shown := m.summary["42"]
	respawn := "tmux respawn-pane -k -t " + shown
	before := len(ft.called(respawn))
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	if !m.Reloading() || cmd == nil {
		t.Fatalf("not reloading: %q", m.status)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("reload does not quit")
	}
	if got := ft.called("/bin/asanamux check"); len(got) != 1 {
		t.Fatalf("check: %v", got)
	}
	if got := ft.called("tmux kill-pane"); len(got) != 1 || got[0] != "tmux kill-pane -t %5" {
		t.Fatalf("kills: %v", got)
	}
	if got := ft.called(respawn)[before:]; len(got) != 1 || got[0] != respawn+" /bin/asanamux summary 42" {
		t.Fatalf("respawn: %v", got)
	}
}

// A reload whose new binary or config fails `asanamux check` would leave no
// sidebar, so it keeps this one and says why.
func TestReloadKeepsSidebarWhenCheckFails(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}, summary: map[string]bool{"%2": true}, checkErr: "asanamux: config.toml: unknown key foo\n"}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	if m.Reloading() || cmd != nil || m.status != "Cannot reload: asanamux: config.toml: unknown key foo" {
		t.Fatalf("reloading %v, status %q", m.Reloading(), m.status)
	}
	if got := ft.called("tmux kill-pane"); len(got) != 0 {
		t.Fatalf("kills: %v", got)
	}
}

// A summary on screen when its ticket is archived stays tracked, so it is
// still closed once swapped out.
func TestDroppedSummaryClosedWhenSwappedOut(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default"}, state.Ticket{ID: "43", Title: "u", Profile: "default"})
	selectRow(t, m, TicketRow, "42")
	press(m, "enter")
	summary := m.summary["42"]
	m.dropPanes("42")
	selectRow(t, m, TicketRow, "43")
	press(m, "enter")
	if got := ft.called("tmux kill-pane"); len(got) != 1 || got[0] != "tmux kill-pane -t "+summary {
		t.Fatalf("%v", got)
	}
}

// Archiving closes the ticket's chats and may remove its worktree, so it
// asks first and says what it will close.
func TestArchiveAsksFirst(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true, "%7": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "Fix nav", Profile: "default", Worktree: "/w",
		Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9"}, {ID: "c2", Kind: "fix", Pane: "%8"}},
		Steps: map[string]state.StepState{"lint": {Status: state.StatusRunning, Pane: "%7"}}})
	m.width, m.height = 60, 20
	selectRow(t, m, TicketRow, "42")
	press(m, "A")
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Archive 42", "Fix nav", "Closes 1 running chat and 1 running step.", "worktree"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	press(m, "esc")
	if s, _ := m.deps.Store.Load(); s.Ticket("42").Archived || m.dialog != nil {
		t.Fatal("esc archived or left the dialog open")
	}
}

// The list scrolls only when the cursor leaves the visible rows, so moving
// back up does not drag the whole list along.
func TestScrollMovesOnlyAtEdges(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	var tickets []state.Ticket
	for i := range 6 {
		tickets = append(tickets, state.Ticket{ID: fmt.Sprint(i + 1), Title: "t", Profile: "default"})
	}
	m, _ := newTestModel(t, ft, tickets...)
	m.width, m.height = 40, 10
	firstRow := func() string {
		return strings.Split(ansi.Strip(m.View().Content), "\n")[0]
	}
	top := firstRow()
	for range 8 {
		press(m, "down")
		m.View()
	}
	scrolled := firstRow()
	if scrolled == top {
		t.Fatal("did not scroll to the cursor")
	}
	press(m, "up")
	if got := firstRow(); got != scrolled {
		t.Fatalf("moving up inside the view scrolled: %q to %q", scrolled, got)
	}
}

// Scrolling back to a group's first ticket shows its header, and a view
// past the end of a shrunk list moves up so no blank lines show below it.
func TestScrollKeepsHeaderAndFillsView(t *testing.T) {
	m := &Model{rows: []Row{{Kind: GroupHeader}, {Kind: TicketRow}, {Kind: TicketRow}, {Kind: GroupHeader}, {Kind: TicketRow}, {Kind: TicketRow}}}
	lines := []line{{row: 0}, {row: 1}, {row: 1}, {row: 2}, {row: 2}, {row: 3}, {row: 4}, {row: 4}, {row: 5}, {row: 5}}
	m.cursor = 1
	if got := m.scrollOffset(lines, 3, 3); got != 0 {
		t.Fatalf("offset %d, want the header at 0", got)
	}
	m.cursor = 5
	if got := m.scrollOffset(lines, 3, 9); got != 7 {
		t.Fatalf("offset %d, want 7 so the last line is at the bottom", got)
	}
}

// A long title is cut to fit beside the short ID, and why the ticket
// needs you gets its own line under it.
func TestTicketReasonUnderLongTitle(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: strings.Repeat("long title ", 8), Profile: "default", Draft: true},
		state.Ticket{ID: "43", Title: "t", Profile: "default"})
	m.width = 36
	selectRow(t, m, TicketRow, "43")
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	for i, line := range lines {
		if strings.HasSuffix(line, " 42") {
			if lipgloss.Width(line) != m.width || !strings.Contains(lines[i+1], "comment draft ready") {
				t.Fatalf("rows %q / %q", line, lines[i+1])
			}
			return
		}
	}
	t.Fatalf("no row for 42:\n%s", strings.Join(lines, "\n"))
}

// The ID sits last, shortened to its last four digits when long.
func TestTicketRowPutsIDLast(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1221288423553151", Title: "Fix nav", Profile: "default"},
		state.Ticket{ID: "43", Title: "Add footer", Profile: "default"})
	for _, width := range []int{42, 24} {
		want := map[string]string{"Fix nav": "·3151", "Add footer": "43"}
		m.width = width
		for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			for title, id := range want {
				if strings.Contains(line, title) {
					if !strings.HasSuffix(line, " "+id) || lipgloss.Width(line) != m.width || strings.Index(line, title) > 4 {
						t.Fatalf("width %d: row %q (%d cells)", width, line, lipgloss.Width(line))
					}
					delete(want, title)
				}
			}
		}
		if len(want) > 0 {
			t.Fatalf("width %d: no rows for %v", width, want)
		}
	}
}

// Wide characters take two cells, so rows are measured in cells, selected
// or not, down to a narrow pane.
func TestRowsFitWithWideCharacters(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1221288423553151", Title: strings.Repeat("修正ナビ", 6), Profile: "default", Draft: true},
		state.Ticket{ID: "43", Title: strings.Repeat("見出し", 6), Profile: "default"})
	for _, width := range []int{36, 14} {
		m.width = width
		for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("width %d: row %q is %d cells", width, line, lipgloss.Width(line))
			}
		}
	}
}

func TestSidebarFillsHeight(t *testing.T) {
	for _, tickets := range [][]state.Ticket{nil, {{ID: "42", Title: "t", Profile: "default"}}} {
		ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
		m, _ := newTestModel(t, ft, tickets...)
		m.height = 20
		lines := strings.Split(ansi.Strip(m.View().Content), "\n")
		if len(lines) != m.height {
			t.Fatalf("%d tickets: %d lines for height %d, last %q", len(tickets), len(lines), m.height, lines[len(lines)-1])
		}
	}
}

func TestCollapseKeepsCursorOnTicket(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1", Profile: "default"}, state.Ticket{ID: "2", Profile: "default"})
	selectRow(t, m, TicketRow, "2")
	press(m, "l")
	press(m, "j")
	if r := m.rows[m.cursor]; r.Kind != StepRow || r.TicketID != "2" {
		t.Fatalf("expected second ticket's step, got %+v", r)
	}
	press(m, "h")
	if r := m.rows[m.cursor]; r.Kind != TicketRow || r.TicketID != "2" {
		t.Fatalf("cursor on %+v, want ticket 2", r)
	}
}

// Enter on a ticket opens the chat it needs you for, and its row says so.
func TestEnterOnTicketOpensIdleChat(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "default", Chats: []state.Chat{{ID: "c1", Kind: "explore", Provider: "claude", Pane: "%9"}}})
	m.agents = map[string]agentsrc.Row{"c1": {State: agentsrc.Idle}}
	m.evaluate()
	m.width = 50
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "claude idle · explore") {
		t.Fatalf("view:\n%s", view)
	}
	selectRow(t, m, TicketRow, "42")
	press(m, "enter")
	if got := ft.called("tmux swap-pane"); len(got) != 1 || !strings.HasPrefix(got[0], "tmux swap-pane -d -s %9 -t %2 ;") {
		t.Fatalf("%v", got)
	}
}

func TestFilterNarrowsTickets(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "3151", Title: "Fix login", Profile: "default"},
		state.Ticket{ID: "3098", Title: "Add search", Profile: "default"})
	tickets := func() []string {
		var ids []string
		for _, r := range m.rows {
			if r.Kind == TicketRow {
				ids = append(ids, r.TicketID)
			}
		}
		return ids
	}
	press(m, "/")
	for _, k := range "LOG" {
		press(m, string(k))
	}
	if got := tickets(); len(got) != 1 || got[0] != "3151" {
		t.Fatalf("title filter: %v", got)
	}
	press(m, "enter")
	if m.dialog != nil || len(tickets()) != 1 || !strings.Contains(m.statusLeft(), "FILTER") {
		t.Fatalf("enter did not keep the filter: %q", m.statusLeft())
	}
	press(m, "/")
	press(m, "esc")
	if m.filter != "" || len(tickets()) != 2 {
		t.Fatalf("esc did not clear the filter: %v", tickets())
	}
	press(m, "/")
	m.Update(tea.PasteMsg{Content: "309"})
	if got := tickets(); len(got) != 1 || got[0] != "3098" {
		t.Fatalf("ID filter: %v", got)
	}
	m.Update(tea.PasteMsg{Content: "x"})
	if !strings.Contains(m.View().Content, "No tickets match") {
		t.Fatal("no empty-filter message")
	}
}

func TestTopAndBottomJump(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1", Title: "a", Profile: "default"},
		state.Ticket{ID: "2", Title: "b", Profile: "default"})
	press(m, "G")
	if m.cursor != len(m.rows)-1 {
		t.Fatalf("G: cursor %d of %d", m.cursor, len(m.rows))
	}
	press(m, "g")
	if m.cursor != 0 || m.rows[0].Kind != GroupHeader {
		t.Fatalf("g: cursor %d", m.cursor)
	}
}

func TestSidebarFocusAndOverrides(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	for _, id := range []string{"1", "2"} {
		m.st.Tickets = append(m.st.Tickets, state.Ticket{ID: id, Title: id})
		m.views[id] = workflow.View{Group: workflow.NeedsYou, Steps: stepViews("fix")}
	}
	m.rebuild()
	check := func(want string) {
		t.Helper()
		if got := describe(m.rows); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check("#Needs you T1 Sfix T2")
	press(m, "j")
	m.rebuild()
	check("#Needs you T1 Sfix T2")
	if m.rows[m.cursor].Kind != StepRow {
		t.Fatal("refresh lost focused step")
	}
	press(m, "j")
	check("#Needs you T1 T2 Sfix")
	lines := strings.Split(ansi.Strip(m.sidebarView()), "\n")
	if lines[1] != m.sym.gutter || lines[4] != m.sym.gutter || !strings.HasPrefix(lines[5], m.sym.marker) {
		t.Fatalf("divider or summary marker missing: %q", lines[:6])
	}
	press(m, "l")
	press(m, "k")
	check("#Needs you T1 Sfix T2 Sfix")
	press(m, "h")
	press(m, "j")
	press(m, "k")
	check("#Needs you T1 T2 Sfix")
}

func TestSidebarFoldsTreeWithoutShiftingNextTicket(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{panes: map[string]bool{"%9": true}})
	m.width, m.height = 27, 6
	now := time.Now()
	m.deps.Now = func() time.Time { return now }
	m.panes["%9"] = tmuxPaneInfo{}
	m.agents["c"] = agentsrc.Row{State: agentsrc.Working}
	m.st.Tickets = []state.Ticket{
		{ID: "1", Title: "First"},
		{ID: "2", Title: "Second", Chats: []state.Chat{{ID: "c", Pane: "%9", Provider: "codex", Kind: "fix", Created: now.Add(-33 * time.Minute)}}},
		{ID: "3", Title: "Third"},
	}
	for _, ticket := range m.st.Tickets {
		m.views[ticket.ID] = workflow.View{Group: workflow.Working, Steps: stepViews("fix", "review")}
	}
	m.rebuild()
	press(m, "j")
	press(m, "j")
	m.offset = 3
	for range 2 {
		lines := strings.Split(ansi.Strip(m.sidebarView()), "\n")
		if !strings.Contains(lines[4], "Second") || !strings.HasSuffix(lines[5], "33m") {
			t.Fatalf("expected second ticket and chat age at bottom: %q", lines)
		}
		press(m, "j")
	}
}

func TestPendingSelectionSwitchesOnce(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%3": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1", Title: "First"}, state.Ticket{ID: "2", Chats: []state.Chat{{ID: "live", Pane: "%3"}}})
	m.filter = "First"
	m.rebuild()
	_, err := m.deps.Store.Update(func(s *state.State) error { s.PendingSelection = "2"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() { m.Update(m.deps.snapshot(context.Background(), false, nil)) }
	press(m, "/")
	refresh()
	if m.active != "1" {
		t.Fatal("switched during filter dialog")
	}
	press(m, "esc")
	refresh()
	if row, _ := m.selected(); row.Kind != TicketRow || row.TicketID != "2" || m.active != "2" || m.shown != "%3" || m.filter != "" {
		t.Fatalf("row=%+v active=%q shown=%q filter=%q", row, m.active, m.shown, m.filter)
	}
	press(m, "{")
	refresh()
	if m.active != "1" {
		t.Fatal("refresh overrode manual selection")
	}
}

func TestStaleSnapshotPreservesNewerSelection(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1"}, state.Ticket{ID: "2"})
	m.st.PendingSelection = "2"
	_, err := m.deps.Store.Update(func(s *state.State) error { s.PendingSelection = "1"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	m.selectPending()
	s, err := m.deps.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if row, _ := m.selected(); row.TicketID != "1" || s.PendingSelection != "1" {
		t.Fatalf("row=%+v pending=%q", row, s.PendingSelection)
	}
}

func TestCustomTicketReaders(t *testing.T) {
	for _, name := range []string{"visible", "parked"} {
		t.Run(name, func(t *testing.T) {
			ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
			m, _ := newTestModel(t, ft, state.Ticket{ID: "OPS-42"}, state.Ticket{ID: "OPS-73"})
			m.deps.Cfg.Ticket.Read = []string{"/bin/echo", "ticket", "{id}"}
			m.deps.Cfg.Comment.Review = []string{"/bin/echo", "draft", "--key={id}"}

			press(m, "T")
			reader := m.reader.ID
			if got := ft.called("tmux split-window"); reader == "" || len(got) != 1 || !strings.HasSuffix(got[0], "/bin/echo ticket OPS-42") {
				t.Fatalf("opening reader: %v", got)
			}
			parked := name == "parked"
			if parked {
				press(m, "}")
			}
			m.Update(pollMsg{drafts: []string{"OPS-42"}})
			if parked {
				// The draft waits, suspended, until its ticket is selected.
				if got := ft.called("tmux respawn-pane -k -t " + reader); len(got) != 1 || !strings.Contains(got[0], "comment draft suspended") {
					t.Fatalf("parking draft: %v", got)
				}
				m.syncPanes()
			} else if got := ft.called("tmux respawn-pane -k -t " + reader); len(got) != 1 || !strings.HasSuffix(got[0], "/bin/echo draft --key=OPS-42") {
				t.Fatalf("reloading reader: %v", got)
			}
			if len(ft.called("tmux split-window")) != 1 || ft.visible[reader] == parked {
				t.Fatalf("draft changed layout: %v", ft.calls)
			}
			if focused := len(ft.called("tmux select-pane -t "+reader)) > 0; focused == parked {
				t.Fatalf("unexpected draft focus: %v", ft.calls)
			}
			if parked {
				press(m, "{")
			}
			press(m, "T")
			if !ft.visible[reader] || ft.reader[reader] != "" {
				t.Fatal("reader toggle must leave draft editor open")
			}
		})
	}
}

func TestInboxPromotion(t *testing.T) {
	m, run := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "42"}, state.Ticket{ID: "43", Archived: true})
	m.deps.Cfg.Inbox.Filter = "is:open assigned:me"
	m.deps.Cfg.Inbox.Repo = "/path with spaces"
	run.Reply = func(c cmdrun.Cmd) (cmdrun.Result, error) {
		switch c.Argv[0] {
		case "asanamate":
			if !slices.Equal(c.Argv, []string{"asanamate", "list", "--filter", m.deps.Cfg.Inbox.Filter, "--format", "jsonl"}) {
				t.Fatal(c.Argv)
			}
			return cmdrun.Result{Stdout: `{"gid":"42","name":"Existing"}
{"gid":"43","name":"Archived"}
{"gid":"44","name":"Fix nav","permalink_url":"https://example.test"}
{"gid":"44","name":"Duplicate"}`}, nil
		}
		return cmdrun.Result{}, nil
	}
	m.Update(m.refreshInbox()())
	if m.rows[0].Text != "Inbox" || m.rows[0].Count != 1 || m.rows[1].Kind == CandidateRow {
		t.Fatal(m.rows)
	}
	press(m, "g")
	press(m, "enter")
	press(m, "down")
	if _, ok := m.selected(); ok || m.candidate() == nil || !strings.Contains(m.View().Content, "Fix nav") {
		t.Fatal(m.rows)
	}
	press(m, "enter")
	press(m, "tab")
	typeText(m, "fix/44")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	result := cmd()
	calls := run.Recorded()
	if !slices.Equal(calls[len(calls)-1].Argv, []string{m.deps.Self, "add", "--select", "--new-only", "--id", "44", "--title", "Fix nav", "--url", "https://example.test", "--repo", "/path with spaces", "--branch", "fix/44"}) {
		t.Fatal(calls[len(calls)-1])
	}
	m.Update(result)
	if m.dialog != nil {
		t.Fatal("dialog still open")
	}
	m.st.Tickets = append(m.st.Tickets, state.Ticket{ID: "44"})
	m.rebuild()
	if m.rows[0].Count != 0 {
		t.Fatal(m.rows)
	}
}

func TestLinkedChatPicker(t *testing.T) {
	m, ft := chatModel(t)
	m.deps.Run = &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		if !slices.Equal(c.Argv, []string{"asana-sessions", "list", "42", "--json"}) {
			t.Fatal(c.Argv)
		}
		return cmdrun.Result{Stdout: `{"version":1,"conversations":[{"task_gid":"42","session_id":"first","title":"One","provider":"claude"},{"task_gid":"42","session_id":"second","title":"Two","provider":"codex"}]}`}, nil
	}}
	cmd := m.key("C")
	m.Update(cmd())
	if !strings.Contains(m.View().Content, "Two") {
		t.Fatal(m.View().Content)
	}
	press(m, "down")
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(cmd())
	if got := ft.called("tmux respawn-pane"); len(got) != 1 || !strings.HasSuffix(got[0], "asana-sessions open 42 --provider codex --session second") {
		t.Fatal(got)
	}
}

func TestLinkedChatFocusesLivePane(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%9": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Chats: []state.Chat{{ID: "chat", SessionID: "thread", Provider: "claude", Pane: "%9"}}})
	m.openDialog(&sessionsDialog{id: "42", rows: []conversation{{Session: "thread", Provider: "claude", Activity: "active"}}})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || m.shown != "%9" || len(ft.called("tmux respawn-pane")) != 0 {
		t.Fatalf("shown %s, started another pane: %v", m.shown, cmd != nil)
	}
}

func TestInboxTicketReader(t *testing.T) {
	installTestReader(t)
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42"})
	m.deps.Cfg.Inbox.Filter = "is:open"
	m.inboxOpen = true
	m.Update(inboxMsg{items: []candidate{{ID: "44", Title: "One"}, {ID: "45", Title: "Two"}}})
	press(m, "g")
	press(m, "down")
	press(m, "T")
	first := m.reader
	if first.ReaderTicket != "44" || !ft.visible[first.ID] {
		t.Fatalf("reader %+v, status %q", first, m.status)
	}
	press(m, "down")
	press(m, "T")
	second := m.reader
	if second.ReaderTicket != "45" || ft.panes[first.ID] {
		t.Fatalf("reader not replaced: %+v", second)
	}
	press(m, "T")
	if m.reader.ID != "" || ft.panes[second.ID] {
		t.Fatal("reader not closed")
	}
	press(m, "T")
	last := m.reader.ID
	press(m, "G")
	if m.active != "42" || last == "" || ft.panes[last] {
		t.Fatalf("Inbox reader outlived the Inbox: active %q, %v", m.active, ft.calls)
	}
}

func TestInboxRowDetails(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	m.deps.Now = func() time.Time { return time.Date(2026, 12, 21, 23, 0, 0, 0, time.Local) }
	m.width = 40
	var item candidate
	if err := json.Unmarshal([]byte(`{"gid":"123456789","name":"Fix nav","due_on":"2026-12-19","memberships":[{"project":{"name":"Website"},"section":{"name":"New"}}]}`), &item); err != nil {
		t.Fatal(err)
	}
	got := ansi.Strip(strings.Join(m.renderCandidate(&item, "|", false), "\n"))
	want := "|o Fix nav                         ·6789\n|  Website · New                 2d late"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	for due, want := range map[string]string{"": "", "2026-12-21": "today", "2026-12-22": "tomorrow", "2026-12-23": "Wed", "2026-12-28": "Dec 28", "2027-01-04": "Jan 4 2027"} {
		if got := ansi.Strip(dueLabel(due, m.deps.Now())); got != want {
			t.Errorf("due %q: got %q, want %q", due, got, want)
		}
	}
}

func TestInboxScrollAndFailedRefresh(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	m.deps.Cfg.Inbox.Filter = "is:open"
	m.height = 4
	m.inboxOpen = true
	var items []candidate
	for i := range 10 {
		items = append(items, candidate{ID: fmt.Sprint(i), Title: fmt.Sprintf("Ticket %d", i)})
	}
	m.Update(inboxMsg{items: items})
	press(m, "G")
	m.Update(inboxMsg{err: fmt.Errorf("lookup failed")})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(strings.Split(view, "\n")[0], "INBOX") || !strings.Contains(view, "Ticket 9") || !strings.Contains(view, "lookup failed") {
		t.Fatal(view)
	}
}

// A ticket whose worktree has uncommitted changes shows the dirty mark
// before its ID.
func TestDirtyMarkerOnTicketRow(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "One", Profile: "default"})
	head := func() string { return strings.TrimRight(ansi.Strip(m.renderTicket("1", " ", false)[0]), " ") }
	if strings.HasSuffix(head(), "* 1") {
		t.Fatalf("clean ticket marked: %q", head())
	}
	m.dirty = map[string]bool{"1": true}
	if !strings.HasSuffix(head(), "* 1") {
		t.Fatalf("dirty ticket not marked: %q", head())
	}
}

var statusNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// statusModel has one ticket that needs the user, at a fixed time.
func statusModel(t *testing.T) (*Model, *time.Time) {
	t.Helper()
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "One", Profile: "default"})
	now := statusNow
	m.deps.Now = func() time.Time { return now }
	m.width = 80
	return m, &now
}

func refreshStatus(m *Model) {
	m.Update(m.deps.snapshot(context.Background(), false, nil))
}

func readStatus(t *testing.T, m *Model) status.File {
	t.Helper()
	f, ok, err := status.Read(m.deps.Store.Dir)
	if err != nil || !ok {
		t.Fatalf("status: ok=%v err=%v", ok, err)
	}
	return f
}

func TestPublishStatusWritesFile(t *testing.T) {
	m, _ := statusModel(t)
	refreshStatus(m)
	f := readStatus(t, m)
	tk := f.Ticket("1")
	if f.Counts["needs_you"] != 1 || tk == nil || tk.Group != "needs_you" || tk.Reason == "" || !tk.Since.Equal(statusNow) {
		t.Fatalf("%+v", f)
	}
	if strings.Contains(tk.Reason, "\x1b") {
		t.Fatalf("reason keeps ANSI: %q", tk.Reason)
	}
}

func TestPublishStatusThrottles(t *testing.T) {
	m, now := statusModel(t)
	refreshStatus(m)
	path := filepath.Join(m.deps.Store.Dir, "status.json")
	before, _ := os.Stat(path)
	*now = now.Add(30 * time.Second)
	refreshStatus(m)
	after, _ := os.Stat(path)
	if !after.ModTime().Equal(before.ModTime()) || !readStatus(t, m).UpdatedAt.Equal(statusNow) {
		t.Fatal("unchanged status rewritten within a minute")
	}
	*now = now.Add(31 * time.Second)
	refreshStatus(m)
	if !readStatus(t, m).UpdatedAt.Equal(*now) {
		t.Fatal("status not rewritten after a minute")
	}
}

// A reload keeps a ticket's age while its reason stays the same.
func TestSinceSurvivesRestart(t *testing.T) {
	m, _ := statusModel(t)
	refreshStatus(m)
	prev := readStatus(t, m)
	prev.Tickets[0].Since = statusNow.Add(-3 * time.Hour)
	if err := status.Write(m.deps.Store.Dir, prev); err != nil {
		t.Fatal(err)
	}
	m2 := New(m.deps)
	m2.Init()
	m2.width = 80
	refreshStatus(m2)
	if got := readStatus(t, m2).Ticket("1").Since; !got.Equal(statusNow.Add(-3 * time.Hour)) {
		t.Fatalf("since %v", got)
	}
	if line := ansi.Strip(m2.renderTicket("1", " ", false)[1]); !strings.Contains(line, "3h") {
		t.Fatalf("no age in %q", line)
	}
}

func TestSinceResetsOnReasonChange(t *testing.T) {
	m, now := statusModel(t)
	refreshStatus(m)
	*now = now.Add(time.Hour)
	if _, err := m.deps.Store.Update(func(s *state.State) error { s.Ticket("1").Draft = true; return nil }); err != nil {
		t.Fatal(err)
	}
	refreshStatus(m)
	if got := m.since["1"]; !got.Equal(*now) {
		t.Fatalf("since %v, want %v", got, *now)
	}
}

// A corrupt status file is ignored at startup and replaced by the next write.
func TestCorruptStatusIgnored(t *testing.T) {
	m, _ := statusModel(t)
	if err := os.WriteFile(filepath.Join(m.deps.Store.Dir, "status.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := New(m.deps)
	m2.Init()
	if m2.prevOK {
		t.Fatal("corrupt file read as a previous status")
	}
	refreshStatus(m2)
	readStatus(t, m2)
}

// Only Needs-you rows show how long they have waited.
func TestAgeOnlyOnNeedsYou(t *testing.T) {
	m, now := statusModel(t)
	refreshStatus(m)
	*now = now.Add(3 * time.Hour)
	if line := ansi.Strip(m.renderTicket("1", " ", false)[1]); !strings.Contains(line, "3h") {
		t.Fatalf("needs-you row without age: %q", line)
	}
	v := m.views["1"]
	v.Group = workflow.Working
	m.views["1"] = v
	if line := ansi.Strip(m.renderTicket("1", " ", false)[1]); strings.Contains(line, "3h") {
		t.Fatalf("working row with age: %q", line)
	}
}

// The sidebar publishes the Needs-you count as a global tmux option, set
// only when it changes.
func TestGlobalNeedsOption(t *testing.T) {
	ft := &fakeTmux{}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "1", Title: "One", Profile: "default"})
	sets := func() int {
		n := 0
		for _, c := range ft.called("tmux ") {
			if strings.Contains(c, "set-option -g @asanamux-needs ") {
				n++
			}
		}
		return n
	}
	refreshStatus(m)
	if !slices.ContainsFunc(ft.called("tmux "), func(c string) bool { return strings.Contains(c, "set-option -g @asanamux-needs 1") }) {
		t.Fatalf("needs count not set: %v", ft.called("tmux "))
	}
	before := sets()
	refreshStatus(m)
	if sets() != before {
		t.Fatal("unchanged count set again")
	}
}

// needsModel has three tickets that need the user, the first active.
func needsModel(t *testing.T) *Model {
	t.Helper()
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "One", Profile: "default"},
		state.Ticket{ID: "2", Title: "Two", Profile: "default"}, state.Ticket{ID: "3", Title: "Three", Profile: "default"})
	m.evaluate()
	return m
}

func askNext(t *testing.T, m *Model) {
	t.Helper()
	if _, err := m.deps.Store.Update(func(s *state.State) error { s.PendingNext = true; return nil }); err != nil {
		t.Fatal(err)
	}
	refreshStatus(m)
}

func pendingNext(t *testing.T, m *Model) bool {
	t.Helper()
	s, err := m.deps.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return s.PendingNext
}

func TestSelectNextCycles(t *testing.T) {
	m := needsModel(t)
	if m.active != "1" {
		t.Fatalf("active %q", m.active)
	}
	for _, want := range []string{"2", "3", "1"} {
		askNext(t, m)
		if row, _ := m.selected(); row.TicketID != want || m.active != want || pendingNext(t, m) {
			t.Fatalf("want %s: row=%+v active=%q", want, row, m.active)
		}
	}
}

func TestSelectNextRevealsHidden(t *testing.T) {
	m := needsModel(t)
	m.filter = "zzz"
	m.closed["Needs you"] = true
	m.rebuild()
	askNext(t, m)
	if row, _ := m.selected(); row.TicketID != "2" || m.filter != "" || m.closed["Needs you"] {
		t.Fatalf("row=%+v filter=%q closed=%v", row, m.filter, m.closed)
	}
}

func TestSelectNextWaitsForDialog(t *testing.T) {
	m := needsModel(t)
	m.openHelp()
	askNext(t, m)
	if !pendingNext(t, m) || m.active != "1" {
		t.Fatal("next applied while a dialog was open")
	}
	press(m, "esc")
	refreshStatus(m)
	if pendingNext(t, m) || m.active != "2" {
		t.Fatalf("next not applied after the dialog closed: active=%q", m.active)
	}
}

func TestSelectNextNothing(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{})
	askNext(t, m)
	if m.status != "Nothing needs you" || pendingNext(t, m) {
		t.Fatalf("status=%q", m.status)
	}
}

// tab toggles between the active ticket and the one before it.
func TestLastTicketToggles(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "A"}, state.Ticket{ID: "2", Title: "B"})
	press(m, "}")
	for _, want := range []string{"1", "2"} {
		press(m, "tab")
		if row, _ := m.selected(); row.TicketID != want || m.active != want {
			t.Fatalf("want %s: row=%+v active=%q", want, row, m.active)
		}
	}
}

func TestLastTicketArchived(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "A"}, state.Ticket{ID: "2", Title: "B"})
	press(m, "}")
	m.st.Ticket("1").Archived = true
	m.evaluate()
	press(m, "tab")
	if row, _ := m.selected(); row.TicketID != "2" || m.status != "No previous ticket" {
		t.Fatalf("row=%+v status=%q", row, m.status)
	}
}

func TestLastTicketNoneYet(t *testing.T) {
	m, _ := newTestModel(t, &fakeTmux{}, state.Ticket{ID: "1", Title: "A"})
	press(m, "tab")
	if m.status != "No previous ticket" {
		t.Fatalf("status %q", m.status)
	}
}

// restartModel starts a sidebar on tmux server "2:2" whose ticket has a
// chat that was live under the previous server, prevServer ("" for no
// previous status file).
func restartModel(t *testing.T, prevServer string, c state.Chat) *Model {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}, server: "2:2"}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Repo: t.TempDir(), Chats: []state.Chat{c}})
	m.deps.Cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"claude"}, Resume: []string{"claude", "--resume", "{session_id}"}}}
	if prevServer != "" {
		prev := status.File{Server: prevServer, Tickets: []status.Ticket{{ID: "42", Chats: []status.Chat{{ID: c.ID, Provider: c.Provider, Live: true}}}}}
		if err := status.Write(m.deps.Store.Dir, prev); err != nil {
			t.Fatal(err)
		}
	}
	m.Init()
	refreshStatus(m)
	return m
}

func storedPane(t *testing.T, m *Model) string {
	t.Helper()
	s, err := m.deps.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return s.Ticket("42").Chats[0].Pane
}

func TestResumeOfferAfterRestart(t *testing.T) {
	m := restartModel(t, "1:1", state.Chat{ID: "c1", Kind: "fix", Pane: "%9", SessionID: "s1", Provider: "claude", Dir: t.TempDir()})
	d, ok := m.dialog.(*resumeDialog)
	if !ok || len(d.chats) != 1 || storedPane(t, m) != "" {
		t.Fatalf("dialog %T %+v, pane %q", m.dialog, d, storedPane(t, m))
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.dialog != nil || cmd == nil {
		t.Fatalf("dialog %T, cmd %v", m.dialog, cmd)
	}
	msgs := []tea.Msg{cmd()}
	if batch, ok := msgs[0].(tea.BatchMsg); ok {
		msgs = nil
		for _, c := range batch {
			msgs = append(msgs, c())
		}
	}
	if started, ok := msgs[0].(chatStartedMsg); !ok || started.err != nil || started.chat.ID != "c1" {
		t.Fatalf("msg %+v", msgs[0])
	}
	if got := readStatus(t, m).Server; got != "2:2" {
		t.Fatalf("server %q", got)
	}
}

func TestNoResumeOfferSameServer(t *testing.T) {
	m := restartModel(t, "2:2", state.Chat{ID: "c1", Kind: "fix", Pane: "%9", SessionID: "s1", Provider: "claude"})
	if m.dialog != nil || storedPane(t, m) != "%9" {
		t.Fatalf("dialog %T, pane %q", m.dialog, storedPane(t, m))
	}
}

func TestNoResumeOfferWithoutPrevious(t *testing.T) {
	m := restartModel(t, "", state.Chat{ID: "c1", Kind: "fix", Pane: "%9", SessionID: "s1", Provider: "claude"})
	if m.dialog != nil || storedPane(t, m) != "%9" {
		t.Fatalf("dialog %T, pane %q", m.dialog, storedPane(t, m))
	}
}

// A chat that cannot resume is not offered, but its stale pane is cleared.
func TestResumeSkipsUnresumable(t *testing.T) {
	m := restartModel(t, "1:1", state.Chat{ID: "c1", Kind: "fix", Pane: "%9", Provider: "claude"})
	if m.dialog != nil || storedPane(t, m) != "" {
		t.Fatalf("dialog %T, pane %q", m.dialog, storedPane(t, m))
	}
}

// The age stays in sight on a default-width sidebar, where long reasons
// are cut.
func TestNeedsYouAgeFitsNarrowSidebar(t *testing.T) {
	m, now := statusModel(t)
	m.width = 36
	refreshStatus(m)
	*now = now.Add(3 * time.Hour)
	if line := ansi.Strip(m.renderTicket("1", " ", false)[1]); !strings.Contains(line, "3h") {
		t.Fatalf("age cut from %q", line)
	}
}
