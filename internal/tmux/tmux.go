// Package tmux drives the tmux CLI: the asanamux session, panes parked in a
// hidden session, and swapping them into view.
package tmux

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
)

// Session names.
const (
	Main = "asanamux"
	Park = "asanamux-park"
)

// holdCommand keeps a new parked pane alive until it is respawned with its real
// command, so remain-on-exit is set before that command can exit.
var holdCommand = []string{"sleep", "86400"}

const holdArgv = "sleep 86400"

// summaryOption marks a pane running `asanamux summary`, so any sidebar,
// including one started by a reload, closes it once it is off screen.
const summaryOption = "@asanamux-summary"

// Client runs tmux. A non-empty Socket selects a private server (tmux -L).
type Client struct {
	Socket string
	Run    cmdrun.Runner
}

// PaneSpec is a command to run in a new pane.
type PaneSpec struct {
	Dir  string
	Env  map[string]string
	Argv []string
}

// PaneInfo describes a pane and its ticket metadata on the tmux server.
type PaneInfo struct {
	Dead           bool
	ExitStatus     int
	Session        string
	Window         string
	Summary        bool   // marked with MarkSummary
	Size           string // columns x rows
	Owner          string // role/ticket, set by the sidebar
	ReaderTicket   string
	DescriptionSHA string

	// Set by asanamux to suspend and restore the pane; see suspend.go.
	PID                      string
	Kind, Ticket             string
	Repo, Commit             string
	Parked                   time.Time
	SuspendedAt, RestoringAt time.Time
	AgentState, Error        string
}

func (c Client) base() []string {
	if c.Socket != "" {
		return []string{"tmux", "-L", c.Socket}
	}
	return []string{"tmux"}
}

// tmux runs one tmux command; a non-zero exit is an error carrying stderr.
func (c Client) tmux(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	r, err := c.Run.Run(ctx, cmdrun.Cmd{Argv: append(c.base(), args...), Stdin: stdin})
	if err != nil {
		return "", fmt.Errorf("tmux %s: %w", args[0], err)
	}
	if r.ExitCode != 0 {
		return r.Stdout, fmt.Errorf("tmux %s: %s", args[0], strings.TrimSpace(r.Stderr))
	}
	return r.Stdout, nil
}

func envFlags(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		out = append(out, "-e", k+"="+env[k])
	}
	return out
}

func (s PaneSpec) flags() []string {
	var out []string
	if s.Dir != "" {
		out = append(out, "-c", s.Dir)
	}
	return append(out, envFlags(s.Env)...)
}

// HasSession reports whether a session with exactly this name exists.
func (c Client) HasSession(ctx context.Context, name string) (bool, error) {
	r, err := c.Run.Run(ctx, cmdrun.Cmd{Argv: append(c.base(), "has-session", "-t", "="+name)})
	if err != nil {
		return false, err
	}
	return r.ExitCode == 0, nil
}

// NewSession starts a detached session running argv and returns its pane.
func (c Client) NewSession(ctx context.Context, name, dir string, argv []string) (string, error) {
	args := []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name}
	if dir != "" {
		args = append(args, "-c", dir)
	}
	out, err := c.tmux(ctx, nil, append(args, argv...)...)
	return strings.TrimSpace(out), err
}

// Split opens a pane to the right of target and leaves target width columns.
// A zero width keeps tmux's even split.
func (c Client) Split(ctx context.Context, target string, width int, spec PaneSpec) (string, error) {
	args := append([]string{"split-window", "-h", "-P", "-F", "#{pane_id}", "-t", target}, spec.flags()...)
	out, err := c.tmux(ctx, nil, append(args, spec.Argv...)...)
	if err != nil {
		return "", err
	}
	if width > 0 {
		if _, err := c.tmux(ctx, nil, "resize-pane", "-t", target, "-x", strconv.Itoa(width)); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(out), nil
}

// NewParkedPane starts spec in a new window of the park session, creating the
// session when needed. The pane stays after its command exits.
func (c Client) NewParkedPane(ctx context.Context, spec PaneSpec) (string, error) {
	ok, err := c.HasSession(ctx, Park)
	if err != nil {
		return "", err
	}
	var out string
	if ok {
		out, err = c.tmux(ctx, nil, append([]string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "=" + Park + ":"}, holdCommand...)...)
	} else {
		out, err = c.tmux(ctx, nil, append([]string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", Park}, holdCommand...)...)
	}
	if err != nil {
		return "", err
	}
	pane := strings.TrimSpace(out)
	if _, err := c.tmux(ctx, nil, "set-option", "-p", "-t", pane, "remain-on-exit", "on",
		";", "set-option", "-p", "-t", pane, ParkedOption, unix(time.Now())); err != nil {
		return "", err
	}
	if err := c.Respawn(ctx, pane, spec); err != nil {
		_ = c.Kill(ctx, pane)
		return "", err
	}
	return pane, nil
}

// Respawn replaces pane's command with spec, keeping the pane and its place.
func (c Client) Respawn(ctx context.Context, pane string, spec PaneSpec) error {
	_, err := c.tmux(ctx, nil, respawn(pane, spec)...)
	return err
}

// MarkSummary marks pane as a ticket summary; Panes reports the mark.
func (c Client) MarkSummary(ctx context.Context, pane string) error {
	_, err := c.tmux(ctx, nil, "set-option", "-p", "-t", pane, summaryOption, "1")
	return err
}

// Option is one tmux option to set: Flags such as -p, -w, or -s, the target
// it applies to, its name, and its value.
type Option struct{ Flags, Target, Name, Value string }

// SetOptions sets every option in one tmux call.
func (c Client) SetOptions(ctx context.Context, opts ...Option) error {
	var args []string
	for i, o := range opts {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, "set-option")
		if o.Flags != "" {
			args = append(args, o.Flags)
		}
		if o.Target != "" {
			args = append(args, "-t", o.Target)
		}
		args = append(args, o.Name, o.Value)
	}
	if len(args) == 0 {
		return nil
	}
	_, err := c.tmux(ctx, nil, args...)
	return err
}

// BindFocus binds key in tmux's root table to select the leftmost pane, the
// sidebar, while the asanamux session is current; elsewhere the key passes
// through to the pane.
func (c Client) BindFocus(ctx context.Context, key string) error {
	_, err := c.tmux(ctx, nil, "bind-key", "-n", key, "if-shell", "-F", "#{==:#{session_name},"+Main+"}",
		// Quoted, since tmux reads a bare {left} as a command block.
		"select-pane -t '{left}'", "send-keys "+key)
	return err
}

// Swap puts pane where shown is; shown takes pane's old place, parked from
// now on.
func (c Client) Swap(ctx context.Context, shown, pane string) error {
	_, err := c.tmux(ctx, nil, "swap-pane", "-d", "-s", pane, "-t", shown,
		";", "set-option", "-p", "-t", shown, ParkedOption, unix(time.Now()))
	return err
}

// Paste types text into pane as a bracketed paste, then Enter when enter.
// The buffer is named for the pane, so pastes into two panes cannot mix.
// A suspended pane takes no paste: that is ErrSuspended. The paste restarts
// the pane's parked time, so the pane is not suspended before its agent has
// started on the text.
func (c Client) Paste(ctx context.Context, pane, text string, enter bool) error {
	buf := "asanamux-" + pane
	if _, err := c.tmux(ctx, strings.NewReader(text), "load-buffer", "-b", buf, "-"); err != nil {
		return err
	}
	ok, err := c.onlyIf(ctx, pane, "#{?"+asleep+",,1}",
		[]string{"set-option", "-p", "-t", pane, ParkedOption, unix(time.Now())},
		[]string{"paste-buffer", "-p", "-d", "-b", buf, "-t", pane})
	if err != nil {
		return err
	}
	if !ok {
		_, _ = c.tmux(ctx, nil, "delete-buffer", "-b", buf)
		return ErrSuspended
	}
	if enter {
		_, err := c.tmux(ctx, nil, "send-keys", "-t", pane, "Enter")
		return err
	}
	return nil
}

// paneFields are the formats Panes reads, in PaneInfo's parsing order. The
// repo path comes last, since only it could hold a tab.
var paneFields = []string{"pane_id", "pane_dead", "pane_dead_status", "session_name", summaryOption, "pane_width}x#{pane_height",
	"window_id", OwnerOption, ReaderOption, DescriptionOption, "pane_pid", KindOption, TicketOption, CommitOption, ParkedOption,
	suspendedOption, restoringOption, agentStateOption, errorOption, RepoOption}

var panesFormat = "#{" + strings.Join(paneFields, "}\t#{") + "}"

// Panes lists every pane on the server. No server means no panes.
func (c Client) Panes(ctx context.Context) (map[string]PaneInfo, error) {
	r, err := c.Run.Run(ctx, cmdrun.Cmd{Argv: append(c.base(), "list-panes", "-a", "-F", panesFormat)})
	if err != nil {
		return nil, err
	}
	panes := map[string]PaneInfo{}
	if r.ExitCode != 0 {
		if strings.Contains(r.Stderr, "no server running") || strings.Contains(r.Stderr, "error connecting") {
			return panes, nil
		}
		return nil, fmt.Errorf("tmux list-panes: %s", strings.TrimSpace(r.Stderr))
	}
	for _, line := range strings.Split(strings.Trim(r.Stdout, "\n"), "\n") {
		f := strings.SplitN(line, "\t", len(paneFields))
		if len(f) < 10 {
			continue
		}
		for len(f) < len(paneFields) {
			f = append(f, "")
		}
		status, _ := strconv.Atoi(f[2])
		panes[f[0]] = PaneInfo{
			Dead: f[1] == "1", ExitStatus: status, Session: f[3], Summary: f[4] == "1",
			Size: f[5], Window: f[6], Owner: f[7], ReaderTicket: f[8], DescriptionSHA: f[9],
			PID: f[10], Kind: f[11], Ticket: f[12], Commit: f[13], Parked: parseUnix(f[14]), SuspendedAt: parseUnix(f[15]),
			RestoringAt: parseUnix(f[16]), AgentState: f[17], Error: f[18], Repo: f[19],
		}
	}
	return panes, nil
}

// Focus makes pane the active pane of its window.
func (c Client) Focus(ctx context.Context, pane string) error {
	_, err := c.tmux(ctx, nil, "select-pane", "-t", pane)
	return err
}

// Kill closes a pane.
func (c Client) Kill(ctx context.Context, pane string) error {
	_, err := c.tmux(ctx, nil, "kill-pane", "-t", pane)
	return err
}

// KillParked closes a pane if it is still in the park session, and reports
// whether it did.
func (c Client) KillParked(ctx context.Context, pane string) (bool, error) {
	return c.onlyIf(ctx, pane, "#{==:#{session_name},"+Park+"}", []string{"kill-pane", "-t", pane})
}

// Zoom zooms pane's window onto pane, or unzooms it, when it is not already so.
func (c Client) Zoom(ctx context.Context, pane string, on bool) error {
	out, err := c.tmux(ctx, nil, "display-message", "-p", "-t", pane, "#{window_zoomed_flag}")
	if err != nil {
		return err
	}
	if (strings.TrimSpace(out) == "1") == on {
		return nil
	}
	_, err = c.tmux(ctx, nil, "resize-pane", "-Z", "-t", pane)
	return err
}

// ServerID names this tmux server run as "pid:start_time". Pane IDs repeat
// across server runs, so a different ID means stored panes are stale.
func (c Client) ServerID(ctx context.Context) (string, error) {
	out, err := c.tmux(ctx, nil, "display-message", "-p", "#{pid}:#{start_time}")
	return strings.TrimSpace(out), err
}

// Message shows text in the status line of the current client.
func (c Client) Message(ctx context.Context, text string) error {
	_, err := c.tmux(ctx, nil, "display-message", text)
	return err
}

// Detach detaches the client showing the asanamux session.
func (c Client) Detach(ctx context.Context) error {
	_, err := c.tmux(ctx, nil, "detach-client", "-s", Main)
	return err
}

// Attach shows session name: switch-client inside tmux, else replace this
// process with `tmux attach`.
func (c Client) Attach(ctx context.Context, name string) error {
	if os.Getenv("TMUX") != "" {
		_, err := c.tmux(ctx, nil, "switch-client", "-t", "="+name)
		return err
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	return syscall.Exec(bin, append(c.base(), "attach-session", "-t", "="+name), os.Environ())
}

// OwnerOption links a pane to its ticket for the lifetime of the tmux server.
const OwnerOption = "@asanamux-owner"

// ParkSplit moves a split into its own window alongside parked work panes.
// An active split hands the focus to side first: tmux sends no focus-out to
// an active pane that break-pane -d moves away, and its program would go on
// as if it were in use.
func (c Client) ParkSplit(ctx context.Context, side, pane, owner string) error {
	_, err := c.tmux(ctx, nil, "set-option", "-p", "-t", pane, OwnerOption, owner,
		";", "set-option", "-p", "-t", pane, ParkedOption, unix(time.Now()),
		";", "if-shell", "-F", "-t", pane, "#{pane_active}", commandString([][]string{{"select-pane", "-t", side}}),
		";", "break-pane", "-d", "-s", pane, "-t", "="+Park+":")
	return err
}

// Join restores a parked split without taking focus from the sidebar.
// Columns counts the splits still to join plus the work pane. Zero places
// a description below the work pane.
func (c Client) Join(ctx context.Context, pane, work string, columns int) error {
	flags, percent := "-dv", 25
	if columns > 0 {
		flags, percent = "-dh", max(1, 100/columns)
	}
	_, err := c.tmux(ctx, nil, "join-pane", flags, "-s", pane, "-t", work, "-l", strconv.Itoa(percent)+"%")
	return err
}

// ReaderOption records the ticket shown by the sidebar's toggleable reader.
const ReaderOption = "@asanamux-reader"

// DescriptionOption marks a read-only preview with its commit SHA.
const DescriptionOption = "@asanamux-description"

type WindowPane struct {
	ID, ReaderTicket, DescriptionSHA string
}

// WindowPanes lists live panes in the window holding target.
func (c Client) WindowPanes(ctx context.Context, target string) ([]WindowPane, error) {
	out, err := c.tmux(ctx, nil, "list-panes", "-t", target, "-f", "#{!=:#{pane_dead},1}", "-F", "#{pane_id}\t#{"+ReaderOption+"}\t#{"+DescriptionOption+"}")
	if err != nil {
		return nil, err
	}
	var panes []WindowPane
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		id, rest, _ := strings.Cut(line, "\t")
		ticket, sha, _ := strings.Cut(rest, "\t")
		if id != "" {
			panes = append(panes, WindowPane{ID: id, ReaderTicket: ticket, DescriptionSHA: sha})
		}
	}
	return panes, nil
}

// Size returns a pane's usable columns and rows.
func (c Client) Size(ctx context.Context, pane string) (width, height int, err error) {
	out, err := c.tmux(ctx, nil, "display-message", "-p", "-t", pane, "#{pane_width} #{pane_height}")
	if err == nil {
		_, err = fmt.Sscan(out, &width, &height)
	}
	return
}

// Preview opens a detached, process-free pane below target. Text goes to
// the terminal via stdin, so callers must strip terminal control sequences.
func (c Client) Preview(ctx context.Context, target string, lines []string) (string, error) {
	in := strings.NewReader("\x1b[?25l" + strings.Join(lines, "\r\n"))
	out, err := c.tmux(ctx, in, "split-window", "-dIv", "-l", strconv.Itoa(len(lines)), "-P", "-F", "#{pane_id}", "-t", target)
	return strings.TrimSpace(out), err
}
