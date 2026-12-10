// Package gittest builds throwaway git repos for tests.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Isolate keeps git away from the user's config, whose maintenance or
// fsmonitor settings start background processes that race temp-dir cleanup.
// Call it from TestMain.
func Isolate() {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// Git runs git in dir and fails the test on error.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// CloneAt creates a bare origin with one commit on main, clones it at dir,
// and returns the origin's path.
func CloneAt(t *testing.T, dir string) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	Git(t, ".", "init", "-q", "--bare", "-b", "main", origin)
	Git(t, ".", "clone", "-q", origin, dir)
	Commit(t, dir, "base")
	Git(t, dir, "push", "-q", "origin", "main")
	Git(t, dir, "remote", "set-head", "origin", "main")
	return origin
}

// Commit writes a file named after msg and commits it.
func Commit(t *testing.T, dir, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, msg+".txt"), []byte(msg), 0o644); err != nil {
		t.Fatal(err)
	}
	Git(t, dir, "add", ".")
	Git(t, dir, "commit", "-q", "-m", msg)
}
