package ui

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

func TestIntegrationTicketPanes(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	c := tmux.Client{Socket: fmt.Sprintf("asanamux-ui-test-%d-%d", os.Getpid(), time.Now().UnixNano()), Run: cmdrun.Exec{}}
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", c.Socket, "kill-server").Run() })
	ctx := t.Context()
	spec := tmux.PaneSpec{Argv: []string{"sleep", "600"}}
	must := func(p string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	side := must(c.NewSession(ctx, tmux.Main, "", spec.Argv))
	work := must(c.Split(ctx, side, 25, spec))
	extra := must(c.Split(ctx, work, 0, spec))
	nested := must(c.Split(ctx, extra, 0, spec))
	preview := must(c.Preview(ctx, work, []string{"commit description"}))
	if err := c.SetOptions(ctx, tmux.Option{Flags: "-p", Target: preview, Name: tmux.DescriptionOption, Value: "abc"}); err != nil {
		t.Fatal(err)
	}
	other := must(c.NewParkedPane(ctx, spec))
	if err := c.Focus(ctx, side); err != nil {
		t.Fatal(err)
	}
	display := func(pane, format string) string {
		out, err := exec.Command("tmux", "-L", c.Socket, "display-message", "-p", "-t", pane, format).Output()
		return must(string(out), err)
	}
	geometry := func() string {
		const format = "#{pane_left},#{pane_top} #{pane_width}x#{pane_height}"
		return display(side, format) + display(work, format) + display(extra, format) + display(nested, format) + display(preview, format)
	}
	if err := exec.Command("tmux", "-L", c.Socket, "resize-pane", "-t", extra, "-x", "15").Run(); err != nil {
		t.Fatal(err)
	}
	original := geometry()
	pid := display(extra, "#{pane_pid}")
	m := New(Deps{Tmux: c, SidebarPane: side})
	m.st.Tickets = []state.Ticket{{ID: "42", Chats: []state.Chat{{ID: "a", Pane: work}}}, {ID: "73", Chats: []state.Chat{{ID: "b", Pane: other}}}}
	m.active, m.shown = "42", work
	m.rememberWork("42", work)
	check := func(id, shown string, visible bool) {
		t.Helper()
		m.switchTicket(id)
		panes, err := c.Panes(ctx)
		if err != nil || m.status != "" || m.shown != shown || panes[shown].Session != tmux.Main ||
			(panes[extra].Session == tmux.Main) != visible || (panes[preview].Session == tmux.Main) != visible ||
			display(extra, "#{pane_pid}") != pid || display(side, "#{pane_active}") != "1\n" {
			t.Fatalf("switch to %s: %v %s %v", id, err, m.status, panes)
		}
	}
	check("73", other, false)
	if err := exec.Command("tmux", "-L", c.Socket, "resize-pane", "-t", side, "-x", "18").Run(); err != nil {
		t.Fatal(err)
	}
	check("42", work, true)
	if got := geometry(); got != original {
		t.Fatalf("pane geometry changed:\n%s want:\n%s", got, original)
	}
	// `asanamux next` can switch tickets while a split has the focus.
	if err := c.Focus(ctx, extra); err != nil {
		t.Fatal(err)
	}
	check("73", other, false)
	if got := display(side, "#{pane_width}"); got != "18\n" {
		t.Fatalf("other sidebar width %s", got)
	}
	// A recreated summary or a late step has a new ID in the same work slot.
	work = must(c.NewParkedPane(ctx, spec))
	m.startedPane("42", work)
	check("42", work, true)
	if got := geometry(); got != original {
		t.Fatalf("replacement pane geometry:\n%s want:\n%s", got, original)
	}
	// tmux 3.8 saves the active pane with the layout.
	if err := c.Focus(ctx, work); err != nil {
		t.Fatal(err)
	}
	check("73", other, false)
	check("42", work, true)
}

func TestLateStepStaysWithTicket(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%3": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42"}, state.Ticket{ID: "73"})
	press(m, "}")
	shown := m.shown
	m.Update(stepStartedMsg{ticketID: "42", pane: "%3"})
	if m.shown != shown || ft.visible["%3"] {
		t.Fatal("late step took over another ticket")
	}
	press(m, "{")
	if m.shown != "%3" {
		t.Fatalf("lost step: %v", ft.calls)
	}
}

func TestNoSelectionParksTicket(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true, "%3": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42"})
	ft.visible["%3"] = true
	m.filter = "no match"
	m.rebuild()
	m.Update(spinMsg{})
	if ft.visible["%2"] || ft.visible["%3"] || m.shown != m.summary[""] {
		t.Fatal("ticket visible without a selection")
	}
	m.filter = ""
	m.rebuild()
	m.Update(spinMsg{})
	if !ft.visible["%2"] || !ft.visible["%3"] {
		t.Fatal("lost filtered ticket")
	}
}
