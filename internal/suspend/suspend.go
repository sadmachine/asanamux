// Package suspend stops parked panes that have not been needed for a while
// and starts them again in place. A suspended pane keeps its tmux ID and
// options and runs only a small placeholder.
package suspend

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/review"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

const (
	// grace is the least time a pane stays parked before any limit applies,
	// so glancing at another ticket or sending a prompt suspends nothing.
	grace = time.Minute
	// A restored command that is still running after proven is taken to have
	// started. Chats are proven sooner, by their agent reporting in.
	proven     = 10 * time.Second
	chatProven = time.Minute
)

// Manager suspends and restores panes.
type Manager struct {
	Cfg   config.Config
	Store state.Store
	Tmux  tmux.Client
	Run   cmdrun.Runner
	Self  string // the asanamux executable, run by placeholders
	Now   func() time.Time
}

// Sweep suspends the parked panes the limits no longer allow and returns how
// many. groups places each ticket in the queue: panes of waiting tickets go
// as soon as they have been parked for the grace period, then tickets that
// need nothing, by age and number. Tickets that need you or are working are
// touched only when max_running is still exceeded.
func (m Manager) Sweep(ctx context.Context, groups map[string]workflow.Group) (int, error) {
	after, most := m.Cfg.Suspend.After.Duration, m.Cfg.Suspend.MaxRunning
	if after == 0 && most == 0 {
		return 0, nil
	}
	panes, err := m.Tmux.Panes(ctx)
	if err != nil {
		return 0, err
	}
	st, err := m.Store.Load()
	if err != nil {
		return 0, err
	}
	rank := func(ticket string) int {
		switch g, ok := groups[ticket]; {
		case ok && (g == workflow.Waiting || g == workflow.WaitingFeedback):
			return 0
		case ok && g == workflow.DoneGroup:
			return 1
		}
		return 2
	}
	now := m.Now()
	running := 0
	var stamps []tmux.Option
	var queue []string
	for pane, info := range panes {
		// Summaries and commit descriptions close or cost nothing.
		if info.Session != tmux.Park || info.Dead || info.Suspended() || info.Summary || info.DescriptionSHA != "" {
			continue
		}
		running++
		if info.Parked.IsZero() {
			// Parked by an older asanamux: its time starts now.
			stamps = append(stamps, tmux.PaneOption(pane, tmux.ParkedOption, strconv.FormatInt(now.Unix(), 10)))
			continue
		}
		if t, ok := m.identify(st, pane, info); ok && now.Sub(info.Parked) >= grace {
			panes[pane] = t
			queue = append(queue, pane)
		}
	}
	errs := []error{m.Tmux.SetOptions(ctx, stamps...)}
	slices.SortFunc(queue, func(a, b string) int {
		x, y := panes[a], panes[b]
		return cmp.Or(rank(x.Ticket)-rank(y.Ticket), x.Parked.Compare(y.Parked), len(a)-len(b), strings.Compare(a, b))
	})
	done := 0
	for _, pane := range queue {
		info := panes[pane]
		r := rank(info.Ticket)
		if r != 0 && (r != 1 || after == 0 || now.Sub(info.Parked) < after) && (most == 0 || running <= most) {
			continue
		}
		ok, err := m.suspend(ctx, pane, info)
		errs = append(errs, err)
		if ok {
			done++
			running--
		}
	}
	return done, errors.Join(errs...)
}

// identify fills in what pane runs from its options and the stored chats. It
// refuses panes asanamux cannot rebuild: steps, manual splits, draft editors
// (asanamate keeps unsaved text only in memory), and archived tickets' panes.
func (m Manager) identify(st state.State, pane string, info tmux.PaneInfo) (tmux.PaneInfo, bool) {
	if t, c := findChat(st, pane); c != nil {
		info.Kind, info.Ticket = tmux.KindChat, t.ID
		return info, c.SessionID != "" && chat.CanResume(*c, m.Cfg)
	}
	if info.Kind == "" && info.ReaderTicket != "" {
		// Opened by an asanamux that did not record kinds.
		info.Kind, info.Ticket = tmux.KindReader, info.ReaderTicket
	}
	if t := st.Ticket(info.Ticket); t == nil || t.Archived {
		return info, false
	}
	return info, info.Kind == tmux.KindReader || info.Kind == tmux.KindHunk && info.Repo != "" && info.Commit != ""
}

func findChat(st state.State, pane string) (*state.Ticket, *state.Chat) {
	for i := range st.Tickets {
		t := &st.Tickets[i]
		if t.Archived {
			continue
		}
		for j := range t.Chats {
			if t.Chats[j].Pane == pane {
				return t, &t.Chats[j]
			}
		}
	}
	return nil, nil
}

// suspend checks again that pane is at rest and holds nothing unsaved, then
// replaces its command.
func (m Manager) suspend(ctx context.Context, pane string, info tmux.PaneInfo) (bool, error) {
	ok, err := false, error(nil)
	switch info.Kind {
	case tmux.KindChat:
		if info.AgentState, err = m.chatAtRest(ctx, pane); info.AgentState != "" {
			ok, err = m.emptyPrompt(ctx, pane)
		}
	case tmux.KindReader:
		ok, err = m.noInput(ctx, pane, readerInput)
	case tmux.KindHunk:
		h := review.Hunk{Run: m.Run}
		if ok, err = h.Disposable(ctx, pane, info.Commit); ok {
			ok, err = m.noInput(ctx, pane, hunkInput)
		}
	}
	if err != nil || !ok {
		return false, err
	}
	now := m.Now()
	info.SuspendedAt, info.Error = now, ""
	return m.Tmux.Suspend(ctx, pane, info, m.placeholder(pane, info), now)
}

// chatAtRest returns the state of pane's chat when it is safe to stop: every
// agent on its session is at rest and its directory is there to resume in.
// Matching needs the session ID, since /clear and the like start another.
func (m Manager) chatAtRest(ctx context.Context, pane string) (string, error) {
	st, err := m.Store.Load()
	if err != nil {
		return "", err
	}
	t, c := findChat(st, pane)
	if c == nil || len(m.Cfg.Agents.Command) == 0 {
		return "", nil
	}
	dir := c.Dir
	if c.Linked {
		dir = t.Repo
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", nil
	}
	rows, err := agentsrc.List(ctx, m.Run, m.Cfg.Agents.Command, m.Cfg.Agents.States)
	if err != nil {
		return "", err
	}
	found := ""
	for _, r := range rows {
		if r.SessionID != c.SessionID {
			continue
		}
		if !r.AtRest() {
			return "", nil
		}
		found = r.State
	}
	return found, nil
}

// emptyPrompt reports whether the agent in pane waits at an empty prompt, such
// as "❯ ", so no typed or pasted text is lost. Text the agent suggests sits
// after the cursor and does not count. Anything it cannot read as an empty
// prompt, such as a second line or a hidden cursor, keeps the chat running.
func (m Manager) emptyPrompt(ctx context.Context, pane string) (bool, error) {
	s, err := m.Tmux.Screen(ctx, pane)
	prompt := strings.TrimSpace(s.BeforeCursor)
	typed := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	return err == nil && s.Cursor && prompt != "" && len([]rune(prompt)) <= 3 && !strings.ContainsFunc(prompt, typed), err
}

// An open text box in asanamate's reader shows its key hints, and one in
// Hunk its title and hints. Neither program saves the text on exit.
var (
	readerInput = regexp.MustCompile(`(?i)save draft|\bsubmit\b.*\b(editor|cancel)\b|tab/enter\s+mention`)
	hunkInput   = regexp.MustCompile(`(?i)draft note|edit note|\besc cancel\b`)
)

// noInput reports whether pane shows no text box: no visible text cursor and
// none of the box's hints.
func (m Manager) noInput(ctx context.Context, pane string, box *regexp.Regexp) (bool, error) {
	s, err := m.Tmux.Screen(ctx, pane)
	return err == nil && !s.Cursor && !box.MatchString(s.Text), err
}

// Restore starts a suspended pane's command again in the same pane. When it
// cannot, the pane keeps its placeholder, which says why, for another try.
func (m Manager) Restore(ctx context.Context, pane string) error {
	panes, err := m.Tmux.Panes(ctx)
	if err != nil {
		return err
	}
	info := panes[pane]
	if !info.Suspended() {
		return nil
	}
	if err := m.wake(ctx, pane, info); err != nil {
		info.Error = oneLine(err.Error())
		return errors.Join(err, m.Tmux.SetWakeError(ctx, pane, m.placeholder(pane, info), info.Error))
	}
	return nil
}

func (m Manager) wake(ctx context.Context, pane string, info tmux.PaneInfo) error {
	var spec tmux.PaneSpec
	var err error
	switch info.Kind {
	case tmux.KindChat:
		st, err := m.Store.Load()
		if err != nil {
			return err
		}
		t, c := findChat(st, pane)
		if c == nil {
			return errors.New("no open ticket has this chat")
		}
		_, err = m.chats().Resume(ctx, t.ID, c.ID)
		return err
	case tmux.KindReader, tmux.KindDraft:
		spec, err = TicketSpec(m.Cfg, info.Ticket, info.Kind == tmux.KindDraft)
	case tmux.KindHunk:
		if fi, statErr := os.Stat(info.Repo); statErr != nil || !fi.IsDir() {
			err = fmt.Errorf("repo %s is missing", info.Repo)
		}
		spec = HunkSpec(info.Repo, info.Commit)
	default:
		err = fmt.Errorf("unknown kind of pane %q", info.Kind)
	}
	if err != nil {
		return err
	}
	_, err = m.Tmux.Wake(ctx, pane, spec, m.Now())
	return err
}

func (m Manager) chats() chat.Starter {
	return chat.Starter{Cfg: m.Cfg, Store: m.Store, Tmux: m.Tmux, Run: m.Run}
}

// TicketSpec runs the ticket reader, or the comment draft editor.
func TicketSpec(cfg config.Config, id string, draft bool) (tmux.PaneSpec, error) {
	if err := state.ValidID(id); err != nil {
		return tmux.PaneSpec{}, err
	}
	command := cfg.Ticket.Read
	if draft {
		command = cfg.Comment.Review
	}
	argv := cmdrun.Expand(command, cmdrun.Vars{"id": id})
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return tmux.PaneSpec{}, err
	}
	argv[0] = bin
	return tmux.PaneSpec{Argv: argv}, nil
}

// HunkSpec opens Hunk on one commit of repo.
func HunkSpec(repo, sha string) tmux.PaneSpec {
	return tmux.PaneSpec{Dir: repo, Argv: []string{"hunk", "show", sha}}
}

// NewDraft parks a ticket's draft editor already suspended: it has no typed
// text to lose, and opens when its ticket is selected. Given a pane, it takes
// that one over. It returns the pane.
func (m Manager) NewDraft(ctx context.Context, pane, id string) (string, error) {
	info := tmux.PaneInfo{Kind: tmux.KindDraft, Ticket: id, SuspendedAt: m.Now()}
	return m.Tmux.NewSuspended(ctx, pane, info, func(pane string) tmux.PaneSpec { return m.placeholder(pane, info) }, m.Now())
}

// Settle finishes the restores in progress. One whose command died goes back
// to its placeholder with the reason; one that keeps running is an ordinary
// pane again. agents holds each chat pane's live agent state.
func (m Manager) Settle(ctx context.Context, panes map[string]tmux.PaneInfo, agents map[string]string) error {
	var errs []error
	for _, pane := range slices.Sorted(maps.Keys(panes)) {
		info, agent := panes[pane], agents[pane]
		if !info.Restoring() {
			continue
		}
		age := m.Now().Sub(info.RestoringAt)
		switch {
		case info.Dead && info.ExitStatus != 0:
			info.Error = m.lastWords(ctx, pane, info.ExitStatus)
			info.RestoringAt = time.Time{}
			errs = append(errs, m.Tmux.FailedWake(ctx, pane, m.placeholder(pane, info), info.Error))
		case info.Dead, age >= chatProven,
			info.Kind == tmux.KindChat && agent != "" && agent != agentsrc.Unknown,
			info.Kind != tmux.KindChat && age >= proven:
			errs = append(errs, m.Tmux.Awake(ctx, pane, info.Kind))
		}
	}
	return errors.Join(errs...)
}

// lastWords is the end of what a dead command printed.
func (m Manager) lastWords(ctx context.Context, pane string, status int) string {
	why := fmt.Sprintf("exit %d", status)
	out, err := m.Tmux.LastOutput(ctx, pane)
	if err != nil {
		return why
	}
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := oneLine(lines[i])
		if line != "" && !strings.HasPrefix(line, "Pane is dead") {
			return line + " (" + why + ")"
		}
	}
	return why
}

// oneLine makes untrusted text safe to store in an option and to print.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(s))
	return ansi.Truncate(strings.Join(strings.Fields(s), " "), 200, "…")
}

// Text is what a suspended pane shows, such as "claude suspended 3h ago ·
// enter to resume". name is the chat's agent.
func Text(info tmux.PaneInfo, name string, now time.Time) string {
	verb := "reopen"
	switch info.Kind {
	case tmux.KindChat:
		verb = "resume"
	case tmux.KindReader:
		name = "ticket reader"
	case tmux.KindDraft:
		name, verb = "comment draft", "open"
	case tmux.KindHunk:
		name = "Hunk " + info.Commit[:min(7, len(info.Commit))]
	}
	when := "just now"
	if d := now.Sub(info.SuspendedAt); d >= time.Minute {
		when = workflow.Age(d) + " ago"
	}
	if info.Error == "" {
		return fmt.Sprintf("\n  %s suspended %s · enter to %s\n", name, when, verb)
	}
	return fmt.Sprintf("\n  %s suspended %s\n\n  Cannot %s: %s\n\n  enter to try again\n", name, when, verb, info.Error)
}

// Redraw brings a suspended pane's text up to date.
func (m Manager) Redraw(ctx context.Context, pane, text string) error {
	return m.Tmux.Redraw(ctx, pane, tmux.Placeholder(m.Self, pane, text))
}

func (m Manager) placeholder(pane string, info tmux.PaneInfo) tmux.PaneSpec {
	name := "chat"
	if info.Kind == tmux.KindChat {
		if st, err := m.Store.Load(); err == nil {
			if _, c := findChat(st, pane); c != nil {
				name = cmp.Or(c.Provider, c.Kind)
			}
		}
	}
	return tmux.Placeholder(m.Self, pane, Text(info, name, m.Now()))
}
