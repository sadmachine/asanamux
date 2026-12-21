package gitfacts

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/gittest"
)

var (
	git    = gittest.Git
	commit = gittest.Commit
)

func cloneAt(t *testing.T, dir string) { gittest.CloneAt(t, dir) }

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
	if len(repos[0].Unpushed) != 2 {
		t.Fatalf("never pushed: %d", len(repos[0].Unpushed))
	}
	git(t, root, "push", "-q", "origin", "HEAD~1:refs/heads/fix/1")
	git(t, root, "fetch", "-q", "origin")
	repos, _ = facts().Touched(context.Background(), root, "fix/1", "", nil)
	if len(repos[0].Unpushed) != 1 {
		t.Fatalf("one pushed: %d", len(repos[0].Unpushed))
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
}

// Dirty looks at the worktree and every nested repo the patterns match.
func TestDirty(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	_ = os.WriteFile(filepath.Join(root, ".gitignore"), []byte("vendor/\n"), 0o644)
	git(t, root, "add", ".gitignore")
	git(t, root, "commit", "-q", "-m", "ignore vendor")
	pkg := filepath.Join(root, "vendor", "x", "pkg")
	cloneAt(t, pkg)
	if dirty, err := facts().Dirty(context.Background(), root, []string{"vendor/x/*"}); err != nil || dirty {
		t.Fatalf("clean: %v %v", dirty, err)
	}
	_ = os.WriteFile(filepath.Join(pkg, "new.txt"), []byte("x"), 0o644)
	if dirty, err := facts().Dirty(context.Background(), root, []string{"vendor/x/*"}); err != nil || !dirty {
		t.Fatalf("untracked in nested repo: %v %v", dirty, err)
	}
	if dirty, _ := facts().Dirty(context.Background(), root, nil); dirty {
		t.Fatal("unlisted nested repo counted")
	}
	// A removed worktree has nothing uncommitted and is no refresh error.
	if dirty, err := facts().Dirty(context.Background(), filepath.Join(root, "gone"), nil); err != nil || dirty {
		t.Fatalf("missing worktree: %v %v", dirty, err)
	}
}

// recorder runs commands for real and remembers them.
type recorder struct {
	cmdrun.Exec
	calls [][]string
}

func (r *recorder) Run(ctx context.Context, c cmdrun.Cmd) (cmdrun.Result, error) {
	r.calls = append(r.calls, c.Argv)
	return r.Exec.Run(ctx, c)
}

// Touched runs on every sidebar refresh, so it skips git status, the
// slowest read in a large checkout; cleanup checks cleanliness itself.
func TestTouchedSkipsStatus(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	cloneAt(t, root)
	commit(t, root, "second")
	rec := &recorder{}
	if _, err := (Git{Run: rec}).Touched(context.Background(), root, "main", "HEAD~1", nil); err != nil {
		t.Fatal(err)
	}
	for _, argv := range rec.calls {
		if slices.Contains(argv, "status") {
			t.Fatalf("ran %v", argv)
		}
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

func TestBody(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "--allow-empty", "-m", "subject", "-m", "  indented\n\n- detail")
	git(t, dir, "commit", "--allow-empty", "-m", "other")
	for ref, want := range map[string]string{"HEAD": "", "HEAD~": "  indented\n\n- detail"} {
		if got, err := facts().Body(t.Context(), dir, ref); err != nil || got != want {
			t.Fatalf("%s: %q, %v", ref, got, err)
		}
	}
}
