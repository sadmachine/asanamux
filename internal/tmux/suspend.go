package tmux

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Pane options that identify a pane and record how to restore it. They live
// on the pane, so they survive a sidebar reload and go with the tmux server.
const (
	KindOption       = "@asanamux-kind"   // what the pane runs, a Kind constant
	TicketOption     = "@asanamux-ticket" // the ticket it belongs to
	RepoOption       = "@asanamux-repo"   // the repo a Hunk window is open on
	CommitOption     = "@asanamux-commit" // the commit a Hunk window shows
	ParkedOption     = "@asanamux-parked" // when it was last parked or pasted into
	suspendedOption  = "@asanamux-suspended"
	restoringOption  = "@asanamux-restoring"
	agentStateOption = "@asanamux-agent-state" // a chat's state when suspended
	errorOption      = "@asanamux-error"       // why the last restore failed
)

// Kinds of pane that can be suspended.
const (
	KindChat   = "chat"
	KindReader = "reader"
	KindDraft  = "draft" // the comment draft editor
	KindHunk   = "hunk"
)

// asleep is a tmux format, true while a pane holds its placeholder. A pane
// being restored keeps its suspended time until the restore is confirmed.
const asleep = "#{?#{" + restoringOption + "},,#{" + suspendedOption + "}}"

// ErrSuspended reports a paste refused because the pane holds a placeholder.
var ErrSuspended = errors.New("the pane is suspended")

// Suspended reports whether the pane holds a placeholder instead of its
// command.
func (p PaneInfo) Suspended() bool { return !p.SuspendedAt.IsZero() && p.RestoringAt.IsZero() }

// Restoring reports whether the pane's command was started again and has not
// proved itself yet.
func (p PaneInfo) Restoring() bool { return !p.RestoringAt.IsZero() }

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

func parseUnix(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// PaneOption sets a pane's option; an empty value clears it.
func PaneOption(pane, name, value string) Option {
	return Option{Flags: "-p", Target: pane, Name: name, Value: value}
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%/.:-]+$`)

// quote makes s one literal word of a tmux or shell command string.
func quote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func commandString(cmds [][]string) string {
	var out []string
	for _, cmd := range cmds {
		words := make([]string, len(cmd))
		for i, w := range cmd {
			words[i] = quote(w)
		}
		out = append(out, strings.Join(words, " "))
	}
	return strings.Join(out, " ; ")
}

// onlyIf runs cmds when the format cond holds for pane, and reports whether
// it did. The server tests and acts in one step, so nothing can change the
// pane in between.
func (c Client) onlyIf(ctx context.Context, pane, cond string, cmds ...[]string) (bool, error) {
	out, err := c.tmux(ctx, nil, "if-shell", "-F", "-t", pane, cond, commandString(cmds), "display-message -p skipped")
	return err == nil && strings.TrimSpace(out) != "skipped", err
}

func setCommands(opts []Option) [][]string {
	var out [][]string
	for _, o := range opts {
		out = append(out, []string{"set-option", o.Flags, "-t", o.Target, o.Name, o.Value})
	}
	return out
}

func respawn(pane string, spec PaneSpec) []string {
	return append(append([]string{"respawn-pane", "-k", "-t", pane}, spec.flags()...), spec.Argv...)
}

// placeholder prints $1 and waits. Enter runs $2 in the tmux server, outside
// the pane, so replacing the pane does not stop it.
const placeholder = `trap '' INT QUIT TSTP
stty -echo 2>/dev/null
printf '\033[?25l\033[H\033[2J%s' "$1"
while :; do read -r _ && tmux run-shell -b "$2"; done`

// Placeholder is the process a suspended pane holds: a shell showing text.
// Enter in the pane runs `self resume pane`.
func Placeholder(self, pane, text string) PaneSpec {
	shell := func(s string) string { return strings.ReplaceAll(quote(s), "#", "##") }
	return PaneSpec{Argv: []string{"sh", "-c", placeholder, "sh", text, shell(self) + " resume " + shell(pane) + " >/dev/null 2>&1"}}
}

// Suspend replaces pane's command with hold, as long as the pane is still
// the one described by was: parked, off every screen, and neither restarted
// nor pasted into since. The pane keeps its ID, place, and options. It is
// marked first: should tmux then fail to start hold, the pane has lost its
// command but can still be restored.
func (c Client) Suspend(ctx context.Context, pane string, was PaneInfo, hold PaneSpec, at time.Time) (bool, error) {
	eq := func(name, value string) string { return "#{==:#{" + name + "}," + value + "}" }
	and := func(a, b string) string { return "#{&&:" + a + "," + b + "}" }
	cond := and(and(eq("session_name", Park), eq("session_attached", "0")),
		and(eq("pane_pid", was.PID), and(eq(ParkedOption, unix(was.Parked)), eq(suspendedOption, ""))))
	return c.onlyIf(ctx, pane, cond, append(setCommands(suspendOptions(pane, was, at)), respawn(pane, hold))...)
}

func suspendOptions(pane string, p PaneInfo, at time.Time) []Option {
	return []Option{
		PaneOption(pane, KindOption, p.Kind), PaneOption(pane, TicketOption, p.Ticket),
		PaneOption(pane, agentStateOption, p.AgentState), PaneOption(pane, errorOption, ""),
		PaneOption(pane, restoringOption, ""), PaneOption(pane, suspendedOption, unix(at)),
	}
}

// NewSuspended opens a parked pane that starts out suspended, or, given a
// pane, suspends that one whatever it runs.
func (c Client) NewSuspended(ctx context.Context, pane string, p PaneInfo, hold func(pane string) PaneSpec, at time.Time) (string, error) {
	var err error
	if pane == "" {
		if pane, err = c.NewParkedPane(ctx, PaneSpec{Argv: holdCommand}); err != nil {
			return "", err
		}
	}
	if err = c.SetOptions(ctx, suspendOptions(pane, p, at)...); err == nil {
		err = c.Respawn(ctx, pane, hold(pane))
	}
	return pane, err
}

// Redraw shows hold in a pane that is still suspended.
func (c Client) Redraw(ctx context.Context, pane string, hold PaneSpec) error {
	_, err := c.onlyIf(ctx, pane, asleep, respawn(pane, hold))
	return err
}

// Wake starts spec in a suspended pane and reports whether it did; false
// means something else woke the pane first. The pane outlives a failing
// command, so FailedWake can suspend it again.
func (c Client) Wake(ctx context.Context, pane string, spec PaneSpec, at time.Time) (bool, error) {
	return c.onlyIf(ctx, pane, asleep,
		// The format is empty when unset or off, which only splits are.
		[]string{"if-shell", "-F", "-t", pane, "#{!=:#{remain-on-exit},on}", commandString([][]string{{"set-option", "-p", "-t", pane, "remain-on-exit", "failed"}})},
		respawn(pane, spec),
		[]string{"set-option", "-p", "-t", pane, errorOption, ""},
		[]string{"set-option", "-p", "-t", pane, restoringOption, unix(at)})
}

// Awake confirms a restore: the pane is an ordinary running pane again.
func (c Client) Awake(ctx context.Context, pane, kind string) error {
	opts := []Option{PaneOption(pane, suspendedOption, ""), PaneOption(pane, restoringOption, "")}
	if kind == KindReader || kind == KindDraft {
		opts = append(opts, PaneOption(pane, "remain-on-exit", "off"))
	}
	return c.SetOptions(ctx, opts...)
}

// FailedWake suspends a pane again when its restored command has died,
// keeping why.
func (c Client) FailedWake(ctx context.Context, pane string, hold PaneSpec, why string) error {
	_, err := c.onlyIf(ctx, pane, "#{&&:#{"+restoringOption+"},#{pane_dead}}",
		[]string{"set-option", "-p", "-t", pane, errorOption, why},
		[]string{"set-option", "-p", "-t", pane, restoringOption, ""},
		respawn(pane, hold))
	return err
}

// SetWakeError records why a suspended pane could not be restored.
func (c Client) SetWakeError(ctx context.Context, pane string, hold PaneSpec, why string) error {
	_, err := c.onlyIf(ctx, pane, asleep, []string{"set-option", "-p", "-t", pane, errorOption, why}, respawn(pane, hold))
	return err
}

// Screen is what a pane shows and the terminal modes its program set.
type Screen struct {
	Text   string
	Cursor bool // the text cursor is visible
	// BeforeCursor is the cursor's line up to the cursor.
	BeforeCursor string
	// TakesPaste reports bracketed paste mode, which agent CLIs turn on once
	// they read input. It is true on a tmux too old to tell.
	TakesPaste bool
}

// Screen reads what pane shows now.
func (c Client) Screen(ctx context.Context, pane string) (Screen, error) {
	out, err := c.tmux(ctx, nil, "display-message", "-p", "-t", pane, "#{cursor_flag},#{bracket_paste_flag},#{cursor_x},#{cursor_y}", ";", "capture-pane", "-p", "-t", pane)
	if err != nil {
		return Screen{}, err
	}
	modes, text, _ := strings.Cut(out, "\n")
	f := append(strings.Split(modes, ","), "", "", "")
	s := Screen{Text: strings.TrimRight(text, " \n"), Cursor: f[0] != "0", TakesPaste: f[1] != "0"}
	x, _ := strconv.Atoi(f[2])
	y, _ := strconv.Atoi(f[3])
	if lines := strings.Split(text, "\n"); y < len(lines) {
		s.BeforeCursor = ansi.Truncate(lines[y], x, "")
	}
	return s, nil
}

// LastOutput reads what a dead pane's command left. tmux scrolls the screen
// up a line to add its own note, so this starts one line above it.
func (c Client) LastOutput(ctx context.Context, pane string) (string, error) {
	return c.tmux(ctx, nil, "capture-pane", "-p", "-S", "-1", "-t", pane)
}
