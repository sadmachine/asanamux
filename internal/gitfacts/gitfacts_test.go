package gitfacts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// cloneAt creates a bare origin with one commit on main and clones it at dir.
func cloneAt(t *testing.T, dir string) {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, ".", "init", "-q", "--bare", "-b", "main", origin)
	git(t, ".", "clone", "-q", origin, dir)
	commit(t, dir, "base")
	git(t, dir, "push", "-q", "origin", "main")
	git(t, dir, "remote", "set-head", "origin", "main")
}

func commit(t *testing.T, dir, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, msg+".txt"), []byte(msg), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", msg)
}

func facts() Git { return Git{Run: cmdrun.Exec{}} }

func TestTouchedRootAndNested(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	pkg := filepath.Join(root, "vendor", "x", "pkg")
	cloneAt(t, pkg)
	for _, d := range []string{root, pkg} {
		git(t, d, "checkout", "-q", "-b", "fix/1")
	}
	commit(t, root, "one")
	commit(t, root, "two")
	commit(t, pkg, "three")
	repos, err := facts().Touched(context.Background(), root, "fix/1", "", []string{"vendor/x/*", "vendor/none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 2 || repos[0].Rel != "." || repos[1].Rel != "vendor/x/pkg" {
		t.Fatalf("%+v", repos)
	}
	if len(repos[0].Commits) != 2 || repos[0].Commits[0].Subject != "one" || len(repos[0].Commits[0].SHA) != 40 {
		t.Fatalf("root commits %+v", repos[0].Commits)
	}
	if repos[1].Commits[0].Subject != "three" || repos[1].Path != pkg {
		t.Fatalf("pkg %+v", repos[1])
	}
}

func TestTouchedSkipsNoBranch(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	repos, err := facts().Touched(context.Background(), root, "fix/1", "", nil)
	if err != nil || len(repos) != 0 {
		t.Fatalf("%+v %v", repos, err)
	}
	git(t, root, "branch", "fix/1")
	repos, _ = facts().Touched(context.Background(), root, "fix/1", "", nil)
	if len(repos) != 0 {
		t.Fatalf("branch without commits counted: %+v", repos)
	}
}

func TestTouchedExplicitBase(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	git(t, root, "checkout", "-q", "-b", "release")
	commit(t, root, "rel")
	git(t, root, "push", "-q", "origin", "release")
	git(t, root, "checkout", "-q", "-b", "fix/1")
	commit(t, root, "fix")
	repos, _ := facts().Touched(context.Background(), root, "fix/1", "origin/release", nil)
	if len(repos) != 1 || len(repos[0].Commits) != 1 {
		t.Fatalf("%+v", repos)
	}
}

func TestUnpushedCounts(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	git(t, root, "checkout", "-q", "-b", "fix/1")
	commit(t, root, "a")
	commit(t, root, "b")
	repos, _ := facts().Touched(context.Background(), root, "fix/1", "", nil)
	if repos[0].Unpushed != 2 {
		t.Fatalf("never pushed: %d", repos[0].Unpushed)
	}
	git(t, root, "push", "-q", "origin", "HEAD~1:refs/heads/fix/1")
	git(t, root, "fetch", "-q", "origin")
	repos, _ = facts().Touched(context.Background(), root, "fix/1", "", nil)
	if repos[0].Unpushed != 1 {
		t.Fatalf("one pushed: %d", repos[0].Unpushed)
	}
}

func TestCleanDetectsUntracked(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	commit(t, root, "second")
	if ok, err := facts().Clean(context.Background(), root); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	_ = os.WriteFile(filepath.Join(root, "new.txt"), []byte("x"), 0o644)
	if ok, _ := facts().Clean(context.Background(), root); ok {
		t.Fatal("untracked file not dirty")
	}
	repos, err := facts().Touched(context.Background(), root, "main", "HEAD~1", nil)
	if err != nil || len(repos) != 1 || repos[0].Clean {
		t.Fatalf("Touched clean flag: %+v", repos)
	}
}

func TestMerged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	git(t, root, "checkout", "-q", "-b", "fix/1")
	commit(t, root, "a")
	if ok, _ := facts().Merged(context.Background(), root, "fix/1", "origin/main"); ok {
		t.Fatal("unmerged reported merged")
	}
	git(t, root, "push", "-q", "origin", "fix/1:main")
	git(t, root, "fetch", "-q", "origin")
	if ok, err := facts().Merged(context.Background(), root, "fix/1", "origin/main"); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if _, err := facts().Merged(context.Background(), root, "fix/1", "origin/nope"); err == nil {
		t.Fatal("missing target not an error")
	}
}

func TestFetchOfflineErrors(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	git(t, root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	if err := facts().Fetch(context.Background(), root); err == nil {
		t.Fatal("want error")
	}
}
