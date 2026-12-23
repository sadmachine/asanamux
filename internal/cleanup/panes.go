package cleanup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/sadmachine/asanamux/internal/review"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// deadGrace leaves a new chat time to be stored before its pane can count as
// left behind.
const deadGrace = time.Minute

// ClosePanes closes the parked panes nothing will show again and returns how
// many: every pane of an archived ticket, Hunk windows on a repo that is gone,
// and dead panes no open ticket refers to. Panes on screen stay until they
// are parked.
func (c Cleaner) ClosePanes(ctx context.Context) (int, error) {
	panes, err := c.Tmux.Panes(ctx)
	if err != nil {
		return 0, err
	}
	// Read after the panes, so a chat started in between is known.
	s, err := c.Store.Load()
	if err != nil {
		return 0, err
	}
	used := map[string]bool{}
	for _, t := range s.Tickets {
		if t.Archived {
			continue
		}
		for _, ch := range t.Chats {
			used[ch.Pane] = true
		}
		for _, st := range t.Steps {
			used[st.Pane] = true
		}
	}
	closed := 0
	var errs []error
	for pane, info := range panes {
		if info.Session != tmux.Park || used[pane] || !c.unused(ctx, s, pane, info) {
			continue
		}
		ok, err := c.Tmux.KillParked(ctx, pane)
		errs = append(errs, err)
		if ok {
			closed++
		}
	}
	return closed, errors.Join(errs...)
}

func (c Cleaner) unused(ctx context.Context, s state.State, pane string, info tmux.PaneInfo) bool {
	if t := s.Ticket(paneTicket(info)); t != nil && t.Archived {
		return true
	}
	// Process-free commit descriptions can read as dead on older tmux versions.
	if info.Dead && info.DescriptionSHA == "" {
		return time.Since(info.Parked) >= deadGrace
	}
	if info.Kind != tmux.KindHunk || info.Repo == "" {
		return false
	}
	if _, err := os.Stat(info.Repo); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if info.Suspended() {
		return true
	}
	// The ticket is still open, so notes in the window are worth keeping.
	ok, err := review.Hunk{Run: c.Run}.Disposable(ctx, pane, info.Commit)
	return ok && err == nil
}

// paneTicket is the ticket a pane belongs to, or "".
func paneTicket(info tmux.PaneInfo) string {
	if info.Ticket != "" {
		return info.Ticket
	}
	if info.ReaderTicket != "" {
		return info.ReaderTicket
	}
	_, id, _ := strings.Cut(info.Owner, "/")
	return id
}
