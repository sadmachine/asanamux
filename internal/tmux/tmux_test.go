package tmux

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/sadmachine/asanamux/internal/cmdrun"
)

func argv(c cmdrun.Cmd) string { return strings.Join(c.Argv, " ") }

var stamp = regexp.MustCompile(`(@asanamux-parked) \d+`)

// unstamped hides the time a pane was parked.
func unstamped(s string) string { return stamp.ReplaceAllString(s, "$1 NOW") }

func TestSwapArgv(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := (Client{Run: f}).Swap(context.Background(), "%1", "%7"); err != nil {
		t.Fatal(err)
	}
	if got := unstamped(argv(f.Recorded()[0])); got != "tmux swap-pane -d -s %7 -t %1 ; set-option -p -t %1 @asanamux-parked NOW" {
		t.Fatalf("got %q", got)
	}
}

func TestSocketFlag(t *testing.T) {
	f := &cmdrun.Fake{}
	_ = (Client{Socket: "s1", Run: f}).Kill(context.Background(), "%3")
	if got := argv(f.Recorded()[0]); got != "tmux -L s1 kill-pane -t %3" {
		t.Fatalf("got %q", got)
	}
}

// Each pane gets its own paste buffer, so pastes into two panes at once do
// not swap text.
func TestPasteUsesStdin(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := (Client{Run: f}).Paste(context.Background(), "%2", "hello $(x)", true); err != nil {
		t.Fatal(err)
	}
	calls := f.Recorded()
	if len(calls) != 3 {
		t.Fatalf("calls: %d", len(calls))
	}
	if argv(calls[0]) != "tmux load-buffer -b asanamux-%2 -" || cmdrun.StdinText(calls[0]) != "hello $(x)" {
		t.Fatalf("load: %q %q", argv(calls[0]), cmdrun.StdinText(calls[0]))
	}
	if !strings.HasSuffix(unstamped(argv(calls[1])), ",1} set-option -p -t %2 @asanamux-parked NOW ; paste-buffer -p -d -b asanamux-%2 -t %2 display-message -p skipped") || argv(calls[2]) != "tmux send-keys -t %2 Enter" {
		t.Fatalf("paste: %q / %q", argv(calls[1]), argv(calls[2]))
	}
}

func TestPasteWithoutEnter(t *testing.T) {
	f := &cmdrun.Fake{}
	_ = (Client{Run: f}).Paste(context.Background(), "%2", "x", false)
	if len(f.Recorded()) != 2 {
		t.Fatal("sent Enter")
	}
}

func TestPanesParses(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: "%3\t1\t2\tasanamux-park\t\t80x24\t@1\t\t\t\n%4\t0\t\tasanamux\t1\t90x30\t@2\t\t\t\n"}, nil
	}}
	got, err := (Client{Run: f}).Panes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got["%3"].Dead || got["%3"].ExitStatus != 2 || got["%3"].Session != "asanamux-park" || got["%3"].Summary || got["%4"].Dead || !got["%4"].Summary || got["%4"].Size != "90x30" {
		t.Fatalf("%+v", got)
	}
}

func TestMarkSummaryAndRespawnArgv(t *testing.T) {
	f := &cmdrun.Fake{}
	c := Client{Run: f}
	if err := c.MarkSummary(context.Background(), "%4"); err != nil {
		t.Fatal(err)
	}
	if err := c.Respawn(context.Background(), "%4", PaneSpec{Argv: []string{"/bin/asanamux", "summary", "42"}}); err != nil {
		t.Fatal(err)
	}
	got := argv(f.Recorded()[0]) + "\n" + argv(f.Recorded()[1])
	if got != "tmux set-option -p -t %4 @asanamux-summary 1\ntmux respawn-pane -k -t %4 /bin/asanamux summary 42" {
		t.Fatalf("got\n%s", got)
	}
}

func TestPanesNoServer(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{ExitCode: 1, Stderr: "no server running on /tmp/x"}, nil
	}}
	got, err := (Client{Run: f}).Panes(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestErrorIncludesStderr(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{ExitCode: 1, Stderr: "can't find pane: %9\n"}, nil
	}}
	err := (Client{Run: f}).Kill(context.Background(), "%9")
	if err == nil || !strings.Contains(err.Error(), "can't find pane: %9") {
		t.Fatalf("err = %v", err)
	}
}

func TestNewParkedPaneArgv(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		switch c.Argv[1] {
		case "has-session":
			return cmdrun.Result{}, nil
		case "new-window":
			return cmdrun.Result{Stdout: "%8\n"}, nil
		}
		return cmdrun.Result{}, nil
	}}
	id, err := (Client{Run: f}).NewParkedPane(context.Background(), PaneSpec{
		Dir: "/w", Env: map[string]string{"B": "2", "A": "1"}, Argv: []string{"claude", "hi there"},
	})
	if err != nil || id != "%8" {
		t.Fatalf("%q %v", id, err)
	}
	var got []string
	for _, c := range f.Recorded() {
		got = append(got, unstamped(argv(c)))
	}
	want := []string{
		"tmux has-session -t =asanamux-park",
		"tmux new-window -d -P -F #{pane_id} -t =asanamux-park: " + holdArgv,
		"tmux set-option -p -t %8 remain-on-exit on ; set-option -p -t %8 @asanamux-parked NOW",
		"tmux respawn-pane -k -t %8 -c /w -e A=1 -e B=2 claude hi there",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}

func TestNewParkedPaneCreatesSession(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		switch c.Argv[1] {
		case "has-session":
			return cmdrun.Result{ExitCode: 1}, nil
		case "new-session":
			return cmdrun.Result{Stdout: "%5\n"}, nil
		}
		return cmdrun.Result{}, nil
	}}
	id, err := (Client{Run: f}).NewParkedPane(context.Background(), PaneSpec{Dir: "/w", Argv: []string{"x"}})
	if err != nil || id != "%5" {
		t.Fatalf("%q %v", id, err)
	}
	if got := argv(f.Recorded()[1]); got != "tmux new-session -d -P -F #{pane_id} -s asanamux-park "+holdArgv {
		t.Fatalf("got %q", got)
	}
}

func TestZoomOnlyWhenDifferent(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(c cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: "1\n"}, nil
	}}
	_ = (Client{Run: f}).Zoom(context.Background(), "%1", true)
	if len(f.Recorded()) != 1 {
		t.Fatal("toggled an already zoomed pane")
	}
	_ = (Client{Run: f}).Zoom(context.Background(), "%1", false)
	if got := argv(f.Recorded()[2]); got != "tmux resize-pane -Z -t %1" {
		t.Fatalf("got %q", got)
	}
}

func TestWindowPanes(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) {
		return cmdrun.Result{Stdout: "%1\t\t\n%2\t42\t\n%3\t\tabc\n"}, nil
	}}
	got, err := (Client{Run: f}).WindowPanes(context.Background(), "%1")
	if err != nil || len(got) != 3 || got[2].DescriptionSHA != "abc" || got[0].ID != "%1" || got[1] != (WindowPane{ID: "%2", ReaderTicket: "42"}) {
		t.Fatalf("%v %v", got, err)
	}
	if argv(f.Recorded()[0]) != "tmux list-panes -t %1 -f #{!=:#{pane_dead},1} -F #{pane_id}\t#{@asanamux-reader}\t#{@asanamux-description}" {
		t.Fatal(argv(f.Recorded()[0]))
	}
}

func TestServerID(t *testing.T) {
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) { return cmdrun.Result{Stdout: "42:100\n"}, nil }}
	id, err := (Client{Run: f}).ServerID(context.Background())
	if err != nil || id != "42:100" {
		t.Fatalf("%q %v", id, err)
	}
	if got := argv(f.Recorded()[0]); got != "tmux display-message -p #{pid}:#{start_time}" {
		t.Fatalf("got %q", got)
	}
}

func TestMessage(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := (Client{Run: f}).Message(context.Background(), "nothing needs you"); err != nil {
		t.Fatal(err)
	}
	if got := argv(f.Recorded()[0]); got != "tmux display-message nothing needs you" {
		t.Fatalf("got %q", got)
	}
}

func TestParkSplitArgv(t *testing.T) {
	f := &cmdrun.Fake{}
	if err := (Client{Run: f}).ParkSplit(context.Background(), "%1", "%3", "split/42"); err != nil {
		t.Fatal(err)
	}
	want := "tmux set-option -p -t %3 @asanamux-owner split/42 ; set-option -p -t %3 @asanamux-parked NOW" +
		" ; if-shell -F -t %3 #{pane_active} select-pane -t %1 ; break-pane -d -s %3 -t =asanamux-park:"
	if got := f.Recorded(); len(got) != 1 || unstamped(argv(got[0])) != want {
		t.Fatalf("got %v, want %q", got, want)
	}
}
