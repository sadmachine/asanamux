// Command asanamux runs tickets through an agent workflow in tmux.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/suspend"
	"github.com/sadmachine/asanamux/internal/tmux"
)

var version = "dev"

const usage = `usage:
  asanamux                                         open the asanamux tmux session
  asanamux add --id <id> --title <title> --repo <path> [--url <url>]
               [--branch <branch>] [--context-file <markdown>] [--select]
                                                   hand a ticket to asanamux, or update it
  asanamux select <id>                             select an open ticket in the sidebar
  asanamux next                                    show the next ticket that needs you
  asanamux status [--json] [<id>...]               print each open ticket's group, age, and reason
  asanamux ui                                      run the sidebar (used by the asanamux session)
  asanamux summary [<id>]                          show a ticket summary (used by the work pane)
  asanamux resume <pane>                           start a suspended pane again (used by its placeholder)
  asanamux check                                   load the config and state (used before a reload)
  asanamux version                                 print the version
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	var err error
	switch name {
	case "version":
		fmt.Println(version)
		return 0
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	case "status":
		// Reads only what the sidebar published; no config needed.
		var st state.Store
		if st, err = state.DefaultStore(); err == nil {
			err = runStatus(args[1:], st.Dir, time.Now(), os.Stdout)
		}
	case "", "add", "select", "next", "summary", "ui", "check", "resume":
		err = withDeps(func(cfg config.Config, st state.Store) error {
			switch name {
			case "add":
				return runAdd(ctx, args[1:], st, cfg, cmdrun.Exec{}, os.Stdout)
			case "select":
				return runSelect(args[1:], st)
			case "summary":
				return runSummary(ctx, args[1:], st, cfg)
			case "ui":
				return runUI(ctx, cfg, st)
			case "check":
				_, err := st.Load()
				return err
			}
			self, err := os.Executable()
			if err != nil {
				return err
			}
			c := tmux.Client{Run: cmdrun.Exec{}}
			if name == "resume" {
				if len(args) != 2 {
					return errors.New("resume needs one tmux pane ID")
				}
				return suspend.Manager{Cfg: cfg, Store: st, Tmux: c, Run: c.Run, Self: self, Now: time.Now}.Restore(ctx, args[1])
			}
			if name == "next" {
				return runNext(ctx, st, cfg, c, self, os.Stdout)
			}
			if err := ensureSession(ctx, cfg, c, self); err != nil {
				return err
			}
			return c.Attach(ctx, tmux.Main)
		})
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "asanamux:", err)
		return 1
	}
	return 0
}

func withDeps(fn func(config.Config, state.Store) error) error {
	path, err := config.Path()
	if err != nil {
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	st, err := state.DefaultStore()
	if err != nil {
		return err
	}
	return fn(cfg, st)
}
