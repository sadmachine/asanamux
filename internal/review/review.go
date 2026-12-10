// Package review lists a ticket's commits for review and drives the Hunk
// window that shows them.
package review

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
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

// Reload shows sha in the Hunk window open on repo.
func (h Hunk) Reload(ctx context.Context, repo, sha string) error {
	_, err := h.hunk(ctx, "reload", "--repo", repo, "--", "show", sha)
	return err
}

// Context returns what the Hunk window open on repo is showing.
func (h Hunk) Context(ctx context.Context, repo string) (Location, error) {
	out, err := h.hunk(ctx, "context", "--repo", repo, "--json")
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
