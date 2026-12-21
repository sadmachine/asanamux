package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
)

// runAdd hands a ticket to asanamux, or updates one already handed over.
func runAdd(ctx context.Context, args []string, st state.Store, cfg config.Config, run cmdrun.Runner, stdout io.Writer) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	newOnly := fs.Bool("new-only", false, "refuse to update an existing ticket")
	selectTicket := fs.Bool("select", false, "select the ticket in the sidebar")
	id := fs.String("id", "", "ticket id (required)")
	title := fs.String("title", "", "ticket title (required)")
	url := fs.String("url", "", "ticket URL")
	branch := fs.String("branch", "", "git branch for the ticket's work")
	repo := fs.String("repo", "", "absolute path of the ticket's git checkout (required)")
	contextFile := fs.String("context-file", "", "Markdown with the ticket's text, used when ticket.show fails")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("add: unexpected argument %q", fs.Arg(0))
	}
	if err := state.ValidID(*id); err != nil {
		return fmt.Errorf("add: %w", err)
	}
	if strings.TrimSpace(*title) == "" {
		return errors.New("add: --title is required")
	}
	if !filepath.IsAbs(*repo) {
		return errors.New("add: --repo must be an absolute path")
	}
	r, err := run.Run(ctx, cmdrun.Cmd{Argv: []string{"git", "-C", *repo, "rev-parse", "--show-toplevel"}})
	if err != nil || r.ExitCode != 0 {
		return fmt.Errorf("add: %s is not a git checkout: %s", *repo, strings.TrimSpace(r.Stderr))
	}
	top := strings.TrimSpace(r.Stdout)
	profile, err := cfg.MatchProfile(ctx, run, top)
	if err != nil {
		return fmt.Errorf("add: %w", err)
	}
	var ctxPath string
	if *newOnly && *contextFile != "" {
		return errors.New("add: --new-only cannot replace a context file")
	}
	if *contextFile != "" {
		b, err := os.ReadFile(*contextFile)
		if err != nil {
			return fmt.Errorf("add: %w", err)
		}
		dir, err := st.TicketDir(*id)
		if err != nil {
			return err
		}
		ctxPath = filepath.Join(dir, "context.md")
		if err := os.WriteFile(ctxPath, b, 0o600); err != nil {
			return fmt.Errorf("add: %w", err)
		}
	}
	_, err = st.Update(func(s *state.State) error {
		t := s.Ticket(*id)
		if *newOnly && t != nil {
			return fmt.Errorf("ticket %s already exists", *id)
		}
		if t == nil {
			s.Tickets = append(s.Tickets, state.Ticket{ID: *id, Added: time.Now()})
			t = &s.Tickets[len(s.Tickets)-1]
		}
		t.Title, t.URL, t.Branch, t.Repo, t.Profile, t.Archived = *title, *url, *branch, top, profile.Name, false
		if *selectTicket {
			s.PendingSelection = *id
		}
		if ctxPath != "" {
			t.ContextFile = ctxPath
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, *id)
	return nil
}

func runSelect(args []string, st state.Store) error {
	if len(args) != 1 {
		return errors.New("usage: asanamux select <id>")
	}
	id := args[0]
	if err := state.ValidID(id); err != nil {
		return fmt.Errorf("select: %w", err)
	}
	_, err := st.Update(func(s *state.State) error {
		if t := s.Ticket(id); t == nil || t.Archived {
			return fmt.Errorf("select: ticket %q is not open", id)
		}
		s.PendingSelection = id
		return nil
	})
	return err
}
