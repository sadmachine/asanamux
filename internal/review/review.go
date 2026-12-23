// Package review lists a ticket's commits for review and drives the Hunk
// window that shows them.
package review

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/gitfacts"
)

// Item is one commit in the review queue.
type Item struct {
	Repo     gitfacts.Repo
	Commit   gitfacts.Commit
	Reviewed bool
}

// Queue lists every commit, repo by repo in the given order, oldest first.
func Queue(repos []gitfacts.Repo, reviewed []string) []Item {
	var out []Item
	for _, r := range repos {
		for _, c := range r.Commits {
			out = append(out, Item{Repo: r, Commit: c, Reviewed: slices.Contains(reviewed, c.SHA)})
		}
	}
	return out
}

// Location is what a Hunk window shows: the commit, file, and the first new
// line of the selected hunk.
type Location struct {
	SHA, File string
	Line      int
}

// Hunk talks to live Hunk windows through `hunk session`.
type Hunk struct{ Run cmdrun.Runner }

func (h Hunk) hunk(ctx context.Context, args ...string) (string, error) {
	r, err := h.Run.Run(ctx, cmdrun.Cmd{Argv: append([]string{"hunk", "session"}, args...)})
	if err != nil {
		return "", fmt.Errorf("hunk session %s: %w", args[0], err)
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("hunk session %s: %s", args[0], strings.TrimSpace(r.Stderr+r.Stdout))
	}
	return r.Stdout, nil
}

// Session is one live Hunk window and the tmux pane it runs in.
type Session struct{ ID, Repo, Pane, Revision string }

// Sessions lists the live Hunk windows.
func (h Hunk) Sessions(ctx context.Context) ([]Session, error) {
	out, err := h.hunk(ctx, "list", "--json")
	if err != nil {
		return nil, err
	}
	var reply struct {
		Sessions []struct {
			SessionID string `json:"sessionId"`
			RepoRoot  string `json:"repoRoot"`
			Review    struct {
				Revision string `json:"revision"`
			} `json:"review"`
			Terminal struct {
				Locations []struct {
					Source string `json:"source"`
					PaneID string `json:"paneId"`
				} `json:"locations"`
			} `json:"terminal"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return nil, fmt.Errorf("hunk session list: %w", err)
	}
	var list []Session
	for _, s := range reply.Sessions {
		ses := Session{ID: s.SessionID, Repo: s.RepoRoot, Revision: s.Review.Revision}
		for _, l := range s.Terminal.Locations {
			if l.Source == "tmux" {
				ses.Pane = l.PaneID
			}
		}
		list = append(list, ses)
	}
	return list, nil
}

// inPane returns the id of the Hunk session running in pane. Hunk's --repo
// cannot pick between two windows on one repo; the pane can.
func (h Hunk) inPane(ctx context.Context, pane string) (string, error) {
	list, err := h.Sessions(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range list {
		if s.Pane == pane {
			return s.ID, nil
		}
	}
	return "", fmt.Errorf("no Hunk window in pane %s", pane)
}

// Disposable reports whether the Hunk window in pane can be closed and opened
// again on sha without losing anything: it shows sha and holds no notes. Hunk
// keeps notes only in memory. A note still being typed is not listed, so the
// caller must look for that on the screen.
func (h Hunk) Disposable(ctx context.Context, pane, sha string) (bool, error) {
	list, err := h.Sessions(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(list, func(s Session) bool { return s.Pane == pane && s.Revision == sha })
	if i < 0 {
		return false, nil
	}
	out, err := h.hunk(ctx, "comment", "list", list[i].ID, "--type", "all", "--json")
	if err != nil {
		return false, err
	}
	var reply struct {
		Comments *[]json.RawMessage `json:"comments"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return false, fmt.Errorf("hunk session comment: %w", err)
	}
	return reply.Comments != nil && len(*reply.Comments) == 0, nil
}

// Reload shows sha in the Hunk window in pane.
func (h Hunk) Reload(ctx context.Context, pane, sha string) error {
	id, err := h.inPane(ctx, pane)
	if err != nil {
		return err
	}
	_, err = h.hunk(ctx, "reload", id, "--", "show", sha)
	return err
}

// Context returns what the Hunk window in pane is showing.
func (h Hunk) Context(ctx context.Context, pane string) (Location, error) {
	id, err := h.inPane(ctx, pane)
	if err != nil {
		return Location{}, err
	}
	out, err := h.hunk(ctx, "context", id, "--json")
	if err != nil {
		return Location{}, err
	}
	var reply struct {
		Context struct {
			Review struct {
				Revision string `json:"revision"`
			} `json:"review"`
			SelectedFile struct {
				Path string `json:"path"`
			} `json:"selectedFile"`
			SelectedHunk struct {
				NewRange []int `json:"newRange"`
			} `json:"selectedHunk"`
		} `json:"context"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return Location{}, fmt.Errorf("hunk session context: %w", err)
	}
	c := reply.Context
	loc := Location{SHA: c.Review.Revision, File: c.SelectedFile.Path}
	if len(c.SelectedHunk.NewRange) > 0 {
		loc.Line = c.SelectedHunk.NewRange[0]
	}
	return loc, nil
}

// NoteText formats a review note for the fix chat.
func NoteText(repoRel string, loc Location, note string) string {
	place := loc.File
	if loc.Line > 0 {
		place = fmt.Sprintf("%s:%d", loc.File, loc.Line)
	}
	return fmt.Sprintf("Review: %s %s %s — %s", repoRel, loc.SHA[:min(7, len(loc.SHA))], place, note)
}
