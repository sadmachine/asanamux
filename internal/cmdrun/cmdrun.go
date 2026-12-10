// Package cmdrun expands argv templates from config and runs them without a
// shell, so ticket data substituted into an argument is never parsed as code.
package cmdrun

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Vars holds placeholder values: key "branch" replaces "{branch}".
type Vars map[string]string

var placeholder = regexp.MustCompile(`\{[a-z_]+\}`)

// Expand returns a copy of argv with known placeholders replaced in a single
// pass (a value is never expanded again) and a leading "~/" replaced by the
// home directory. Unknown placeholders are left as written.
func Expand(argv []string, v Vars) []string {
	home, _ := os.UserHomeDir()
	out := make([]string, len(argv))
	for i, a := range argv {
		a = placeholder.ReplaceAllStringFunc(a, func(m string) string {
			if val, ok := v[m[1:len(m)-1]]; ok {
				return val
			}
			return m
		})
		if home != "" && strings.HasPrefix(a, "~/") {
			a = filepath.Join(home, a[2:])
		}
		out[i] = a
	}
	return out
}

// Cmd is one command to run. Env is added to the current environment.
type Cmd struct {
	Argv  []string
	Dir   string
	Env   []string
	Stdin io.Reader
}

// Result is a finished command's output. A non-zero ExitCode is not an error.
type Result struct {
	Stdout, Stderr string
	ExitCode       int
}

// Runner runs commands. It returns an error only when the command cannot
// start or the context ends before it does.
type Runner interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// Exec runs commands as child processes.
type Exec struct{}

// Run implements Runner.
func (Exec) Run(ctx context.Context, c Cmd) (Result, error) {
	if len(c.Argv) == 0 {
		return Result{}, errors.New("empty command")
	}
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdin = c.Stdin
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	r := Result{Stdout: out.String(), Stderr: errOut.String()}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.ExitCode = exit.ExitCode()
		return r, nil
	}
	return r, err
}

// Fake records commands and answers them with Reply, for tests. A nil Reply
// answers every command with an empty, successful Result.
type Fake struct {
	mu    sync.Mutex
	Calls []Cmd
	Reply func(Cmd) (Result, error)
}

// Run implements Runner. Stdin is read fully and kept as a strings.Reader so
// tests can inspect it.
func (f *Fake) Run(_ context.Context, c Cmd) (Result, error) {
	if c.Stdin != nil {
		b, _ := io.ReadAll(c.Stdin)
		c.Stdin = strings.NewReader(string(b))
	}
	f.mu.Lock()
	f.Calls = append(f.Calls, c)
	f.mu.Unlock()
	if f.Reply == nil {
		return Result{}, nil
	}
	return f.Reply(c)
}

// Recorded returns a copy of the commands run so far.
func (f *Fake) Recorded() []Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Cmd(nil), f.Calls...)
}

// StdinText returns the text a recorded command received on stdin.
func StdinText(c Cmd) string {
	if c.Stdin == nil {
		return ""
	}
	b, _ := io.ReadAll(c.Stdin)
	if s, ok := c.Stdin.(io.Seeker); ok {
		_, _ = s.Seek(0, io.SeekStart)
	}
	return string(b)
}
