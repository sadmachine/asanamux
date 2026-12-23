package ui

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// summaryRefresh is how often a summary reads its ticket again.
const summaryRefresh = 5 * time.Second

// Summary is the work pane's card for one ticket, or, with no ticket, a
// welcome with a setup check. It reads facts as the sidebar does, through
// a Model of its own.
type Summary struct {
	m             *Model
	id            string
	width, height int
	checks        []setupCheck
}

// setupCheck is one line of the welcome's setup check.
type setupCheck struct {
	name, value string
	ok          bool
}

type summaryTickMsg struct{}

type checksMsg []setupCheck

// NewSummary returns the summary of ticket id, or the welcome when id is "".
func NewSummary(d Deps, id string) *Summary {
	return &Summary{m: New(d), id: id, width: 100, height: 40}
}

// Init reads the ticket, or runs the setup check.
func (s *Summary) Init() tea.Cmd {
	if s.id == "" {
		d := s.m.deps
		return func() tea.Msg { return checksMsg(d.setupChecks(context.Background())) }
	}
	return tea.Batch(s.read(), tea.RequestWindowSize)
}

func (s *Summary) read() tea.Cmd {
	d, id := s.m.deps, s.id
	return func() tea.Msg { return d.ticketSnapshot(context.Background(), id) }
}

// Update takes in reads and resizes; the summary takes no keys.
func (s *Summary) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case checksMsg:
		s.checks = msg
	case snapshotMsg:
		s.m.apply(msg)
		return s, tea.Tick(summaryRefresh, func(time.Time) tea.Msg { return summaryTickMsg{} })
	case summaryTickMsg:
		// Ask for the size too: a pane swapped into view right as the
		// program starts can miss the resize.
		return s, tea.Batch(s.read(), tea.RequestWindowSize)
	}
	return s, nil
}

// View draws the card, padded from the pane's edges.
func (s *Summary) View() tea.View {
	w := max(20, s.width-4)
	body := s.welcome(w)
	if s.id != "" {
		body = s.ticketView(w)
	}
	v := tea.NewView(lipgloss.NewStyle().Padding(1, 2, 0, 2).MaxHeight(s.height).Render(body))
	v.AltScreen = true
	return v
}

func (s *Summary) ticketView(w int) string {
	m := s.m
	t := m.ticket(s.id)
	if t == nil {
		return muted.Render("Reading ticket " + s.id + "…")
	}
	v := m.views[t.ID]
	parts := []string{bold.Render(t.Title), s.chips(t, v), "", s.stepper(t, v, w), "", s.next(t, w), ""}
	left := []string{s.reposCard(t), s.commitsCard(t), s.handoffCard(t)}
	right := []string{s.chatsCard(t), s.mergeCard(t), s.ticketCard(t)}
	var cards string
	if w >= 100 {
		lw := w * 3 / 5
		col := func(cs []string, cw int) string {
			var out []string
			for _, c := range cs {
				if c != "" {
					out = append(out, s.card(c, cw))
				}
			}
			return strings.Join(out, "\n")
		}
		cards = lipgloss.JoinHorizontal(lipgloss.Top, col(left, lw-2), "  ", col(right, w-lw))
	} else {
		var out []string
		for _, c := range append(left, right...) {
			if c != "" {
				out = append(out, s.card(c, w))
			}
		}
		cards = strings.Join(out, "\n")
	}
	return strings.Join(append(parts, cards), "\n")
}

// card is a card's "title\nbody" drawn in a box width cells wide.
func (s *Summary) card(c string, width int) string {
	title, body, _ := strings.Cut(c, "\n")
	return box(s.m.sym, bold.Render(title), body, max(10, width-4), "8")
}

// chips lines up the ticket's repo, branch, change, profile, and link.
func (s *Summary) chips(t *state.Ticket, v workflow.View) string {
	var out []string
	if t.Repo != "" {
		out = append(out, muted.Render(filepath.Base(t.Repo)))
	}
	if t.Branch != "" {
		out = append(out, muted.Render(t.Branch))
	}
	if len(v.Labels) > 0 {
		out = append(out, viewing.Render(strings.Join(v.Labels, " + ")))
	}
	out = append(out, muted.Render(s.m.deps.profile(*t).Name+" profile"))
	if t.URL != "" {
		out = append(out, accent.UnsetBold().Render(t.URL))
	}
	return strings.Join(out, "   ")
}

// stepper draws the steps left to right, joined by lines that turn green
// once the step before is done; too narrow, it lists them.
func (s *Summary) stepper(t *state.Ticket, v workflow.View, w int) string {
	m := s.m
	var steps []workflow.StepView
	for _, sv := range v.Steps {
		if !sv.Hidden {
			steps = append(steps, sv)
		}
	}
	var blocks, rows []string
	for i, sv := range steps {
		glyph, name, _ := m.stepLook(t, sv)
		sub := s.stepNote(t, sv)
		block := lipgloss.NewStyle().Width(max(lipgloss.Width(name), lipgloss.Width(sub)) + 2).Align(lipgloss.Center).
			Render(glyph + "\n" + name + "\n" + muted.Render(sub))
		if i > 0 {
			line := border
			if steps[i-1].Status == workflow.Done || steps[i-1].Status == workflow.Skipped {
				line = okStyle
			}
			blocks = append(blocks, line.Render(strings.Repeat(m.sym.rule, 4)))
		}
		blocks = append(blocks, block)
		rows = append(rows, glyph+" "+name+"  "+muted.Render(sub))
	}
	joined := lipgloss.JoinHorizontal(lipgloss.Top, blocks...)
	if lipgloss.Width(joined) > w {
		return strings.Join(rows, "\n")
	}
	return joined
}

// stepNote is the line under a step in the stepper.
func (s *Summary) stepNote(t *state.Ticket, sv workflow.StepView) string {
	m := s.m
	switch {
	case sv.Blocked != "":
		return sv.Blocked
	case sv.Status == workflow.Running:
		if at := t.Steps[sv.Key].Started; !at.IsZero() {
			return "running · " + Age(m.deps.Now().Sub(at))
		}
		return "running"
	case sv.Type == config.StepMR && sv.Status == workflow.Failed:
		return m.keys("show") + " details"
	case sv.FollowUp:
		return "optional follow-up"
	case sv.CanRepeat:
		return "done · " + m.keys("next") + " repeat"
	case sv.Detail != "":
		return sv.Detail
	case sv.Type == config.StepReview && sv.Status != workflow.Pending:
		done, total := m.reviewed(t)
		return fmt.Sprintf("%d of %s", done, workflow.Count(total, "commit"))
	case sv.Type == config.StepChat:
		n := 0
		for _, c := range t.Chats {
			if c.Kind == sv.Key {
				n++
			}
		}
		return string(sv.Status) + " · " + workflow.Count(n, "chat")
	}
	return string(sv.Status) + " · " + sv.Type
}

// next is the callout naming what moves the ticket on, and the sidebar key
// that does it.
func (s *Summary) next(t *state.Ticket, w int) string {
	m := s.m
	a := m.attention(t)
	text := a.text
	if m.views[t.ID].Group == workflow.DoneGroup {
		text = okStyle.Render("Every step is done.") + muted.Render(" Archive it once it merges.")
		a.action = "archive"
	}
	labels := map[string]string{"show": "open the chat", "next": "run the step", "review": "open in Hunk",
		"chat": "new chat", "ticket": "open the ticket", "archive": "archive", "feedback": "cancel feedback wait", "acknowledge": "acknowledge reply"}
	var hints []string
	actions := []string{a.action, "chat", "ticket"}
	if t.Feedback != nil && t.Feedback.Reply != "" {
		actions = append(actions, "acknowledge")
	}
	for i, action := range actions {
		if k := m.firstKey(action); k != "" && !slices.Contains(actions[:i], action) {
			hints = append(hints, keyHints(m.sym, k, labels[action]))
		}
	}
	right := strings.Join(hints, "   ") + muted.Render("  in the sidebar")
	left := accent.Render(m.sym.ready+" Next") + "  " + cmp.Or(text, muted.Render("nothing waits on you"))
	gap := w - 3 - lipgloss.Width(left) - lipgloss.Width(right)
	line := left + strings.Repeat(" ", max(2, gap)) + right
	if gap < 2 {
		line = left + "\n" + right
	}
	return lipgloss.NewStyle().Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(lipgloss.Color("4")).PaddingLeft(1).Width(w).Render(line)
}

func (s *Summary) reposCard(t *state.Ticket) string {
	m := s.m
	repos := m.repos[t.ID]
	dirty := ""
	if m.dirty[t.ID] {
		dirty = "\n" + warn.Render("uncommitted changes")
	}
	if len(repos) == 0 {
		if dirty != "" {
			return "Repos" + dirty
		}
		return ""
	}
	nameW := 4
	for _, r := range repos {
		nameW = max(nameW, lipgloss.Width(r.Rel))
	}
	b := strings.Builder{}
	fmt.Fprintf(&b, "Repos %s\n", muted.Render(fmt.Sprint(len(repos))))
	b.WriteString(muted.Render(fmt.Sprintf("%-*s  %-7s  %-8s  %s", nameW, "repo", "commits", "unpushed", "change")))
	for _, r := range repos {
		unpushed := fmt.Sprintf("%-8d", len(r.Unpushed))
		if len(r.Unpushed) > 0 {
			unpushed = warn.Render(unpushed)
		}
		fmt.Fprintf(&b, "\n%-*s  %-7d  %s  %s", nameW, r.Rel, len(r.Commits), unpushed, viewing.Render(m.repoLabel(t, r.Rel)))
	}
	return b.String() + dirty
}

func (s *Summary) commitsCard(t *state.Ticket) string {
	m := s.m
	done, total := m.reviewed(t)
	if total == 0 {
		return ""
	}
	b := strings.Builder{}
	fmt.Fprintf(&b, "Commits %s %s", m.bar(done, total), muted.Render(fmt.Sprintf("%d/%d reviewed", done, total)))
	next := m.nextCommit(t)
	for _, r := range m.repos[t.ID] {
		for _, c := range r.Commits {
			sha := viewing.Render(c.SHA[:min(7, len(c.SHA))])
			label := muted.Render(" · " + repoName(t, r.Rel))
			switch {
			case slices.Contains(t.Reviewed, c.SHA):
				fmt.Fprintf(&b, "\n%s %s %s%s", okStyle.Render(m.sym.done), sha, struck.Render(c.Subject), label)
			case c.SHA == next:
				fmt.Fprintf(&b, "\n%s %s %s%s", warn.Render(m.sym.next), sha, c.Subject, label)
			default:
				fmt.Fprintf(&b, "\n%s %s %s%s", muted.Render(m.sym.open), sha, c.Subject, label)
			}
		}
	}
	return b.String()
}

func (s *Summary) handoffCard(t *state.Ticket) string {
	f, err := chat.HandoffFile(s.m.deps.Store, t.ID)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(f)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 8 {
		lines = append(lines[:8], "…")
	}
	return "Handoff note\n" + muted.Render(strings.Join(lines, "\n"))
}

func (s *Summary) chatsCard(t *state.Ticket) string {
	m := s.m
	if len(t.Chats) == 0 {
		return "Chats\n" + muted.Render("None yet. Start one with "+cmp.Or(m.firstKey("chat"), "c")+" in the sidebar.")
	}
	b := strings.Builder{}
	b.WriteString("Chats")
	home, _ := os.UserHomeDir()
	for _, c := range t.Chats {
		marker, word, style := m.chatStatus(c)
		when := ""
		if !c.Created.IsZero() {
			when = " · " + Age(m.deps.Now().Sub(c.Created))
		}
		fmt.Fprintf(&b, "\n%s %s %s%s", style(marker), bold.Render(chatName(c)), style(word), muted.Render(" · "+c.Kind+when))
		if c.Dir != "" {
			dir := c.Dir
			if home != "" && strings.HasPrefix(dir, home) {
				dir = "~" + strings.TrimPrefix(dir, home)
			}
			if len(dir) > 40 {
				dir = "…/" + filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
			}
			b.WriteString("\n  " + muted.Render(dir))
		}
	}
	return b.String()
}

func (s *Summary) mergeCard(t *state.Ticket) string {
	m := s.m
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(t.Steps)) {
		step := t.Steps[key]
		if sv, _, ok := m.stepView(t.ID, key); ok && sv.Type == config.StepMR && sv.Status == workflow.Failed {
			lines = append(lines, errStyle.Render("Select "+key+" and press "+m.keys("show")+" for failure details."), step.Detail)
		}
		links := step.Links
		for _, rel := range slices.Sorted(maps.Keys(links)) {
			lines = append(lines, viewing.Render(cmp.Or(m.repoLabel(t, rel), rel))+" "+accent.UnsetBold().Render(links[rel]))
		}
	}
	if len(lines) == 0 {
		return "Merge requests\n" + muted.Render("None yet. They open after review and push.")
	}
	return "Merge requests\n" + strings.Join(lines, "\n")
}

func (s *Summary) ticketCard(t *state.Ticket) string {
	m := s.m
	kv := func(k, v string) string { return muted.Render(fmt.Sprintf("%-9s", k)) + v }
	lines := []string{"Ticket"}
	if !t.Added.IsZero() {
		lines = append(lines, kv("Added", t.Added.Local().Format("Jan 2")+muted.Render(" · "+Age(m.deps.Now().Sub(t.Added))+" ago")))
	}
	if t.ContextFile != "" {
		lines = append(lines, kv("Context", filepath.Base(t.ContextFile)))
	}
	draft := muted.Render("none")
	if t.Draft {
		draft = viewing.Render("waiting for review")
	}
	lines = append(lines, kv("Draft", draft), kv("ID", t.ID))
	return strings.Join(lines, "\n")
}

// welcome greets a session with no ticket on screen.
func (s *Summary) welcome(w int) string {
	m := s.m
	b := strings.Builder{}
	b.WriteString(bold.Render("Welcome to asanamux") + "\n")
	b.WriteString(muted.Width(min(w, 90)).Render("Tickets you hand over run through chats, review, and the rest of their workflow here. Every chat and Hunk window stays as you left it while you switch between them.") + "\n\n")
	check := []string{"Setup check"}
	if s.checks == nil {
		check = append(check, muted.Render("checking…"))
	}
	for _, c := range s.checks {
		mark := okStyle.Render(m.sym.done)
		if !c.ok {
			mark = warn.Render(m.sym.states["waiting"])
		}
		check = append(check, muted.Render(fmt.Sprintf("%-10s", c.name))+mark+" "+c.value)
	}
	keys := []string{"Moving around",
		accent.Render(fmt.Sprintf("%-7s", "j k")) + "move in the sidebar",
		accent.Render(fmt.Sprintf("%-7s", m.sym.key(cmp.Or(m.firstKey("show"), "enter")))) + "open the row here"}
	if k := m.deps.Cfg.Sidebar.FocusKey; k != "" {
		keys = append(keys, accent.Render(fmt.Sprintf("%-7s", k))+"back to the sidebar from any pane")
	}
	if k := m.firstKey("help"); k != "" {
		keys = append(keys, accent.Render(fmt.Sprintf("%-7s", k))+"every key")
	}
	cw := min(w, 90)
	b.WriteString(s.card(strings.Join(check, "\n"), cw) + "\n" + s.card(strings.Join(keys, "\n"), cw))
	return b.String()
}

// setupChecks looks for the tools asanamux runs.
func (d Deps) setupChecks(ctx context.Context) []setupCheck {
	var out []setupCheck
	tmuxV := "not found"
	r, err := d.Run.Run(ctx, cmdrun.Cmd{Argv: []string{"tmux", "-V"}})
	ok := err == nil && r.ExitCode == 0
	if ok {
		tmuxV = strings.TrimSpace(r.Stdout)
	}
	out = append(out, setupCheck{"tmux", tmuxV, ok})
	look := func(name, bin, found, missing string) {
		if _, err := exec.LookPath(bin); err == nil {
			out = append(out, setupCheck{name, found, true})
		} else {
			out = append(out, setupCheck{name, missing, false})
		}
	}
	look("hunk", "hunk", "on PATH", "not on PATH; review needs it")
	var lastBin string
	for _, command := range [][]string{d.Cfg.Ticket.Read, d.Cfg.Comment.Review} {
		if len(command) == 0 {
			continue
		}
		bin := cmdrun.Expand(command, nil)[0]
		if bin != lastBin {
			look(bin, bin, "available", "not found")
			lastBin = bin
		}
	}
	var agents []string
	allOK := len(d.Cfg.Agent.Providers) > 0
	for _, name := range slices.Sorted(maps.Keys(d.Cfg.Agent.Providers)) {
		p := d.Cfg.Agent.Providers[name]
		if len(p.Command) > 0 {
			if _, err := exec.LookPath(p.Command[0]); err != nil {
				name += " (not found)"
				allOK = false
			}
		}
		agents = append(agents, name)
	}
	out = append(out, setupCheck{"agents", cmp.Or(strings.Join(agents, ", "), "none configured"), allOK})
	var profiles []string
	for _, p := range d.Cfg.Profiles {
		profiles = append(profiles, p.Name)
	}
	out = append(out, setupCheck{"profiles", strings.Join(profiles, ", "), true})
	set := d.Cfg.SymbolSet(os.Getenv)
	if set == config.SymbolsNerd {
		out = append(out, setupCheck{"glyphs", set, true})
	} else {
		out = append(out, setupCheck{"glyphs", set + ` · symbols = "nerd" adds icons with a Nerd Font`, false})
	}
	return out
}
