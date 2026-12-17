package steps

import (
	"context"
	"fmt"
	"strings"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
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
	git := func(args ...string) (string, error) {
		res, err := r.Run.Run(ctx, cmdrun.Cmd{Dir: dir, Argv: append([]string{"git"}, args...), Env: []string{"GIT_TERMINAL_PROMPT=0"}})
		if err != nil {
			return "", err
		}
		if res.ExitCode != 0 {
			return "", fmt.Errorf("git %s failed: %s", args[0], strings.TrimSpace(res.Stderr+"\n"+res.Stdout))
		}
		return strings.TrimSpace(res.Stdout), nil
	}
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
