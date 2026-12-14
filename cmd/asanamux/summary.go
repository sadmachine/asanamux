package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/ui"
)

// runSummary shows a ticket's summary card, or the welcome with no ticket,
// until asanamux closes the pane.
func runSummary(ctx context.Context, args []string, st state.Store, cfg config.Config) error {
	id := ""
	if len(args) > 0 {
		id = args[0]
	}
	run := cmdrun.Exec{}
	d := ui.Deps{Cfg: cfg, Store: st, Tmux: tmux.Client{Run: run}, Run: run, Git: gitfacts.Git{Run: run}}
	_, err := tea.NewProgram(ui.NewSummary(d, id), tea.WithContext(ctx)).Run()
	if ctx.Err() != nil {
		return nil
	}
	return err
}
