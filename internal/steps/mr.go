package steps

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
)

func rejectedPush(res cmdrun.Result, branch string) bool {
	for line := range strings.SplitSeq(res.Stderr+"\n"+res.Stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] != "!" || fields[1] != "[rejected]" ||
			(fields[2] != "HEAD" && fields[2] != branch) || fields[3] != "->" || fields[4] != branch {
			continue
		}
		switch strings.Join(fields[5:], " ") {
		case "(non-fast-forward)", "(fetch first)":
			return true
		}
	}
	return false
}

// syncMRBranch merges only the ticket's source branch. Preflight the exact
// fetched commit without touching the index or leaving conflicts in the worktree.
func (r Runner) syncMRBranch(ctx context.Context, dir, branch string) error {
	git := func(args ...string) (string, error) { return r.git(ctx, dir, args...) }
	if err := checkOrigin(git); err != nil {
		return err
	}
	ref := "refs/remotes/origin/" + branch
	if _, err := git("fetch", "--no-tags", "origin", "refs/heads/"+branch+":"+ref); err != nil {
		return err
	}
	tip, err := git("rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return err
	}
	current, err := git("symbolic-ref", "HEAD")
	if err != nil {
		return err
	}
	if current != "refs/heads/"+branch {
		return fmt.Errorf("check out %s first", branch)
	}
	status, err := git("status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("commit or stash local changes first")
	}
	if _, err := git("merge-tree", "--write-tree", "HEAD", tip); err != nil {
		return err
	}
	_, err = git("merge", "--ff", "--no-edit", "--no-autostash", "--no-overwrite-ignore", "-m", "Merge origin/"+branch+" into "+branch, tip)
	return err
}

func (r Runner) git(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := r.Run.Run(ctx, cmdrun.Cmd{Dir: dir, Argv: append([]string{"git"}, args...), Env: []string{"GIT_TERMINAL_PROMPT=0"}})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("git %s failed: %s", args[0], mrText(res.Stderr+"\n"+res.Stdout))
	}
	return strings.TrimSpace(res.Stdout), nil
}

func checkOrigin(git func(...string) (string, error)) error {
	remotes, err := git("remote")
	if err != nil {
		return err
	}
	if remotes != "origin" {
		return fmt.Errorf("expected origin as the only remote")
	}
	fetch, err := git("remote", "get-url", "origin")
	if err != nil {
		return err
	}
	push, err := git("remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return err
	}
	if fetch != push {
		return fmt.Errorf("origin fetch and push URLs differ")
	}
	return nil
}

// ReviewedPush checks every outgoing SHA, including commits outside the review
// queue when the source branch and profile base have different histories.
func ReviewedPush(repos []gitfacts.Repo, reviewed []string) bool {
	any := false
	for _, repo := range repos {
		for _, sha := range repo.Unpushed {
			if !slices.Contains(reviewed, sha) {
				return false
			}
			any = true
		}
	}
	return any
}

// PushReviewed rechecks the confirmed snapshot and preflights all origins
// before publishing any repo. Pin each refspec to the reviewed commit.
func (r Runner) PushReviewed(ctx context.Context, id, branch string, confirmed []gitfacts.Repo) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	tk, err := r.load(ctx, id)
	if err != nil {
		return err
	}
	if tk.t.Archived || tk.t.Branch != branch || !reflect.DeepEqual(tk.repos, confirmed) || !ReviewedPush(tk.repos, tk.t.Reviewed) {
		return fmt.Errorf("branch or review changed; refresh and review before pushing")
	}
	ref := "refs/heads/" + branch
	for _, repo := range tk.repos {
		if len(repo.Unpushed) == 0 {
			continue
		}
		git := func(args ...string) (string, error) { return r.git(ctx, repo.Path, args...) }
		if err := checkOrigin(git); err != nil {
			return fmt.Errorf("%s: %w", repo.Rel, err)
		}
		remote, err := git("ls-remote", "--refs", "origin", ref)
		if err != nil {
			return err
		}
		expected := ""
		if repo.OriginTip != "" {
			expected = repo.OriginTip + "\t" + ref
		}
		if remote != expected {
			return fmt.Errorf("%s: origin changed; fetch and review before pushing", repo.Rel)
		}
	}
	tips := gitfacts.Tips(tk.repos)
	for _, repo := range tk.repos {
		if len(repo.Unpushed) == 0 {
			continue
		}
		if _, err := r.git(ctx, repo.Path, "push", "--no-follow-tags", "--recurse-submodules=no", "origin", tips[repo.Rel]+":"+ref); err != nil {
			return fmt.Errorf("%s: %w", repo.Rel, err)
		}
	}
	return nil
}
