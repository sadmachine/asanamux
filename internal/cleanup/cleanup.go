// Package cleanup finds ticket worktrees whose work is merged and removes
// them. It never deletes branches.
package cleanup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// Candidate is a worktree that can be removed.
type Candidate struct {
	TicketID, Title, Worktree string
}

// Cleaner checks and removes ticket worktrees.
type Cleaner struct {
	Cfg   config.Config
	Git   gitfacts.Git
	Run   cmdrun.Runner
	Store state.Store
	Tmux  tmux.Client
}

func (c Cleaner) profile(t state.Ticket) config.Profile {
	if p, ok := c.Cfg.Profile(t.Profile); ok {
		return p
	}
	return config.Default().Profiles[0]
}

// Eligible reports whether a ticket's worktree is clean and its branch is
// merged into cleanup.merged_into in every repo (or a merge request for that
// repo is merged). When not, it says why. Any failed fetch blocks removal.
// The branch must have commits (or a merged request) in at least one repo: a
// new branch sits inside merged_into but holds no work yet.
func (c Cleaner) Eligible(ctx context.Context, t state.Ticket, merged []prs.PR) (bool, string, error) {
	if t.Feedback != nil {
		return false, "feedback pending", nil
	}
	if t.Worktree == "" || t.Branch == "" {
		return false, "no worktree", nil
	}
	if fi, err := os.Stat(t.Worktree); err != nil || !fi.IsDir() {
		return false, "worktree is missing", nil
	}
	into := c.Cfg.Cleanup.MergedInto
	p := c.profile(t)
	// A merged request can target an intermediate branch such as next.
	tracked := false
	for _, step := range p.Steps {
		if step.Type != config.StepCheck {
			continue
		}
		if mr := t.Steps[step.After]; len(mr.Links) > 0 {
			tracked = true
			if status := t.Steps[step.Key()].Status; !mr.Closed || status != state.StatusDone && status != state.StatusSkipped {
				return false, "waiting for " + step.Key(), nil
			}
		}
	}
	repos := c.Git.Candidates(t.Worktree, p.Repos)
	rel := func(path string) string {
		r, _ := filepath.Rel(t.Worktree, path)
		return r
	}
	for _, repo := range repos {
		if err := c.Git.Fetch(ctx, repo); err != nil {
			return false, "fetch failed: " + err.Error(), nil
		}
	}
	for _, repo := range repos {
		clean, err := c.Git.Clean(ctx, repo)
		if err != nil {
			return false, "", err
		}
		if !clean {
			return false, "uncommitted changes in " + rel(repo), nil
		}
	}
	worked := false
	for _, repo := range repos {
		if !c.Git.HasBranch(ctx, repo, t.Branch) {
			continue
		}
		ok, err := c.Git.Merged(ctx, repo, t.Branch, into)
		if err != nil {
			return false, fmt.Sprintf("cannot check %s against %s: %v", rel(repo), into, err), nil
		}
		byPR := !tracked && prMerged(merged, t.ID, repo)
		if !ok && !byPR {
			return false, fmt.Sprintf("not merged into %s in %s", into, rel(repo)), nil
		}
		worked = worked || byPR || c.Git.Moved(ctx, repo, t.Branch)
	}
	if !worked {
		return false, "no commits yet", nil
	}
	return true, "", nil
}

func prMerged(list []prs.PR, ticketID, repo string) bool {
	for _, p := range list {
		if p.TicketGID == ticketID && p.State == "merged" && (p.Repo == "" || p.Repo == repo) {
			return true
		}
	}
	return false
}

// Candidates lists the tickets whose worktrees can be removed.
func (c Cleaner) Candidates(ctx context.Context, tickets []state.Ticket, merged []prs.PR) ([]Candidate, error) {
	var out []Candidate
	var errs []error
	for _, t := range tickets {
		if t.Archived || t.Worktree == "" {
			continue
		}
		ok, _, err := c.Eligible(ctx, t, merged)
		errs = append(errs, err)
		if ok {
			out = append(out, Candidate{TicketID: t.ID, Title: t.Title, Worktree: t.Worktree})
		}
	}
	return out, errors.Join(errs...)
}

// Remove runs workspace.remove for the worktree, then archives the ticket.
// Branches stay.
func (c Cleaner) Remove(ctx context.Context, cand Candidate) error {
	s, err := c.Store.Load()
	if err != nil {
		return err
	}
	t := s.Ticket(cand.TicketID)
	if t == nil {
		return fmt.Errorf("no ticket %s", cand.TicketID)
	}
	if t.Feedback != nil {
		return fmt.Errorf("ticket %s has feedback pending", t.ID)
	}
	res, err := c.Run.Run(ctx, cmdrun.Cmd{
		Argv: cmdrun.Expand(c.Cfg.Workspace.Remove, cmdrun.Vars{"path": cand.Worktree, "repo": t.Repo, "id": t.ID, "branch": t.Branch}),
		Dir:  t.Repo,
	})
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("exit %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	if err != nil {
		return fmt.Errorf("removing %s: %w", cand.Worktree, err)
	}
	return c.archive(ctx, cand.TicketID, true)
}

// Archive archives a ticket, removing its worktree when it is Eligible. It
// returns whether the worktree was removed, and why not when it was kept.
func (c Cleaner) Archive(ctx context.Context, ticketID string, merged []prs.PR) (bool, string, error) {
	s, err := c.Store.Load()
	if err != nil {
		return false, "", err
	}
	t := s.Ticket(ticketID)
	if t == nil {
		return false, "", fmt.Errorf("no ticket %s", ticketID)
	}
	if t.Worktree != "" {
		ok, why, err := c.Eligible(ctx, *t, merged)
		if err != nil {
			return false, "", err
		}
		if ok {
			err := c.Remove(ctx, Candidate{TicketID: t.ID, Title: t.Title, Worktree: t.Worktree})
			return err == nil, "", err
		}
		return false, why, c.archive(ctx, ticketID, false)
	}
	return false, "", c.archive(ctx, ticketID, false)
}

// archive hides the ticket and closes its panes, so they do not linger in the
// park session. Chats and steps close even on screen; other panes on screen
// are left for ClosePanes to close once they are parked.
func (c Cleaner) archive(ctx context.Context, id string, removed bool) error {
	var panes []string
	_, err := c.Store.Update(func(s *state.State) error {
		t := s.Ticket(id)
		if t == nil {
			return nil
		}
		t.Archived = true
		t.Feedback = nil
		if removed {
			t.Worktree = ""
		}
		for _, ch := range t.Chats {
			panes = append(panes, ch.Pane)
		}
		for _, st := range t.Steps {
			panes = append(panes, st.Pane)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range panes {
		if p != "" {
			_ = c.Tmux.Kill(ctx, p)
		}
	}
	// The ticket is archived either way, and the sidebar tries again later.
	_, _ = c.ClosePanes(ctx)
	return nil
}
