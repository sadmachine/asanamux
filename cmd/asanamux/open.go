package main

import (
	"context"
	"os"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

// ensureSession creates the asanamux session when it is missing: the sidebar
// on the left and the work pane, starting on a summary, on the right.
func ensureSession(ctx context.Context, cfg config.Config, c tmux.Client, self string) error {
	ok, err := c.HasSession(ctx, tmux.Main)
	if err != nil || ok {
		return err
	}
	home, _ := os.UserHomeDir()
	side, err := c.NewSession(ctx, tmux.Main, home, []string{self, "ui"})
	if err != nil {
		return err
	}
	work, err := c.Split(ctx, side, cfg.Sidebar.Width, tmux.PaneSpec{Dir: home, Argv: []string{self, "summary"}})
	if err != nil {
		return err
	}
	return c.MarkSummary(ctx, work)
}
