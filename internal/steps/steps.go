// Package steps runs a profile's agent, command, draft, and merge request
// steps, and checks running ones for completion.
package steps

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// Runner starts and checks steps.
type Runner struct {
	Cfg   config.Config
	Store state.Store
	Tmux  tmux.Client
	Run   cmdrun.Runner
	Git   gitfacts.Git
	Chats chat.Starter
	PRs   []prs.PR
}

// StepEnv is the environment every step command gets.
func StepEnv(t state.Ticket, repos []gitfacts.Repo, labels []string, extra map[string]string) []string {
	paths := make([]string, len(repos))
	for i, r := range repos {
		paths[i] = r.Path
	}
	env := []string{"ASANAMUX_TICKET_ID=" + t.ID, "ASANAMUX_BRANCH=" + t.Branch, "ASANAMUX_WORKTREE=" + t.Worktree,
		"ASANAMUX_REPOS=" + strings.Join(paths, "\n"), "ASANAMUX_LABELS=" + strings.Join(labels, ", ")}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		env = append(env, k+"="+extra[k])
	}
	return env
}

// expandText fills a prompt's placeholders.
func expandText(text string, t state.Ticket, labels []string) string {
	return cmdrun.Expand([]string{text}, cmdrun.Vars{"id": t.ID, "branch": t.Branch, "labels": strings.Join(labels, ", ")})[0]
}

// ticket loads a ticket with its profile, touched repos, and labels.
type ticket struct {
	t      state.Ticket
	p      config.Profile
	repos  []gitfacts.Repo
	labels []string
}

func (r Runner) load(ctx context.Context, id string) (ticket, error) {
	s, err := r.Store.Load()
	if err != nil {
		return ticket{}, err
	}
	t := s.Ticket(id)
	if t == nil {
		return ticket{}, fmt.Errorf("no ticket %s", id)
	}
	p, ok := r.Cfg.Profile(t.Profile)
	if !ok {
		return ticket{}, fmt.Errorf("ticket %s uses profile %q, which the config no longer has", id, t.Profile)
	}
	tk := ticket{t: *t, p: p}
	if t.Worktree != "" && t.Branch != "" {
		if tk.repos, err = r.Git.Touched(ctx, t.Worktree, t.Branch, p.Base, p.Repos); err != nil {
			return tk, err
		}
	}
	tk.labels = workflow.Labels(p, tk.repos)
	return tk, nil
}

func (r Runner) draftFile(id string) (string, error) {
	dir, err := r.Store.TicketDir(id)
	return filepath.Join(dir, "draft.md"), err
}

func (r Runner) setStep(id, key string, s state.StepState, also func(*state.Ticket)) error {
	_, err := r.Store.Update(func(st *state.State) error {
		t := st.Ticket(id)
		if t == nil {
			return nil
		}
		if t.Steps == nil {
			t.Steps = map[string]state.StepState{}
		}
		t.Steps[key] = s
		if also != nil {
			also(t)
		}
		return nil
	})
	return err
}

// Start runs one available (or failed) step and returns the pane to show,
// if any. target is the merge request target for mr steps.
func (r Runner) Start(ctx context.Context, ticketID, stepKey, target string) (string, error) {
	return r.startSelected(ctx, ticketID, stepKey, target, false)
}

// Repeat runs only an explicitly confirmed, still-completed step.
func (r Runner) Repeat(ctx context.Context, ticketID, stepKey, target string) (string, error) {
	return r.startSelected(ctx, ticketID, stepKey, target, true)
}

func (r Runner) startSelected(ctx context.Context, ticketID, stepKey, target string, repeat bool) (string, error) {
	tk, err := r.load(ctx, ticketID)
	if err != nil {
		return "", err
	}
	v := workflow.Evaluate(tk.p, tk.t, workflow.Facts{Repos: tk.repos})
	i := slices.IndexFunc(v.Steps, func(s workflow.StepView) bool { return s.Key == stepKey })
	if i < 0 {
		return "", fmt.Errorf("no step %q", stepKey)
	}
	sv := v.Steps[i]
	if sv.Blocked != "" {
		return "", errors.New(sv.Blocked)
	}
	if repeat {
		if sv.Type == config.StepMR {
			if !tk.t.Steps[stepKey].Closed || len(tk.repos) == 0 {
				return "", errors.New("no closed merge request with new work to publish")
			}
		} else if !sv.CanRepeat {
			return "", fmt.Errorf("%s is no longer repeatable", stepKey)
		}
		if sv.Type == config.StepDraft && tk.t.Draft {
			return "", errors.New("finish or dismiss the existing draft first")
		}
	} else if sv.Status != workflow.Available && sv.Status != workflow.Failed {
		return "", fmt.Errorf("%s is %s", stepKey, sv.Status)
	}
	if _, err := r.Store.Update(func(s *state.State) error {
		if t := s.Ticket(ticketID); t != nil {
			t.AcknowledgeReply(tk.t.Feedback)
		}
		return nil
	}); err != nil {
		return "", err
	}
	return r.start(ctx, tk, tk.p.Steps[i], target)
}

func (r Runner) start(ctx context.Context, tk ticket, s config.Step, target string) (string, error) {
	running := state.StepState{Status: state.StatusRunning, Started: time.Now()}
	switch s.Type {
	case config.StepCheck:
		return "", r.runCheck(ctx, tk, s, running)
	case config.StepAgent:
		running.Tips = gitfacts.Tips(tk.repos)
		pane, err := r.sendToChat(ctx, tk, expandText(s.Prompt, tk.t, tk.labels))
		if err != nil {
			return "", err
		}
		return pane, r.setStep(tk.t.ID, s.Key(), running, nil)
	case config.StepDraft:
		running.Tips = gitfacts.Tips(tk.repos)
		file, err := r.draftFile(tk.t.ID)
		if err != nil {
			return "", err
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		prompt := expandText(s.Prompt, tk.t, tk.labels)
		if tk.t.Steps[s.Key()].Status == state.StatusDone {
			prompt += "\n\nWrite a follow-up focused on what changed since the previous ticket comment."
		}
		prompt += "\n\nSave the comment as Markdown to " + file + " and do not post it anywhere."
		pane, err := r.sendToChat(ctx, tk, prompt)
		if err != nil {
			return "", err
		}
		return pane, r.setStep(tk.t.ID, s.Key(), running, nil)
	case config.StepCommand:
		dir := tk.t.Worktree
		if dir == "" {
			dir = tk.t.Repo
		}
		env := map[string]string{}
		for _, kv := range StepEnv(tk.t, tk.repos, tk.labels, nil) {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		vars := cmdrun.Vars{"id": tk.t.ID, "branch": tk.t.Branch, "repo": tk.t.Repo, "path": dir}
		pane, err := r.Tmux.NewParkedPane(ctx, tmux.PaneSpec{Dir: dir, Env: env, Argv: cmdrun.Expand(s.Run, vars)})
		if err != nil {
			return "", err
		}
		running.Pane = pane
		return pane, r.setStep(tk.t.ID, s.Key(), running, nil)
	case config.StepMR:
		return "", r.mr(ctx, tk, s, target)
	}
	return "", fmt.Errorf("%s steps are marked done by hand", s.Type)
}

// sendToChat sends a prompt to the newest live fix chat and presses Enter,
// resuming the chat first when it is suspended; with none, it starts a fix
// chat with the prompt.
func (r Runner) sendToChat(ctx context.Context, tk ticket, prompt string) (string, error) {
	panes, err := r.Tmux.Panes(ctx)
	if err != nil {
		return "", err
	}
	for i := len(tk.t.Chats) - 1; i >= 0; i-- {
		c := tk.t.Chats[i]
		if info, ok := panes[c.Pane]; c.Kind == state.KindFix && ok && !info.Dead {
			return c.Pane, r.Chats.Send(ctx, tk.t.ID, c, prompt, true)
		}
	}
	s, _ := r.Store.Load()
	provider := s.LastProvider
	if _, ok := r.Cfg.Agent.Providers[provider]; !ok {
		names := make([]string, 0, len(r.Cfg.Agent.Providers))
		for n := range r.Cfg.Agent.Providers {
			names = append(names, n)
		}
		slices.Sort(names)
		if len(names) == 0 {
			return "", errors.New("no running fix chat, and no agent provider configured to start one")
		}
		provider = names[0]
	}
	c, err := r.Chats.Start(ctx, chat.StartRequest{TicketID: tk.t.ID, Kind: state.KindFix, Provider: provider, StepPrompt: prompt})
	return c.Pane, err
}

// Poll finishes running steps whose work is done and starts auto steps.
// It reports a newly saved draft once, after recording the completed step.
func (r Runner) Poll(ctx context.Context, ticketID string, panes map[string]tmux.PaneInfo, repos []gitfacts.Repo, slow bool) (bool, error) {
	s, err := r.Store.Load()
	if err != nil {
		return false, err
	}
	t := s.Ticket(ticketID)
	if t == nil || t.Archived {
		return false, nil
	}
	p, ok := r.Cfg.Profile(t.Profile)
	if !ok {
		return false, nil
	}
	labels := workflow.Labels(p, repos)
	var errs []error
	saved := false
	for _, step := range p.Steps {
		cur := t.Steps[step.Key()]
		if step.Type == config.StepMR || step.Type == config.StepCheck {
			// Older versions stopped automatic checks on the first error.
			resume := step.Type == config.StepCheck && step.Auto && cur.Status == state.StatusFailed
			if slow && (cur.Status == state.StatusRunning || cur.Closed || resume) {
				tk := ticket{t: *t, p: p, repos: repos, labels: labels}
				errs = append(errs, r.runCheck(ctx, tk, step, cur))
			}
			continue
		}
		if cur.Status != state.StatusRunning {
			continue
		}
		next, also, err := r.check(ctx, *t, step, cur, panes, repos, labels, slow)
		errs = append(errs, err)
		if next.Status != cur.Status || next.Detail != cur.Detail {
			storeErr := r.setStep(t.ID, step.Key(), next, also)
			errs = append(errs, storeErr)
			if storeErr == nil && step.Type == config.StepDraft && next.Status == state.StatusDone {
				saved = true
			}
		}
	}
	if s, err = r.Store.Load(); err == nil {
		if t = s.Ticket(ticketID); t != nil {
			v := workflow.Evaluate(p, *t, workflow.Facts{Repos: repos})
			for i, step := range p.Steps {
				if t.Feedback == nil && step.Auto && v.Steps[i].Status == workflow.Available {
					target := ""
					if len(step.Targets) > 0 {
						target = step.Targets[0]
					}
					_, err := r.start(ctx, ticket{t: *t, p: p, repos: repos, labels: labels}, step, target)
					errs = append(errs, err)
				}
			}
		}
	}
	return saved, errors.Join(errs...)
}

func (r Runner) check(ctx context.Context, t state.Ticket, s config.Step, cur state.StepState, panes map[string]tmux.PaneInfo,
	repos []gitfacts.Repo, labels []string, slow bool) (state.StepState, func(*state.Ticket), error) {
	done := state.StepState{Status: state.StatusDone, Tips: cur.Tips}
	switch s.Type {
	case config.StepAgent:
		if !slow {
			return cur, nil, nil
		}
		res, err := r.checkCommand(ctx, t, s, repos, labels)
		if err == nil && res.ExitCode == 0 {
			return done, nil, nil
		}
		return cur, nil, nil
	case config.StepCommand:
		info, ok := panes[cur.Pane]
		switch {
		case !ok:
			return state.StepState{Status: state.StatusFailed, Detail: "pane closed before it finished"}, nil, nil
		case !info.Dead:
			return cur, nil, nil
		case info.ExitStatus == 0:
			return done, nil, nil
		}
		return state.StepState{Status: state.StatusFailed, Detail: fmt.Sprintf("exit %d", info.ExitStatus), Pane: cur.Pane}, nil, nil
	case config.StepDraft:
		file, err := r.draftFile(t.ID)
		if err != nil {
			return cur, nil, err
		}
		b, err := os.ReadFile(file)
		if err != nil || len(bytes.TrimSpace(b)) == 0 {
			return cur, nil, nil
		}
		res, err := r.Run.Run(ctx, cmdrun.Cmd{Argv: cmdrun.Expand(r.Cfg.Comment.Draft, cmdrun.Vars{"id": t.ID}), Dir: t.Repo, Stdin: bytes.NewReader(b)})
		if err == nil && res.ExitCode != 0 {
			err = errors.New(strings.SplitN(strings.TrimSpace(res.Stderr), "\n", 2)[0])
		}
		if err != nil {
			return state.StepState{Status: state.StatusFailed, Detail: err.Error()}, nil, nil
		}
		_ = os.Remove(file)
		return done, func(t *state.Ticket) { t.Draft = true }, nil
	}
	return cur, nil, nil
}

// Git errors can echo remote credentials. Keep terminal escapes out of
// saved output and retain the tail where Git prints its final diagnosis.
var remoteCredentials = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)

func mrText(raw string) string {
	text := strings.Map(func(r rune) rune {
		switch r {
		case '\r':
			return '\n'
		case '\t':
			return ' '
		}
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(raw))
	text = remoteCredentials.ReplaceAllString(strings.TrimSpace(text), "${1}[redacted]@")
	const limit = 8192
	if len(text) > limit {
		text = "… earlier output omitted …\n" + strings.ToValidUTF8(text[len(text)-limit:], "")
	}
	return text
}

// mr opens a merge request from the ticket branch to target in every
// touched repo. Repos that already have one are skipped, so a retry only
// creates the missing ones.
func (r Runner) mr(ctx context.Context, tk ticket, s config.Step, target string) error {
	if !slices.Contains(s.Targets, target) {
		return fmt.Errorf("%q is not one of this step's targets (%s)", target, strings.Join(s.Targets, ", "))
	}
	links := map[string]string{}
	previous := tk.t.Steps[s.Key()]
	if !previous.Closed {
		for k, v := range previous.Links {
			links[k] = v
		}
	}
	var failures, reports []string
	for _, repo := range tk.repos {
		if links[repo.Rel] != "" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		create := cmdrun.Cmd{
			Argv: cmdrun.Expand(s.Create, cmdrun.Vars{"id": tk.t.ID, "branch": tk.t.Branch, "target": target, "repo": repo.Path}),
			Dir:  repo.Path,
			Env:  StepEnv(tk.t, tk.repos, tk.labels, map[string]string{"ASANAMUX_TARGET": target}),
		}
		res, err := r.Run.Run(cctx, create)
		if err == nil && res.ExitCode != 0 && rejectedPush(res, tk.t.Branch) {
			if cause := r.syncMRBranch(cctx, repo.Path, tk.t.Branch); cause != nil {
				err = fmt.Errorf("Automatic recovery stopped: %w", cause)
			} else {
				res, err = r.Run.Run(cctx, create)
				res.Stderr += "\nAutomatic recovery integrated the remote branch and retried MR creation once."
			}
		}
		cancel()
		lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
		link := strings.TrimSpace(lines[len(lines)-1])
		if err != nil || res.ExitCode != 0 || link == "" {
			reason := "create returned no merge request URL"
			if err != nil {
				reason = mrText(err.Error())
			} else if res.ExitCode != 0 {
				reason = fmt.Sprintf("exit %d", res.ExitCode)
			}
			report := repo.Rel + " · " + reason
			stdout, stderr := mrText(res.Stdout), mrText(res.Stderr)
			if stdout != "" {
				report += "\nstdout:\n" + stdout
			}
			if stderr != "" {
				report += "\nstderr:\n" + stderr
			}
			// Git prints the destination before the rejection.
			summary, _, _ := strings.Cut(reason, "\n")
			if res.ExitCode != 0 && err == nil {
				for line := range strings.SplitSeq(cmp.Or(stderr, stdout), "\n") {
					line = strings.TrimSpace(line)
					if line != "" && !strings.HasPrefix(line, "To ") {
						summary = line
						break
					}
				}
			}
			failures = append(failures, repo.Rel+": "+ansi.Truncate(summary, 120, "…"))
			reports = append(reports, report)
			continue
		}
		links[repo.Rel] = link
	}
	next := state.StepState{Status: state.StatusRunning, Started: time.Now(), Links: links}
	if len(failures) > 0 {
		next.Status, next.Detail = state.StatusFailed, strings.Join(failures, "; ")
		next.MRTarget, next.MROutput = target, strings.Join(reports, "\n\n")
	}
	if err := r.setStep(tk.t.ID, s.Key(), next, func(t *state.Ticket) {
		if previous.Closed {
			resetChecks(t, tk.p, s.Key())
		}
	}); err != nil {
		return err
	}
	if len(failures) > 0 {
		return errors.New(next.Detail)
	}
	return nil
}

// checkCommand runs a configured probe without opening a pane or starting a chat.
func (r Runner) checkCommand(ctx context.Context, t state.Ticket, s config.Step, repos []gitfacts.Repo, labels []string) (cmdrun.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	dir := t.Worktree
	if dir == "" {
		dir = t.Repo
	}
	vars := cmdrun.Vars{"id": t.ID, "branch": t.Branch, "repo": t.Repo, "path": dir}
	return r.Run.Run(ctx, cmdrun.Cmd{Argv: cmdrun.Expand(s.Check, vars), Dir: dir, Env: StepEnv(t, repos, labels, nil)})
}

// runCheck saves the result only while the step and its prerequisite still
// match the snapshot. A slow command must not undo a manual change.
func (r Runner) runCheck(ctx context.Context, tk ticket, step config.Step, next state.StepState) error {
	t, key := tk.t, step.Key()
	before := t.Steps[key]
	if step.Type == config.StepMR {
		next.Closed = prs.AllClosed(r.PRs, t.ID, next.Links, next.Closed)
		next.Status = state.StatusRunning
		if next.Closed {
			next.Status = state.StatusDone
		}
	} else {
		repos := gitfacts.WithLinked(tk.repos, t.Worktree, t.Steps[step.After].Links)
		res, err := r.checkCommand(ctx, t, step, repos, workflow.Labels(tk.p, repos))
		next.Status, next.Detail = state.StatusRunning, ""
		switch {
		case err != nil:
			next.Detail = err.Error()
		case res.ExitCode == 0:
			next.Status = state.StatusDone
		case res.ExitCode != 1:
			line, _, _ := strings.Cut(strings.TrimSpace(res.Stderr), "\n")
			next.Detail = strings.TrimSpace(line)
			if next.Detail == "" {
				next.Detail = fmt.Sprintf("exit %d", res.ExitCode)
			}
		}
		if next.Detail != "" && !step.Auto {
			next.Status = state.StatusFailed
		}
	}
	if reflect.DeepEqual(before, next) {
		return nil
	}
	_, err := r.Store.Update(func(st *state.State) error {
		current := st.Ticket(t.ID)
		if current == nil || current.Archived || current.Branch != t.Branch || current.Worktree != t.Worktree ||
			!reflect.DeepEqual(current.Steps[key], before) || !reflect.DeepEqual(current.Steps[step.After], t.Steps[step.After]) {
			return nil
		}
		if current.Steps == nil {
			current.Steps = map[string]state.StepState{}
		}
		current.Steps[key] = next
		if before.Closed && !next.Closed {
			resetChecks(current, tk.p, key)
		}
		return nil
	})
	return err
}

func resetChecks(t *state.Ticket, p config.Profile, key string) {
	for _, dependent := range p.Steps {
		if dependent.Type == config.StepCheck && dependent.After == key {
			delete(t.Steps, dependent.Key())
		}
	}
}
