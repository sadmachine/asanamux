// Command asanamux runs tickets through an agent workflow in tmux.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

var version = "dev"

const usage = `usage:
  asanamux                                         open the asanamux tmux session
  asanamux add --id <id> --title <title> --repo <path> [--url <url>]
               [--branch <branch>] [--context-file <markdown>]
                                                   hand a ticket to asanamux, or update it
  asanamux ui                                      run the sidebar (used by the asanamux session)
  asanamux summary [<id>]                          show a ticket summary (used by the work pane)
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
	case "", "add", "summary", "ui", "check":
		err = withDeps(func(cfg config.Config, st state.Store) error {
			switch name {
			case "add":
				return runAdd(ctx, args[1:], st, cfg, cmdrun.Exec{}, os.Stdout)
			case "summary":
				return runSummary(ctx, args[1:], st, cfg)
			case "ui":
				return runUI(cfg, st)
			case "check":
				_, err := st.Load()
				return err
			}
			self, err := os.Executable()
			if err != nil {
				return err
			}
			c := tmux.Client{Run: cmdrun.Exec{}}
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

// runSummary prints a ticket summary every 5 seconds until asanamux closes
// the pane.
func runSummary(ctx context.Context, args []string, st state.Store, cfg config.Config) error {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		var t state.Ticket
		if len(args) > 0 {
			if s, err := st.Load(); err == nil {
				if p := s.Ticket(args[0]); p != nil {
					t = *p
				}
			}
		}
		v, repos := ticketFacts(ctx, cfg, cmdrun.Exec{}, t)
		fmt.Print("\033[H\033[2J")
		writeSummary(os.Stdout, t, v, repos)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
