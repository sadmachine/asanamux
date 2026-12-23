// Package tmuxtest runs tests against a private tmux server, with stand-ins
// for the programs asanamux starts in its panes.
package tmuxtest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// Agent is one row the stand-in agents command prints.
type Agent struct{ Dir, State, Provider, Session string }

// Window is one Hunk window the stand-in `hunk session` knows.
type Window struct {
	Pane, Repo, Revision string
	Notes                int
}

// World is a private tmux server and the tools around it. As a Runner it
// answers the agents command and `hunk session`, and runs anything else.
type World struct {
	Tmux tmux.Client
	// Dir holds the stand-ins' files: each writes its arguments to a log
	// there. A file named fail-<program> makes that program exit at once.
	Dir string

	mu     sync.Mutex
	agents []Agent
	hunks  []Window
}

const viewer = `#!/bin/sh
echo "$@" >> %[1]s/%[2]s.log
if [ -e %[1]s/fail-%[2]s ]; then echo "%[2]s broke"; exit 3; fi
printf '\033[?25l%[2]s %%s' "$*"
exec sleep 600
`

// The agent takes a moment to start, then echoes a prompt and records input.
const agent = `#!/bin/sh
echo "$@" >> %[1]s/agent.log
if [ -e %[1]s/fail-agent ]; then echo "No conversation found"; exit 1; fi
sleep 0.3
printf '\033[?2004hwelcome\n❯ '
while read -r line; do echo "$line" >> %[1]s/input.log; printf '❯ '; done
`

// New starts a private server with the main session: a sidebar and a work
// pane, both returned. The user's own tmux and config are never used.
func New(t *testing.T) (w *World, side, work string) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	w = &World{Dir: t.TempDir()}
	for name, script := range map[string]string{"reader": viewer, "draft": viewer, "hunk": viewer, "agent": agent} {
		text := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(script, "%[1]s", w.Dir), "%[2]s", name), "%%", "%")
		if err := os.WriteFile(filepath.Join(w.Dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", w.Dir)
	t.Setenv("XDG_CONFIG_HOME", w.Dir)
	t.Setenv("PATH", w.Dir+":"+os.Getenv("PATH"))
	w.Tmux = tmux.Client{Socket: fmt.Sprintf("asanamux-world-%d-%d", os.Getpid(), time.Now().UnixNano()), Run: w}
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", w.Tmux.Socket, "kill-server").Run() })
	idle := []string{"sleep", "600"}
	side, err := w.Tmux.NewSession(t.Context(), tmux.Main, "", idle)
	if err != nil {
		t.Fatal(err)
	}
	if work, err = w.Tmux.Split(t.Context(), side, 25, tmux.PaneSpec{Argv: idle}); err != nil {
		t.Fatal(err)
	}
	return w, side, work
}

// Config uses the stand-ins for everything a pane runs.
func (w *World) Config() config.Config {
	cfg := config.Default()
	cfg.Symbols = config.SymbolsASCII
	cfg.Ticket.Read = []string{"reader", "{id}"}
	cfg.Comment.Review = []string{"draft", "{id}"}
	cfg.Agents.Command = []string{"agents"}
	cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"agent"}, Resume: []string{"agent", "--resume", "{session_id}"}}}
	return cfg
}

// Store returns an empty store holding tickets.
func Store(t *testing.T, tickets ...state.Ticket) state.Store {
	t.Helper()
	st := state.Store{Dir: t.TempDir()}
	if _, err := st.Update(func(s *state.State) error { s.Tickets = tickets; return nil }); err != nil {
		t.Fatal(err)
	}
	return st
}

// SetAgents replaces the agents command's rows.
func (w *World) SetAgents(agents ...Agent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.agents = agents
}

// SetHunks replaces the open Hunk windows.
func (w *World) SetHunks(hunks ...Window) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hunks = hunks
}

// Run implements cmdrun.Runner.
func (w *World) Run(ctx context.Context, c cmdrun.Cmd) (cmdrun.Result, error) {
	w.mu.Lock()
	agents, hunks := w.agents, w.hunks
	w.mu.Unlock()
	switch {
	case c.Argv[0] == "agents":
		var b strings.Builder
		for _, a := range agents {
			fmt.Fprintf(&b, "%s\t%s\t\t\t\t\t\t%s\t%s\t\n", a.Dir, a.State, a.Provider, a.Session)
		}
		return cmdrun.Result{Stdout: b.String()}, nil
	case len(c.Argv) > 3 && c.Argv[0] == "hunk" && c.Argv[1] == "session":
		return hunkSession(hunks, c.Argv[2:])
	}
	return cmdrun.Exec{}.Run(ctx, c)
}

type object = map[string]any

func hunkSession(hunks []Window, args []string) (cmdrun.Result, error) {
	reply := object{}
	switch args[0] {
	case "list":
		list := []object{}
		for _, h := range hunks {
			list = append(list, object{"sessionId": "h" + h.Pane, "repoRoot": h.Repo, "review": object{"revision": h.Revision},
				"terminal": object{"locations": []object{{"source": "tmux", "paneId": h.Pane}}}})
		}
		reply["sessions"] = list
	case "comment":
		notes := []object{}
		for _, h := range hunks {
			for range h.Notes {
				if args[2] == "h"+h.Pane {
					notes = append(notes, object{"noteId": "user:1"})
				}
			}
		}
		reply["comments"] = notes
	case "context":
		reply["context"] = object{"review": object{"revision": "abcdef123"}, "selectedFile": object{"path": "f.go"}}
	}
	b, err := json.Marshal(reply)
	return cmdrun.Result{Stdout: string(b)}, err
}

// Format reads a tmux format for pane.
func (w *World) Format(t *testing.T, pane, format string) string {
	t.Helper()
	out, err := exec.Command("tmux", "-L", w.Tmux.Socket, "display-message", "-p", "-t", pane, format).Output()
	if err != nil {
		t.Fatalf("%s of %s: %v", format, pane, err)
	}
	return strings.TrimSpace(string(out))
}

// Keys types into pane.
func (w *World) Keys(t *testing.T, pane string, keys ...string) {
	t.Helper()
	if err := exec.Command("tmux", append([]string{"-L", w.Tmux.Socket, "send-keys", "-t", pane}, keys...)...).Run(); err != nil {
		t.Fatal(err)
	}
}

// Text is what pane shows.
func (w *World) Text(t *testing.T, pane string) string {
	t.Helper()
	s, err := w.Tmux.Screen(t.Context(), pane)
	if err != nil {
		t.Fatal(err)
	}
	return s.Text
}

// Log is what the named stand-in wrote.
func (w *World) Log(name string) string {
	b, _ := os.ReadFile(filepath.Join(w.Dir, name+".log"))
	return strings.TrimSpace(string(b))
}

// Fail makes the named program exit at once, or run again.
func (w *World) Fail(t *testing.T, name string, fail bool) {
	t.Helper()
	path := filepath.Join(w.Dir, "fail-"+name)
	err := os.WriteFile(path, nil, 0o600)
	if !fail {
		err = os.Remove(path)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Panes reads every pane.
func (w *World) Panes(t *testing.T) map[string]tmux.PaneInfo {
	t.Helper()
	panes, err := w.Tmux.Panes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return panes
}

// ParkedSince pretends pane was parked for d.
func (w *World) ParkedSince(t *testing.T, pane string, d time.Duration) {
	t.Helper()
	if err := w.Tmux.SetOptions(t.Context(), tmux.PaneOption(pane, tmux.ParkedOption, fmt.Sprint(time.Now().Add(-d).Unix()))); err != nil {
		t.Fatal(err)
	}
}

// Wait polls until ok, for things other processes do.
func Wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
