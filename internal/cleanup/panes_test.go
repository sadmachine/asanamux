package cleanup

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/tmuxtest"
)

func TestClosePanes(t *testing.T) {
	w, _, work := tmuxtest.New(t)
	c := Cleaner{Cfg: w.Config(), Run: w, Tmux: w.Tmux, Store: tmuxtest.Store(t, state.Ticket{ID: "open"}, state.Ticket{ID: "old"})}
	idle := []string{"sleep", "600"}
	park := func(argv []string, opts ...string) string {
		t.Helper()
		p, err := w.Tmux.NewParkedPane(t.Context(), tmux.PaneSpec{Argv: argv})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(opts); i += 2 {
			if err := w.Tmux.SetOptions(t.Context(), tmux.PaneOption(p, opts[i], opts[i+1])); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	hunk := func(repo string) string {
		return park(idle, tmux.OwnerOption, "idle/open", tmux.KindOption, tmux.KindHunk, tmux.TicketOption, "open", tmux.RepoOption, repo, tmux.CommitOption, "abc")
	}
	gone := filepath.Join(t.TempDir(), "gone")
	noted, bare := hunk(gone), hunk(gone)
	w.SetHunks(tmuxtest.Window{Pane: noted, Revision: "abc", Notes: 1}, tmuxtest.Window{Pane: bare, Revision: "abc"})
	stopped, left, fresh := park([]string{"true"}), park([]string{"true"}), park([]string{"true"})
	for _, p := range []string{stopped, left} {
		w.ParkedSince(t, p, time.Hour)
	}
	oldChat := park(idle)
	if _, err := c.Store.Update(func(s *state.State) error {
		s.Ticket("open").Chats = []state.Chat{{ID: "a", Pane: stopped}}
		s.Ticket("old").Chats = []state.Chat{{ID: "b", Pane: oldChat}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	panes := map[string]struct {
		pane string
		kept bool
	}{
		"archived chat":           {oldChat, false},
		"archived work pane":      {park(idle, tmux.OwnerOption, "idle/old"), false},
		"archived split":          {park(idle, tmux.OwnerOption, "split/old"), false},
		"archived reader":         {park(idle, tmux.ReaderOption, "old"), false},
		"archived Hunk":           {park(idle, tmux.KindOption, tmux.KindHunk, tmux.TicketOption, "old"), false},
		"Hunk without its repo":   {bare, false},
		"Hunk with notes":         {noted, true},
		"Hunk with its repo":      {hunk(t.TempDir()), true},
		"open split":              {park(idle, tmux.OwnerOption, "split/open"), true},
		"unowned pane":            {park(idle), true},
		"stopped chat":            {stopped, true},
		"dead pane left behind":   {left, false},
		"dead pane just started":  {fresh, true},
		"on screen, now archived": {work, true},
	}
	if err := w.Tmux.SetOptions(t.Context(), tmux.PaneOption(work, tmux.OwnerOption, "work/old")); err != nil {
		t.Fatal(err)
	}
	tmuxtest.Wait(t, "exits", func() bool {
		p := w.Panes(t)
		return p[stopped].Dead && p[left].Dead && p[fresh].Dead
	})

	if _, _, err := c.Archive(t.Context(), "old", nil); err != nil {
		t.Fatal(err)
	}
	live := w.Panes(t)
	for name, p := range panes {
		if _, ok := live[p.pane]; ok != p.kept {
			t.Errorf("%s: kept %v, want %v", name, ok, p.kept)
		}
	}

	// Once it is swapped out, the pane that was on screen goes too.
	if err := w.Tmux.Swap(t.Context(), work, panes["unowned pane"].pane); err != nil {
		t.Fatal(err)
	}
	if n, err := c.ClosePanes(t.Context()); n != 1 || err != nil {
		t.Fatalf("closed %d, %v", n, err)
	}
}
