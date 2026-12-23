// Package agentsrc reads running agents from an agents command that speaks
// asanamate's agent source protocol: one tab-separated line per agent.
package agentsrc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/state"
)

// Agent states.
const (
	Waiting   = "waiting"
	Working   = "working"
	Completed = "completed"
	Idle      = "idle"
	Unknown   = "unknown"
)

// Row is one running agent.
type Row struct {
	Path, Status, State, Target, Title, Branch, Repo, TaskID, Provider, SessionID string
	// Last marks the state a chat had when it was suspended; the source does
	// not report it now.
	Last bool
}

// List runs the agents command and parses its rows.
func List(ctx context.Context, run cmdrun.Runner, command []string, states map[string][]string) ([]Row, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := run.Run(ctx, cmdrun.Cmd{Argv: cmdrun.Expand(command, nil)})
	if err != nil {
		return nil, err
	}
	if r.ExitCode != 0 {
		return nil, fmt.Errorf("%s: exit %d", command[0], r.ExitCode)
	}
	return Parse(r.Stdout, states), nil
}

// AtRest reports an agent that finished its work and waits for input.
func (r Row) AtRest() bool { return r.State == Idle || r.State == Completed }

// Parse reads agent lines. A status equal to a state name (any case) maps to
// it, states maps more statuses to each state, and anything else is unknown.
func Parse(out string, states map[string][]string) []Row {
	var rows []Row
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		for len(f) < 10 {
			f = append(f, "")
		}
		rows = append(rows, Row{Path: f[0], Status: f[1], State: stateOf(f[1], states), Target: f[2], Title: f[3],
			Branch: f[4], Repo: f[5], TaskID: f[6], Provider: f[7], SessionID: f[8]})
	}
	return rows
}

func stateOf(status string, states map[string][]string) string {
	for _, s := range []string{Waiting, Working, Completed, Idle} {
		if strings.EqualFold(status, s) {
			return s
		}
	}
	for s, statuses := range states {
		for _, v := range statuses {
			if strings.EqualFold(status, v) {
				return s
			}
		}
	}
	return Unknown
}

// MatchesPane recognizes tmux pane IDs and ccmux's Codex target format.
func (r Row) MatchesPane(c state.Chat) bool {
	return strings.HasPrefix(c.Pane, "%") && r.Provider == c.Provider && r.Path == c.Dir &&
		(r.Target == c.Pane || c.Provider == "codex" && r.Target == "codex_pane"+strings.TrimPrefix(c.Pane, "%"))
}

// Match pairs chats by session ID, then by pane, then by directory.
// Only use a pane or directory when it identifies one unclaimed row.
func Match(chats []state.Chat, rows []Row) map[string]Row {
	out := map[string]Row{}
	claimed := make([]bool, len(rows))
	for _, c := range chats {
		if c.SessionID == "" {
			continue
		}
		for i, r := range rows {
			if !claimed[i] && r.SessionID == c.SessionID {
				out[c.ID], claimed[i] = r, true
				break
			}
		}
	}
	for _, matches := range []func(Row, state.Chat) bool{
		Row.MatchesPane,
		func(r Row, c state.Chat) bool { return r.Path == c.Dir },
	} {
		for _, c := range chats {
			if _, ok := out[c.ID]; ok {
				continue
			}
			found := -1
			for i, r := range rows {
				if claimed[i] || !matches(r, c) {
					continue
				}
				if found >= 0 {
					found = -2
					break
				}
				found = i
			}
			if found >= 0 {
				out[c.ID], claimed[found] = rows[found], true
			}
		}
	}
	return out
}
