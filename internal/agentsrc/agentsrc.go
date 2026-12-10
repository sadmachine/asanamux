// Package agentsrc reads running agents from an agents command that speaks
// asanamate's agent source protocol: one tab-separated line per agent.
package agentsrc

import (
	"strings"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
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
}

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

// Match pairs chats with agent rows, keyed by chat ID: by session id when the
// chat has one, else by the only unclaimed row whose path is the chat's dir.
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
	for _, c := range chats {
		if _, ok := out[c.ID]; ok {
			continue
		}
		found := -1
		for i, r := range rows {
			if claimed[i] || r.Path != c.Dir {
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
	return out
}
