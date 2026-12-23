// Package chat starts and resumes the agent chats under a ticket.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// launch is the fixed script every agent pane runs: the provider command
// with the prompt file's text as its last argument. Ticket text only ever
// reaches the agent through the file.
const launch = `exec "$@" "$(cat "$ASANAMUX_PROMPT")"`

// Starter starts and resumes chats.
type Starter struct {
	Cfg   config.Config
	Store state.Store
	Tmux  tmux.Client
	Run   cmdrun.Runner
	// ReadyTimeout is how long Send waits for a resumed chat to take input;
	// zero means a minute.
	ReadyTimeout time.Duration
}

// StartRequest describes a new chat. StepPrompt is appended last, for steps
// that start a chat to do their work. A chat also gets the prompt of the
// profile's chat step named after its kind.
type StartRequest struct {
	TicketID, Kind, Provider, Model, Effort, Extra, StepPrompt string
	Handoff, NoContext                                         bool
	RememberModel                                              bool
	Options                                                    map[string]bool
}

func SupportsEffort(provider string) bool {
	return provider == "claude" || provider == "codex"
}

func EffortLevels() []string {
	return []string{"low", "medium", "high"}
}

func agentArgs(c state.Chat) []string {
	var args []string
	if c.Model != "" && (c.Provider == "claude" || c.Provider == "codex") {
		args = []string{"--model", c.Model}
	}
	return append(args, effortArgs(c.Provider, c.Effort)...)
}

func effortArgs(provider, effort string) []string {
	if !SupportsEffort(provider) || !slices.Contains(EffortLevels(), effort) {
		return nil
	}
	if provider == "claude" {
		return []string{"--effort", effort}
	}
	return []string{"-c", fmt.Sprintf("model_reasoning_effort=%q", effort)}
}

// BuildPrompt joins the prompt's parts in order, skipping empty ones.
func BuildPrompt(extra, ticketText, handoff, profilePrompt string, optionPrompts []string, stepPrompts ...string) string {
	if handoff != "" {
		handoff = "Handoff note from an earlier chat:\n\n" + handoff
	}
	parts := append([]string{extra, ticketText, handoff, profilePrompt}, optionPrompts...)
	parts = append(parts, stepPrompts...)
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// chatStepPrompt is the prompt of the profile's chat step whose key is kind.
func chatStepPrompt(p config.Profile, kind string) string {
	for _, st := range p.Steps {
		if st.Type == config.StepChat && st.Key() == kind {
			return st.Prompt
		}
	}
	return ""
}

// HandoffFile is where agents write a ticket's handoff note.
func HandoffFile(st state.Store, id string) (string, error) {
	dir, err := st.TicketDir(id)
	return filepath.Join(dir, "handoff.md"), err
}

// Start opens a new chat pane, parked, and records the chat.
func (s Starter) Start(ctx context.Context, r StartRequest) (state.Chat, error) {
	snap, err := s.Store.Load()
	if err != nil {
		return state.Chat{}, err
	}
	tp := snap.Ticket(r.TicketID)
	if tp == nil {
		return state.Chat{}, fmt.Errorf("no ticket %s", r.TicketID)
	}
	t := *tp
	prov, ok := s.Cfg.Agent.Providers[r.Provider]
	if !ok {
		return state.Chat{}, fmt.Errorf("unknown agent provider %q; add [agent.providers.%s]", r.Provider, r.Provider)
	}
	p, _ := s.Cfg.Profile(t.Profile)
	dir := t.Repo
	if r.Kind == state.KindFix {
		if dir, err = s.worktree(ctx, t); err != nil {
			return state.Chat{}, err
		}
		t.Worktree = dir
	}
	tdir, err := s.Store.TicketDir(t.ID)
	if err != nil {
		return state.Chat{}, err
	}
	handoffPath := filepath.Join(tdir, "handoff.md")
	handoff := ""
	if r.Handoff {
		b, err := os.ReadFile(handoffPath)
		if err != nil {
			return state.Chat{}, fmt.Errorf("read handoff: %w", err)
		}
		handoff = string(b)
	}
	var prompt string
	if r.NoContext {
		r.Options = nil
		prompt = BuildPrompt(r.Extra, "", handoff, "", nil)
	} else {
		var opts []string
		for _, o := range p.Options {
			if r.Options[o.ID] {
				opts = append(opts, o.Prompt)
			}
		}
		prompt = BuildPrompt(r.Extra, s.ticketText(ctx, t), handoff, p.Prompt, opts, chatStepPrompt(p, r.Kind), r.StepPrompt)
	}
	c := state.Chat{ID: randomHex(8), Kind: r.Kind, Provider: r.Provider, Model: r.Model, Effort: r.Effort, Dir: dir, Options: r.Options, Created: time.Now()}
	promptFile := filepath.Join(tdir, "chats", c.ID, "prompt.md")
	if err := os.MkdirAll(filepath.Dir(promptFile), 0o700); err != nil {
		return c, err
	}
	if err := os.WriteFile(promptFile, []byte(prompt), 0o600); err != nil {
		return c, err
	}
	argv := append(cmdrun.Expand(prov.Command, nil), agentArgs(c)...)
	if len(prov.SessionArg) > 0 {
		c.SessionID = uuid4()
		argv = append(argv, cmdrun.Expand(prov.SessionArg, cmdrun.Vars{"session_id": c.SessionID})...)
	}
	env := s.env(t, p)
	env["ASANAMUX_PROMPT"] = promptFile
	script := launch
	if r.NoContext && prompt == "" {
		script = `exec "$@"`
	}
	c.Pane, err = s.Tmux.NewParkedPane(ctx, tmux.PaneSpec{Dir: dir, Env: env, Argv: append([]string{"sh", "-c", script, "sh"}, argv...)})
	if err != nil {
		return c, err
	}
	_, err = s.Store.Update(func(st *state.State) error {
		tk := st.Ticket(t.ID)
		if tk == nil {
			return fmt.Errorf("ticket %s was removed", t.ID)
		}
		if r.Kind == state.KindFix {
			tk.Worktree = dir
		}
		tk.Chats = append(tk.Chats, c)
		st.LastProvider = r.Provider
		if r.Effort != "" {
			st.LastEffort = r.Effort
		}
		if r.RememberModel {
			if st.LastModels == nil {
				st.LastModels = make(map[string]string)
			}
			st.LastModels[r.Provider] = r.Model
		}
		return nil
	})
	return c, err
}

// ResumeCommand uses the Codex picker for older chats without a recorded ID.
// Only omit the positional ID from the standard Codex resume invocation.
func ResumeCommand(c state.Chat, prov config.Provider) []string {
	args := prov.Resume
	if c.SessionID != "" {
		return cmdrun.Expand(args, cmdrun.Vars{"session_id": c.SessionID})
	}
	if n := len(args); c.Provider == "codex" && n >= 3 && filepath.Base(args[n-3]) == "codex" && args[n-2] == "resume" && args[n-1] == "{session_id}" {
		return cmdrun.Expand(args[:n-1], nil)
	}
	return nil
}

// CanResume reports whether c's provider can resume it. Linked chats resume
// through asana-sessions.
func CanResume(c state.Chat, cfg config.Config) bool {
	return c.Linked || len(ResumeCommand(c, cfg.Agent.Providers[c.Provider])) > 0
}

// Resume reopens a stopped chat with its provider's resume command. A
// suspended chat resumes in the pane it already has.
func (s Starter) Resume(ctx context.Context, ticketID, chatID string) (state.Chat, error) {
	return s.resume(ctx, ticketID, chatID, state.Chat{})
}

// ResumeLinked lets asana-sessions verify the link, activity and working directory.
func (s Starter) ResumeLinked(ctx context.Context, ticketID, provider, session string) (state.Chat, error) {
	if session == "" || (provider != "claude" && provider != "codex") {
		return state.Chat{}, errors.New("invalid linked session")
	}
	return s.resume(ctx, ticketID, "", state.Chat{Provider: provider, SessionID: session, Linked: true})
}

func (s Starter) resume(ctx context.Context, ticketID, chatID string, c state.Chat) (state.Chat, error) {
	snap, err := s.Store.Load()
	if err != nil {
		return state.Chat{}, err
	}
	t := snap.Ticket(ticketID)
	if t == nil {
		return state.Chat{}, fmt.Errorf("no ticket %s", ticketID)
	}
	linked := c.Linked
	for _, ch := range t.Chats {
		if (linked && ch.Provider == c.Provider && ch.SessionID == c.SessionID) || (!linked && ch.ID == chatID) {
			c = ch
			break
		}
	}
	create := c.ID == "" && linked
	if create {
		c.ID, c.Kind, c.Dir, c.Created = randomHex(8), state.KindExplore, t.Repo, time.Now()
	}
	dir := c.Dir
	var argv []string
	if linked || c.Linked {
		dir = t.Repo
		argv = []string{"asana-sessions", "open", ticketID, "--provider", c.Provider, "--session", c.SessionID}
	} else {
		argv = ResumeCommand(c, s.Cfg.Agent.Providers[c.Provider])
		if len(argv) == 0 {
			return c, errors.New("this chat cannot be resumed: no session id, or its provider has no resume command")
		}
		argv = append(argv, agentArgs(c)...)
	}
	p, _ := s.Cfg.Profile(t.Profile)
	spec := tmux.PaneSpec{Dir: dir, Env: s.env(*t, p), Argv: argv}
	previous := c.Pane
	if previous != "" {
		panes, err := s.Tmux.Panes(ctx)
		if err != nil {
			return c, err
		}
		if info := panes[previous]; !info.SuspendedAt.IsZero() && !info.Dead {
			return c, s.wake(ctx, *t, c, spec)
		}
	}
	c.Pane, err = s.Tmux.NewParkedPane(ctx, spec)
	if err != nil {
		return c, err
	}
	_, err = s.Store.Update(func(st *state.State) error {
		tk := st.Ticket(ticketID)
		if tk == nil || tk.Archived {
			return fmt.Errorf("ticket %s is no longer open", ticketID)
		}
		for i, ch := range tk.Chats {
			if ch.ID == c.ID && ch.Pane == previous {
				tk.Chats[i].Pane = c.Pane
				return nil
			}
			if ch.Provider == c.Provider && ch.SessionID == c.SessionID && create {
				return errors.New("session already tracked")
			}
		}
		if !create {
			return errors.New("chat changed while resuming")
		}
		tk.Chats = append(tk.Chats, c)
		return nil
	})
	if err != nil {
		_ = s.Tmux.Kill(ctx, c.Pane)
	}
	return c, err
}

func (s Starter) env(t state.Ticket, p config.Profile) map[string]string {
	handoff, _ := HandoffFile(s.Store, t.ID)
	env := map[string]string{"ASANA_SESSIONS_TASK": t.ID, "ASANAMUX_TICKET_ID": t.ID, "ASANAMUX_BRANCH": t.Branch, "ASANAMUX_WORKTREE": t.Worktree, "ASANAMUX_HANDOFF_FILE": handoff}
	vars := cmdrun.Vars{"id": t.ID, "branch": t.Branch}
	for k, v := range p.Env {
		env[k] = cmdrun.Expand([]string{v}, vars)[0]
	}
	return env
}

// worktree returns the ticket worktree, creating it with workspace.create.
func (s Starter) worktree(ctx context.Context, t state.Ticket) (string, error) {
	if t.Worktree != "" {
		if fi, err := os.Stat(t.Worktree); err == nil && fi.IsDir() {
			return t.Worktree, nil
		}
	}
	if t.Branch == "" {
		return "", errors.New("a fix chat needs the ticket's branch; add the ticket again with --branch")
	}
	if len(s.Cfg.Workspace.Create) == 0 {
		return "", errors.New("workspace.create is not configured")
	}
	r, err := s.Run.Run(ctx, cmdrun.Cmd{
		Argv: cmdrun.Expand(s.Cfg.Workspace.Create, cmdrun.Vars{"id": t.ID, "branch": t.Branch, "repo": t.Repo}),
		Dir:  t.Repo,
		Env:  []string{"ASANAMUX_REPO=" + t.Repo, "ASANAMUX_BRANCH=" + t.Branch},
	})
	if err != nil {
		return "", fmt.Errorf("workspace.create: %w", err)
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("workspace.create: exit %d: %s", r.ExitCode, strings.TrimSpace(r.Stderr))
	}
	lines := strings.Split(strings.TrimSpace(r.Stdout), "\n")
	path := strings.TrimSpace(lines[len(lines)-1])
	if fi, err := os.Stat(path); !filepath.IsAbs(path) || err != nil || !fi.IsDir() {
		return "", fmt.Errorf("workspace.create printed %q; want the worktree's absolute path as the last line", path)
	}
	return path, nil
}

// ticketText runs ticket.show, falling back to the text saved by add.
func (s Starter) ticketText(ctx context.Context, t state.Ticket) string {
	saved := ""
	if t.ContextFile != "" {
		b, _ := os.ReadFile(t.ContextFile)
		saved = string(b)
	}
	if len(s.Cfg.Ticket.Show) == 0 {
		return saved
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := s.Run.Run(sctx, cmdrun.Cmd{Argv: cmdrun.Expand(s.Cfg.Ticket.Show, cmdrun.Vars{"id": t.ID}), Dir: t.Repo})
	if err == nil && r.ExitCode == 0 && strings.TrimSpace(r.Stdout) != "" {
		return r.Stdout
	}
	why := ""
	if err != nil {
		why = err.Error()
	} else {
		why = strings.TrimSpace(r.Stderr)
	}
	return fmt.Sprintf("(Could not refresh the ticket: %s. Using the text saved when it was added.)\n\n%s", why, saved)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func uuid4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
