package cmdrun

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExpandKnownKeys(t *testing.T) {
	got := Expand([]string{"git", "-C", "{repo}", "log", "{branch}..x"}, Vars{"repo": "/r", "branch": "b"})
	want := []string{"git", "-C", "/r", "log", "b..x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestExpandLeavesUnknown(t *testing.T) {
	in := []string{"${HOME}", "{nope}", "{branch}"}
	got := Expand(in, Vars{"branch": "b"})
	want := []string{"${HOME}", "{nope}", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if in[2] != "{branch}" {
		t.Fatal("Expand changed its input")
	}
}

func TestExpandValueIsNotReexpanded(t *testing.T) {
	got := Expand([]string{"{id}"}, Vars{"id": "{branch}", "branch": "b"})
	if got[0] != "{branch}" {
		t.Fatalf("got %q", got[0])
	}
}

func TestExpandTilde(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := Expand([]string{"~/x", "a~/x", "~"}, nil)
	want := []string{filepath.Join(home, "x"), "a~/x", "~"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestExecExitCode(t *testing.T) {
	r, err := Exec{}.Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "echo out; echo err >&2; exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Stdout != "out\n" || r.Stderr != "err\n" || r.ExitCode != 3 {
		t.Fatalf("got %+v", r)
	}
}

func TestExecStdinDirEnv(t *testing.T) {
	dir := t.TempDir()
	r, err := Exec{}.Run(context.Background(), Cmd{
		Argv:  []string{"sh", "-c", `pwd -P; cat; echo "$FOO"`},
		Dir:   dir,
		Env:   []string{"FOO=bar"},
		Stdin: strings.NewReader("in\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if r.Stdout != real+"\nin\nbar\n" {
		t.Fatalf("got %q", r.Stdout)
	}
}

func TestExecMissingBinary(t *testing.T) {
	if _, err := (Exec{}).Run(context.Background(), Cmd{Argv: []string{"asanamux-no-such-binary"}}); err == nil {
		t.Fatal("want error")
	}
}

func TestExecEmptyArgv(t *testing.T) {
	if _, err := (Exec{}).Run(context.Background(), Cmd{}); err == nil {
		t.Fatal("want error")
	}
}

func TestExecContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Exec{}).Run(ctx, Cmd{Argv: []string{"sleep", "5"}}); err == nil {
		t.Fatal("want error")
	}
}

func TestFakeRecords(t *testing.T) {
	f := &Fake{Reply: func(c Cmd) (Result, error) { return Result{Stdout: c.Argv[0]}, nil }}
	r, _ := f.Run(context.Background(), Cmd{Argv: []string{"x"}})
	if r.Stdout != "x" || len(f.Calls) != 1 {
		t.Fatalf("got %+v %d", r, len(f.Calls))
	}
}
