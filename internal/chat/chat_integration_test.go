package chat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

func TestStartRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	sock := fmt.Sprintf("asanamux-chat-%d", os.Getpid())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", sock, "kill-server").Run() })
	repo := t.TempDir()
	cfg := config.Default()
	cfg.Agent.Providers = map[string]config.Provider{"fake": {Command: []string{"sh", "-c", `printf %s "$1" > out.txt; sleep 600`, "sh"}}}
	st := state.Store{Dir: t.TempDir()}
	dir, _ := st.TicketDir("42")
	ctxFile := filepath.Join(dir, "context.md")
	text := "Ticket with \"quotes\", $(subshell), and\nnewlines"
	_ = os.WriteFile(ctxFile, []byte(text), 0o600)
	_, _ = st.Update(func(s *state.State) error {
		s.Tickets = []state.Ticket{{ID: "42", Repo: repo, Profile: "default", ContextFile: ctxFile}}
		return nil
	})
	s := Starter{Cfg: cfg, Store: st, Tmux: tmux.Client{Socket: sock, Run: cmdrun.Exec{}}, Run: cmdrun.Exec{}}
	if _, err := s.Start(context.Background(), StartRequest{TicketID: "42", Kind: state.KindExplore, Provider: "fake", Extra: "extra"}); err != nil {
		t.Fatal(err)
	}
	want := "extra\n\n" + text
	for range 100 {
		if b, err := os.ReadFile(filepath.Join(repo, "out.txt")); err == nil && string(b) == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(repo, "out.txt"))
	t.Fatalf("agent got %q, want %q", b, want)
}
