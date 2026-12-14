package main

import (
	"errors"
	"os"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/ui"
)

// runUI runs the sidebar in the current tmux pane. A reload replaces this
// process with a fresh `asanamux ui`, which reads the binary and config now
// on disk.
func runUI(cfg config.Config, st state.Store) error {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return errors.New("ui: run inside tmux; start asanamux with `asanamux`")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := cmdrun.Exec{}
	d := ui.Deps{Cfg: cfg, Store: st, Tmux: tmux.Client{Run: run}, Run: run, Git: gitfacts.Git{Run: run}, Self: self, SidebarPane: pane}
	final, err := tea.NewProgram(ui.New(d)).Run()
	if err != nil {
		return err
	}
	if m, ok := final.(*ui.Model); ok && m.Reloading() {
		return syscall.Exec(self, []string{self, "ui"}, os.Environ())
	}
	return nil
}
