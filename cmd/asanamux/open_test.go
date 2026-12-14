package main

import (
	"context"
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

func TestEnsureSessionCreatesLayout(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		switch c.Argv[1] {
		case "has-session":
			return cmdrun.Result{ExitCode: 1}, nil
		case "new-session":
			return cmdrun.Result{Stdout: "%1\n"}, nil
		case "split-window":
			return cmdrun.Result{Stdout: "%2\n"}, nil
		}
		return cmdrun.Result{}, nil
	}}
	if err := ensureSession(context.Background(), config.Default(), tmux.Client{Run: f}, "/bin/asanamux"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.Recorded() {
		got = append(got, strings.Join(c.Argv, " "))
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"new-session -d -P -F #{pane_id} -s asanamux", "/bin/asanamux ui", "split-window -h", "/bin/asanamux summary", "resize-pane -t %1 -x 36", "set-option -p -t %2 @asanamux-summary 1"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in\n%s", want, all)
		}
	}
}

func TestEnsureSessionKeepsExisting(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := ensureSession(context.Background(), config.Default(), tmux.Client{Run: f}, "/bin/asanamux"); err != nil {
		t.Fatal(err)
	}
	if len(f.Recorded()) != 1 {
		t.Fatalf("calls: %d", len(f.Recorded()))
	}
}
