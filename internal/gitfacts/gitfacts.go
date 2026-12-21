// Package gitfacts reads what a ticket's branch holds across the ticket
// worktree and the nested repos a profile lists.
package gitfacts

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sadmachine/asanamux/internal/cmdrun"
)

// Commit is one commit on a ticket branch.
type Commit struct{ SHA, Subject string }

// Repo is a repo the ticket branch has commits in. Rel is its path relative
// to the worktree ("." for the worktree itself).
type Repo struct {
	Path, Rel string
	Commits   []Commit
	OriginTip string   // remote-tracking commit used to compute Unpushed
	Unpushed  []string // exact commit IDs ahead of origin, or all ticket commits for a new branch
}

// Git reads facts by running git.
type Git struct{ Run cmdrun.Runner }

func (g Git) git(ctx context.Context, repo string, args ...string) (cmdrun.Result, error) {
	return g.Run.Run(ctx, cmdrun.Cmd{Argv: append([]string{"git", "-C", repo}, args...), Env: []string{"GIT_TERMINAL_PROMPT=0"}})
}

func (g Git) out(ctx context.Context, repo string, args ...string) (string, error) {
	r, err := g.git(ctx, repo, args...)
	if err != nil {
		return "", err
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("git %s in %s: %s", args[0], repo, strings.TrimSpace(r.Stderr))
	}
	return r.Stdout, nil
}

func (g Git) hasRef(ctx context.Context, repo, ref string) bool {
	r, err := g.git(ctx, repo, "rev-parse", "--verify", "--quiet", ref)
	return err == nil && r.ExitCode == 0
}

// Body reads only the requested commit's description, preserving indentation.
func (g Git) Body(ctx context.Context, repo, sha string) (string, error) {
	body, err := g.out(ctx, repo, "show", "-s", "--no-notes", "--no-show-signature", "--format=%b", "--end-of-options", sha, "--")
	return strings.TrimRight(body, "\r\n"), err
}

// Candidates returns the worktree and every repo the patterns match under
// it, in that order, skipping paths that are not git checkouts.
func (g Git) Candidates(worktree string, repos []string) []string {
	out := []string{worktree}
	seen := map[string]bool{worktree: true}
	for _, pattern := range repos {
		matches, _ := filepath.Glob(filepath.Join(worktree, pattern))
		for _, m := range matches {
			if _, err := os.Stat(filepath.Join(m, ".git")); err != nil || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// Touched returns each candidate repo where branch has commits ahead of base
// (default origin/HEAD), oldest commit first.
func (g Git) Touched(ctx context.Context, worktree, branch, base string, repos []string) ([]Repo, error) {
	if base == "" {
		base = "origin/HEAD"
	}
	local := "refs/heads/" + branch
	var out []Repo
	for _, path := range g.Candidates(worktree, repos) {
		if !g.hasRef(ctx, path, local) {
			continue
		}
		log, err := g.out(ctx, path, "log", "--reverse", "--topo-order", "--format=%H%x09%s", base+".."+local, "--")
		if err != nil {
			return out, err
		}
		var commits []Commit
		for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
			sha, subject, ok := strings.Cut(line, "\t")
			if ok {
				commits = append(commits, Commit{SHA: sha, Subject: subject})
			}
		}
		if len(commits) == 0 {
			continue
		}
		rel, _ := filepath.Rel(worktree, path)
		repo := Repo{Path: path, Rel: filepath.ToSlash(rel), Commits: commits}
		remote, err := g.git(ctx, path, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch)
		if err != nil {
			return out, err
		}
		switch remote.ExitCode {
		case 0:
			repo.OriginTip = strings.TrimSpace(remote.Stdout)
			n, err := g.out(ctx, path, "rev-list", repo.OriginTip+".."+commits[len(commits)-1].SHA, "--")
			if err != nil {
				return out, err
			}
			repo.Unpushed = strings.Fields(n)
		case 1:
			for _, c := range commits {
				repo.Unpushed = append(repo.Unpushed, c.SHA)
			}
		default:
			return out, fmt.Errorf("cannot read origin/%s in %s", branch, path)
		}
		out = append(out, repo)
	}
	return out, nil
}

// Clean reports whether repo has no changes, untracked files included.
func (g Git) Clean(ctx context.Context, repo string) (bool, error) {
	s, err := g.out(ctx, repo, "status", "--porcelain")
	return strings.TrimSpace(s) == "", err
}

// Dirty reports whether the worktree or any repo the patterns match under
// it has uncommitted changes. A missing worktree has none.
func (g Git) Dirty(ctx context.Context, worktree string, repos []string) (bool, error) {
	if _, err := os.Stat(worktree); err != nil {
		return false, nil
	}
	for _, path := range g.Candidates(worktree, repos) {
		clean, err := g.Clean(ctx, path)
		if err != nil || !clean {
			return err == nil, err
		}
	}
	return false, nil
}

// Fetch updates repo's origin remote-tracking refs.
func (g Git) Fetch(ctx context.Context, repo string) error {
	_, err := g.out(ctx, repo, "fetch", "-q", "origin")
	return err
}

// Merged reports whether branch is contained in into.
func (g Git) Merged(ctx context.Context, repo, branch, into string) (bool, error) {
	r, err := g.git(ctx, repo, "merge-base", "--is-ancestor", "refs/heads/"+branch, into)
	if err != nil {
		return false, err
	}
	switch r.ExitCode {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("git merge-base in %s: %s", repo, strings.TrimSpace(r.Stderr))
}

// Moved reports whether branch has moved since it was created: its tip
// differs from the oldest entry in its reflog. A new branch with no commits
// has not. With no reflog to go by, it reports true.
func (g Git) Moved(ctx context.Context, repo, branch string) bool {
	out, err := g.out(ctx, repo, "reflog", "show", "--format=%H", "refs/heads/"+branch, "--")
	shas := strings.Fields(out)
	if err != nil || len(shas) == 0 {
		return true
	}
	return shas[0] != shas[len(shas)-1]
}

// HasBranch reports whether repo has a local branch named branch.
func (g Git) HasBranch(ctx context.Context, repo, branch string) bool {
	return g.hasRef(ctx, repo, "refs/heads/"+branch)
}

// WithLinked includes repos that disappeared from Touched after merging.
func WithLinked(repos []Repo, worktree string, links map[string]string) []Repo {
	out := slices.Clip(repos)
	for _, rel := range slices.Sorted(maps.Keys(links)) {
		if worktree == "" || !filepath.IsLocal(rel) || slices.ContainsFunc(out, func(r Repo) bool { return r.Rel == rel }) {
			continue
		}
		out = append(out, Repo{Path: filepath.Join(worktree, rel), Rel: rel})
	}
	return out
}

// Tips returns the last commit in each reverse topological log.
func Tips(repos []Repo) map[string]string {
	tips := make(map[string]string, len(repos))
	for _, repo := range repos {
		if n := len(repo.Commits); n > 0 {
			tips[repo.Rel] = repo.Commits[n-1].SHA
		}
	}
	return tips
}
