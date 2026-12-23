package ui

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// Refresh intervals: facts every fast tick, provider lookups every slow one.
const (
	fastRefresh = 5 * time.Second
	slowRefresh = time.Minute
)

// snapshotMsg is everything one refresh read.
type snapshotMsg struct {
	state  state.State
	panes  map[string]tmux.PaneInfo
	repos  map[string][]gitfacts.Repo
	dirty  map[string]bool         // tickets whose worktree has uncommitted changes
	agents map[string]agentsrc.Row // by chat ID
	prs    []prs.PR
	slow   bool
	errs   []string
}

// snapshot reads state, panes, agents, and git facts; when slow it also reads
// remotes to ask merge request providers, and clears drafts that are no
// longer waiting. It also checks for replies to watched tickets.
func (d Deps) snapshot(ctx context.Context, slow bool, prevPRs []prs.PR) snapshotMsg {
	return d.read(ctx, slow, prevPRs, "")
}

// ticketSnapshot reads what one ticket's summary shows: state, panes,
// agents, and the ticket's git facts.
func (d Deps) ticketSnapshot(ctx context.Context, id string) snapshotMsg {
	return d.read(ctx, false, nil, id)
}

// read is a snapshot of every ticket, or of only the one named.
func (d Deps) read(ctx context.Context, slow bool, prevPRs []prs.PR, only string) snapshotMsg {
	msg := snapshotMsg{repos: map[string][]gitfacts.Repo{}, dirty: map[string]bool{}, agents: map[string]agentsrc.Row{}, prs: prevPRs, slow: slow}
	fail := func(what string, err error) {
		if err != nil {
			msg.errs = append(msg.errs, what+": "+err.Error())
		}
	}
	var err error
	if slow {
		fail("drafts", d.clearPostedDrafts(ctx))
	}
	msg.state, err = d.Store.Load()
	fail("state", err)
	msg.panes, err = d.Tmux.Panes(ctx)
	fail("tmux", err)
	var rows []agentsrc.Row
	if len(d.Cfg.Agents.Command) > 0 {
		rows, _ = agentsrc.List(ctx, d.Run, d.Cfg.Agents.Command, d.Cfg.Agents.States)
	}
	sessions := map[string]state.Chat{}
	var refs []prs.TicketRef
	for i := range msg.state.Tickets {
		t := &msg.state.Tickets[i]
		if t.Archived || only != "" && t.ID != only {
			continue
		}
		var running []state.Chat
		for _, c := range t.Chats {
			info := msg.panes[c.Pane]
			if c.Pane != "" && !info.Dead && !info.SuspendedAt.IsZero() {
				// The agent is gone or not back yet: its ticket stays where
				// the last state put it.
				msg.agents[c.ID] = agentsrc.Row{Path: c.Dir, Status: info.AgentState, State: info.AgentState, Target: c.Pane,
					Provider: c.Provider, SessionID: c.SessionID, Last: true}
			}
			// Another agent in the same directory must not pass for this one.
			if !info.Suspended() {
				running = append(running, c)
			}
		}
		maps.Copy(msg.agents, agentsrc.Match(running, rows))
		for _, c := range t.Chats {
			row := msg.agents[c.ID]
			pane, live := msg.panes[c.Pane]
			if live && !pane.Dead && c.SessionID == "" && row.SessionID != "" && row.MatchesPane(c) {
				c.SessionID = row.SessionID
				sessions[c.ID] = c
			}
		}
		if slow && t.Feedback != nil && t.Feedback.Reply == "" {
			fail(t.ID+" feedback", d.checkFeedback(ctx, t))
		}
		if t.Worktree == "" {
			continue
		}
		p := d.profile(*t)
		dirty, err := d.Git.Dirty(ctx, t.Worktree, p.Repos)
		fail(t.ID+" dirty", err)
		msg.dirty[t.ID] = dirty
		if t.Branch == "" {
			continue
		}
		repos, err := d.Git.Touched(ctx, t.Worktree, t.Branch, p.Base, p.Repos)
		fail(t.ID, err)
		msg.repos[t.ID] = repos
		if !slow {
			continue
		}
		ref := prs.TicketRef{GID: t.ID, URL: t.URL, Branch: t.Branch}
		for _, step := range t.Steps {
			repos = gitfacts.WithLinked(repos, t.Worktree, step.Links)
		}
		for _, r := range repos {
			ref.Repos = append(ref.Repos, prs.RepoRef{Path: r.Path, Remotes: d.remotes(ctx, r.Path)})
		}
		if len(ref.Repos) > 0 {
			refs = append(refs, ref)
		}
	}
	if len(sessions) > 0 {
		// A concurrent resume may have replaced the pane since the poll.
		updated, err := d.Store.Update(func(st *state.State) error {
			for i := range st.Tickets {
				for j := range st.Tickets[i].Chats {
					c := &st.Tickets[i].Chats[j]
					if found, ok := sessions[c.ID]; ok && c.Pane == found.Pane && c.SessionID == "" {
						c.SessionID = found.SessionID
					}
				}
			}
			return nil
		})
		fail("chat sessions", err)
		if err == nil {
			msg.state = updated
		}
	}
	if slow && len(d.Cfg.PullRequests.Commands) > 0 {
		found, err := prs.Lookup(ctx, d.Run, d.Cfg.PullRequests.Commands, refs)
		fail("merge requests", err)
		if found != nil || err == nil {
			msg.prs = found
		}
	}
	return msg
}

// clearPostedDrafts asks comment.draft_exists about each waiting draft and
// clears the badge of those that are gone.
func (d Deps) clearPostedDrafts(ctx context.Context) error {
	if len(d.Cfg.Comment.DraftExists) == 0 {
		return nil
	}
	s, err := d.Store.Load()
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	for _, t := range s.Tickets {
		if !t.Draft || t.Archived {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		r, err := d.Run.Run(dctx, cmdrun.Cmd{Argv: cmdrun.Expand(d.Cfg.Comment.DraftExists, cmdrun.Vars{"id": t.ID})})
		cancel()
		if err == nil && r.ExitCode == 1 {
			gone[t.ID] = true
		}
	}
	if len(gone) == 0 {
		return nil
	}
	_, err = d.Store.Update(func(s *state.State) error {
		for i := range s.Tickets {
			if gone[s.Tickets[i].ID] {
				s.Tickets[i].Draft = false
			}
		}
		return nil
	})
	return err
}

// remotes lists a repo's fetch remotes, origin first.
func (d Deps) remotes(ctx context.Context, repo string) []prs.Remote {
	r, err := d.Run.Run(ctx, cmdrun.Cmd{Argv: []string{"git", "-C", repo, "remote", "-v"}})
	if err != nil || r.ExitCode != 0 {
		return nil
	}
	var out []prs.Remote
	for _, line := range strings.Split(r.Stdout, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[2] == "(fetch)" {
			rem := prs.Remote{Name: f[0], URL: f[1]}
			if rem.Name == "origin" {
				out = append([]prs.Remote{rem}, out...)
			} else {
				out = append(out, rem)
			}
		}
	}
	return out
}

func commandOutput(run cmdrun.Runner, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(bgctx(), 30*time.Second)
	defer cancel()
	r, err := run.Run(ctx, cmdrun.Cmd{Argv: argv})
	if err != nil {
		return "", err
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("%s: %s", argv[0], cmp.Or(singleLine(r.Stderr), fmt.Sprintf("exit %d", r.ExitCode)))
	}
	return r.Stdout, nil
}

func singleLine(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), " ") }
