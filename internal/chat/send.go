package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// readyPoll is how often waitReady looks at a resumed chat.
const readyPoll = 500 * time.Millisecond

// wake resumes a suspended chat in its own pane. The stored chat keeps its
// pane, so there is nothing to record.
func (s Starter) wake(ctx context.Context, t state.Ticket, c state.Chat, spec tmux.PaneSpec) error {
	if t.Archived {
		return fmt.Errorf("ticket %s is no longer open", t.ID)
	}
	// tmux would quietly start the agent in another directory.
	if fi, err := os.Stat(spec.Dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("directory %s is missing", spec.Dir)
	}
	_, err := s.Tmux.Wake(ctx, c.Pane, spec, time.Now())
	return err
}

// Send pastes text into a chat, then presses Enter when enter. A suspended
// chat is resumed first, and one still starting up is waited for, so the
// text never lands in a placeholder or a half-started agent.
func (s Starter) Send(ctx context.Context, ticketID string, c state.Chat, text string, enter bool) error {
	for {
		panes, err := s.Tmux.Panes(ctx)
		if err != nil {
			return err
		}
		info := panes[c.Pane]
		if info.Suspended() {
			if _, err := s.Resume(ctx, ticketID, c.ID); err != nil {
				return fmt.Errorf("cannot resume the %s chat: %w", c.Kind, err)
			}
		}
		if !info.SuspendedAt.IsZero() {
			if err := s.waitReady(ctx, c); err != nil {
				return fmt.Errorf("nothing sent to the %s chat: %w", c.Kind, err)
			}
		}
		// A chat suspended since it was read refuses the paste; go around.
		if err := s.Tmux.Paste(ctx, c.Pane, text, enter); !errors.Is(err, tmux.ErrSuspended) {
			return err
		}
	}
}

// waitReady waits until a resumed chat takes input: its agent is at rest,
// it reads pastes, and its screen has stopped changing.
func (s Starter) waitReady(ctx context.Context, c state.Chat) error {
	timeout := s.ReadyTimeout
	if timeout == 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	last := ""
	for {
		panes, err := s.Tmux.Panes(ctx)
		if ctx.Err() == nil {
			if err != nil {
				return err
			}
			if info, ok := panes[c.Pane]; !ok || info.Dead || info.Suspended() {
				return errors.New("it stopped while resuming")
			}
			screen, err := s.Tmux.Screen(ctx, c.Pane)
			if err == nil && screen.TakesPaste && screen.Text != "" && screen.Text == last && s.atRest(ctx, c) {
				return nil
			}
			last = screen.Text
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("it was not ready for input after %s", timeout)
		case <-time.After(readyPoll):
		}
	}
}

// atRest asks the agent source about c. Without a source the screen has to do.
func (s Starter) atRest(ctx context.Context, c state.Chat) bool {
	if len(s.Cfg.Agents.Command) == 0 {
		return true
	}
	rows, err := agentsrc.List(ctx, s.Run, s.Cfg.Agents.Command, s.Cfg.Agents.States)
	return err == nil && slices.ContainsFunc(rows, func(r agentsrc.Row) bool {
		return r.AtRest() && (strings.EqualFold(r.SessionID, c.SessionID) || r.MatchesPane(c))
	})
}
