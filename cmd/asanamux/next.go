package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/status"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// runNext asks the sidebar to show the next ticket that needs you and
// switches to the asanamux session. When the published status says
// nothing needs you, it says so and stays put.
func runNext(ctx context.Context, st state.Store, cfg config.Config, c tmux.Client, self string, stdout io.Writer) error {
	if f, ok, err := status.Read(st.Dir); err == nil && ok && f.Counts[workflow.NeedsYou.Key()] == 0 {
		if os.Getenv("TMUX") != "" {
			return c.Message(ctx, "nothing needs you")
		}
		_, err := fmt.Fprintln(stdout, "nothing needs you")
		return err
	}
	if _, err := st.Update(func(s *state.State) error { s.PendingNext = true; return nil }); err != nil {
		return err
	}
	if err := ensureSession(ctx, cfg, c, self); err != nil {
		return err
	}
	return c.Attach(ctx, tmux.Main)
}
