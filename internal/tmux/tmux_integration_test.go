package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

// testServer returns a client on a private tmux server, killed at cleanup.
func testServer(t *testing.T) Client {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	c := Client{Socket: fmt.Sprintf("asanamux-test-%d-%d", os.Getpid(), time.Now().UnixNano()), Run: cmdrun.Exec{}}
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", c.Socket, "kill-server").Run() })
	return c
}

func (c Client) display(t *testing.T, pane, format string) string {
	t.Helper()
	out, err := c.tmux(context.Background(), nil, "display-message", "-p", "-t", pane, format)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestIntegrationSwapKeepsProcess(t *testing.T) {
	c := testServer(t)
	ctx := context.Background()
	side, err := c.NewSession(ctx, "asanamux", t.TempDir(), []string{"sleep", "600"})
	if err != nil {
		t.Fatal(err)
	}
	work, err := c.Split(ctx, side, 30, PaneSpec{Dir: t.TempDir(), Argv: []string{"sleep", "600"}})
	if err != nil {
		t.Fatal(err)
	}
	parked, err := c.NewParkedPane(ctx, PaneSpec{Dir: t.TempDir(), Env: map[string]string{"FOO": "bar"}, Argv: []string{"sh", "-c", "echo $FOO; sleep 600"}})
	if err != nil {
		t.Fatal(err)
	}
	pid := c.display(t, parked, "#{pane_pid}")
	if err := c.Swap(ctx, work, parked); err != nil {
		t.Fatal(err)
	}
	if got := c.display(t, parked, "#{session_name}"); got != "asanamux" {
		t.Fatalf("parked pane in session %q", got)
	}
	if got := c.display(t, work, "#{session_name}"); got != "asanamux-park" {
		t.Fatalf("work pane in session %q", got)
	}
	if got := c.display(t, parked, "#{pane_pid}"); got != pid {
		t.Fatalf("pid changed %s -> %s", pid, got)
	}
	waitFor(t, "env output", func() bool {
		out, _ := c.tmux(ctx, nil, "capture-pane", "-p", "-t", parked)
		return strings.Contains(out, "bar")
	})
}

func TestIntegrationDeadPaneRemains(t *testing.T) {
	c := testServer(t)
	ctx := context.Background()
	if _, err := c.NewSession(ctx, "asanamux", t.TempDir(), []string{"sleep", "600"}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewParkedPane(ctx, PaneSpec{Dir: t.TempDir(), Argv: []string{"sh", "-c", "exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "dead pane", func() bool {
		panes, _ := c.Panes(ctx)
		return panes[p].Dead
	})
	panes, _ := c.Panes(ctx)
	if panes[p].ExitStatus != 3 {
		t.Fatalf("exit status %d", panes[p].ExitStatus)
	}
}

func TestIntegrationPaste(t *testing.T) {
	c := testServer(t)
	ctx := context.Background()
	p, err := c.NewSession(ctx, "asanamux", t.TempDir(), []string{"cat"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Paste(ctx, p, "pasted text", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pasted text", func() bool {
		out, _ := c.tmux(ctx, nil, "capture-pane", "-p", "-t", p)
		return strings.Count(out, "pasted text") >= 2 // echo by tty, then cat
	})
}

func TestIntegrationPreview(t *testing.T) {
	c, ctx := testServer(t), t.Context()
	work, err := c.NewSession(ctx, Main, t.TempDir(), []string{"sleep", "600"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetOptions(ctx, Option{Flags: "-w", Target: work, Name: "pane-border-status", Value: "top"}); err != nil {
		t.Fatal(err)
	}
	id, err := c.Preview(ctx, work, []string{"  first", "", "  last"})
	if err != nil {
		t.Fatal(err)
	}
	if c.display(t, work, "#{pane_active}") != "1" {
		t.Fatal("preview stole focus")
	}
	if _, h, err := c.Size(ctx, id); err != nil || h != 3 {
		t.Fatalf("height %d, %v", h, err)
	}
	out, err := c.tmux(ctx, nil, "capture-pane", "-p", "-t", id)
	if err != nil || out != "  first\n\n  last\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}
