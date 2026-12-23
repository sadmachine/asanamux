package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// chatDialog asks how to start a chat: kind, agent, model, effort, extra context, the
// handoff note, and the profile's start options.
type chatDialog struct {
	ticketID, heading string
	branch, repo      string
	profile           config.Profile
	kinds             []string
	kind              int
	providers         []string
	provider          int
	models            map[string]*modelPicker
	effort            int
	last              string // the provider the last chat used
	extra             textField
	noContext         bool
	handoff           *bool  // nil when the ticket has no handoff note
	handoffInfo       string // the note's length and age
	options           []config.Option
	values            map[string]bool
	focus             int
}

// handoffNote describes a ticket's handoff note, if it has one.
type handoffNote struct {
	exists bool
	info   string // such as "3 lines · 1h ago"
}

func newChatDialog(t state.Ticket, p config.Profile, providers map[string]config.Provider, st state.State, note handoffNote) *chatDialog {
	d := &chatDialog{ticketID: t.ID, heading: "New chat · " + strings.TrimPrefix(ShortID(t.ID), "·") + " " + t.Title,
		branch: t.Branch, repo: filepath.Base(t.Repo), profile: p, last: st.LastProvider, models: map[string]*modelPicker{},
		kinds: []string{state.KindFix, state.KindExplore}, extra: textField{multiline: true},
		options: p.Options, values: map[string]bool{}, handoffInfo: note.info}
	for name := range providers {
		d.providers = append(d.providers, name)
		if picker := newModelPicker(name, st.LastModels[name]); picker != nil {
			d.models[name] = picker
		}
	}
	slices.Sort(d.providers)
	if i := slices.Index(d.providers, st.LastProvider); i >= 0 {
		d.provider = i
	}
	d.effort = slices.Index(chat.EffortLevels(), st.LastEffort)
	if d.effort < 0 {
		d.effort = 1 // medium
	}
	if note.exists {
		d.handoff = new(bool)
	}
	for _, o := range p.Options {
		d.values[o.ID] = o.Default
	}
	return d
}

func (d *chatDialog) effortLevels() []string {
	if len(d.providers) == 0 || !chat.SupportsEffort(d.providers[d.provider]) {
		return nil
	}
	return chat.EffortLevels()
}

func (d *chatDialog) modelPicker() *modelPicker {
	if len(d.providers) == 0 {
		return nil
	}
	return d.models[d.providers[d.provider]]
}

// fields lists the focusable fields in order.
func (d *chatDialog) fields() []string {
	f := []string{"kind", "provider"}
	if d.modelPicker() != nil {
		f = append(f, "model")
	}
	if len(d.effortLevels()) > 0 {
		f = append(f, "effort")
	}
	f = append(f, "extra")
	if d.handoff != nil {
		f = append(f, "handoff")
	}
	if !d.noContext {
		for _, o := range d.options {
			f = append(f, "opt:"+o.ID)
		}
	}
	return append(f, "context")
}

func (d *chatDialog) request() chat.StartRequest {
	r := chat.StartRequest{TicketID: d.ticketID, Kind: d.kinds[d.kind], Extra: d.extra.String(), Options: map[string]bool{}}
	if len(d.providers) > 0 {
		r.Provider = d.providers[d.provider]
		if picker := d.modelPicker(); picker != nil {
			r.Model = picker.choices[picker.index]
			r.RememberModel = true
		}
		if levels := d.effortLevels(); len(levels) > 0 {
			r.Effort = levels[d.effort]
		}
	}
	if d.handoff != nil {
		r.Handoff = *d.handoff
	}
	if d.noContext {
		r.NoContext = true
		return r
	}
	for k, v := range d.values {
		r.Options[k] = v
	}
	return r
}

func (d *chatDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	fields := d.fields()
	field := fields[d.focus]
	k := msg.String()
	if field == "extra" && d.extra.key(msg) {
		return nil
	}
	switch k {
	case "esc":
		m.closeDialog()
		return nil
	case "enter":
		m.closeDialog()
		return m.startChat(d.request())
	case "tab", "down":
		d.focus = (d.focus + 1) % len(fields)
		return nil
	case "shift+tab", "up":
		d.focus = (d.focus + len(fields) - 1) % len(fields)
		return nil
	case "left", "right", "space":
		cycle := func(index, count int) int {
			if k == "left" {
				return (index + count - 1) % count
			}
			return (index + 1) % count
		}
		switch {
		case field == "kind":
			d.kind = cycle(d.kind, len(d.kinds))
			return nil
		case field == "provider" && len(d.providers) > 0:
			d.provider = cycle(d.provider, len(d.providers))
			return nil
		case field == "model":
			picker := d.modelPicker()
			picker.index = cycle(picker.index, len(picker.choices))
			return nil
		case field == "effort":
			d.effort = cycle(d.effort, len(d.effortLevels()))
			return nil
		case field == "context" && k == "space":
			d.noContext = !d.noContext
			d.focus = len(d.fields()) - 1
		case field == "handoff" && k == "space":
			*d.handoff = !*d.handoff
			return nil
		case strings.HasPrefix(field, "opt:") && k == "space":
			id := strings.TrimPrefix(field, "opt:")
			d.values[id] = !d.values[id]
			return nil
		}
	}
	return nil
}

// paste adds pasted text to the extra context, whichever field has focus.
func (d *chatDialog) paste(_ *Model, text string) { d.extra.paste(text) }

func (d *chatDialog) title() string { return d.heading }

// kindHelp says where a chat of the selected kind works.
func (d *chatDialog) kindHelp() string {
	if d.kinds[d.kind] == state.KindExplore {
		return "Works in " + d.repo + " on no branch, for questions and investigation."
	}
	if d.branch == "" {
		return "Works in the ticket worktree; its commits feed review."
	}
	return "Works in the ticket worktree on " + d.branch + "; its commits feed review."
}

// promptParts names what the chat's prompt is built from.
func (d *chatDialog) promptParts() string {
	var parts []string
	if !d.noContext {
		parts = append(parts, "ticket")
		if d.profile.Prompt != "" {
			parts = append(parts, d.profile.Name+" profile")
		}
		kind := d.kinds[d.kind]
		for _, s := range d.profile.Steps {
			if s.Type == config.StepChat && s.Key() == kind && s.Prompt != "" {
				parts = append(parts, kind+" step")
			}
		}
	}
	if d.handoff != nil && *d.handoff {
		parts = append(parts, "handoff")
	}
	for _, o := range d.options {
		if !d.noContext && d.values[o.ID] && o.Prompt != "" {
			parts = append(parts, o.Label)
		}
	}
	if len(d.extra.value) > 0 {
		parts = append(parts, "extra context")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " + ")
}

// segments draws choices side by side, the chosen one filled.
func segments(choices []string, on int) string {
	var out []string
	for i, c := range choices {
		if i == on {
			out = append(out, lipgloss.NewStyle().Background(lipgloss.Color("4")).Foreground(lipgloss.Color("0")).Bold(true).Render(" "+c+" "))
		} else {
			out = append(out, muted.Render(" "+c+" "))
		}
	}
	return strings.Join(out, "")
}

func (d *chatDialog) render(width, height int, sym symbolSet) string {
	var fields []string
	focus := d.fields()[d.focus]
	labelW := 15
	valueW := max(10, width-labelW-2)
	line := func(id, label, value string) {
		mark, style := " ", muted
		if id == focus {
			mark, style = accent.Render(sym.marker), accent
		}
		prefix := mark + style.Render(pad(truncate(label, labelW-1), labelW))
		align := lipgloss.Top
		if id == "extra" {
			align = lipgloss.Center
		}
		fields = append(fields, lipgloss.JoinHorizontal(align, prefix, value))
	}
	help := lipgloss.NewStyle().Width(width - labelW - 1).Render(d.kindHelp())
	line("kind", "Kind", segments(d.kinds, d.kind)+"\n"+muted.Render(help))
	provider := muted.Render("none configured")
	if len(d.providers) > 0 {
		provider = segments(d.providers, d.provider)
		if d.providers[d.provider] == d.last {
			provider += muted.Render("  last used")
		}
	}
	line("provider", "Agent", provider)
	if picker := d.modelPicker(); picker != nil {
		name := picker.choices[picker.index]
		if name == "" {
			name = "Default"
		}
		line("model", "Model", "< "+segments([]string{truncate(name, valueW-6)}, 0)+" >")
	}
	if levels := d.effortLevels(); len(levels) > 0 {
		line("effort", "Agent effort", segments(levels, d.effort))
	}
	box := lipgloss.NewStyle().Border(sym.border).BorderForeground(lipgloss.Color("8"))
	if focus == "extra" {
		box = box.BorderForeground(lipgloss.Color("4"))
	}
	line("extra", "Extra context", box.Render(pad(d.extra.view(valueW-2, "Optional. Paste text, even several lines.", focus == "extra"), valueW-2)))
	if d.handoff != nil {
		info := ""
		if d.handoffInfo != "" {
			info = muted.Render(" · " + d.handoffInfo)
		}
		line("handoff", "Handoff", sym.check(*d.handoff)+" Include handoff note"+info)
	}
	if !d.noContext {
		for i, o := range d.options {
			label := ""
			if i == 0 {
				label = "Options"
			}
			line("opt:"+o.ID, label, sym.check(d.values[o.ID])+" "+o.Label)
		}
	}
	line("context", "No context", sym.check(d.noContext)+" Skip ticket, profile and step prompts")
	hints := keyHints(sym, "enter", "start", "tab", "next field", "←→", "choose", "space", "toggle", "esc", "cancel")
	if focus == "extra" {
		hints = keyHints(sym, "enter", "start", "tab", "next field", "shift+tab", "previous", "←↑↓→", "move", "esc", "cancel")
	}
	footer := border.Render(strings.Repeat(sym.rule, width)) + "\n" +
		muted.Render(truncate("Prompt: "+d.promptParts(), width)) + "\n\n" + hints

	// Measure with the frame's wrapping so long labels and hints count too.
	spaced := strings.Join(fields, "\n\n") + "\n" + footer
	if lipgloss.Height(lipgloss.NewStyle().Width(width).Render(spaced)) <= height {
		return spaced
	}
	return strings.Join(fields, "\n") + "\n" + footer
}

type chatStartedMsg struct {
	ticketID string
	chat     state.Chat
	err      error
}

func (m *Model) starter() chat.Starter {
	return chat.Starter{Cfg: m.deps.Cfg, Store: m.deps.Store, Tmux: m.deps.Tmux, Run: m.deps.Run}
}

func (m *Model) openChatDialog(id string) {
	t := m.ticket(id)
	if t == nil {
		return
	}
	var note handoffNote
	if f, err := chat.HandoffFile(m.deps.Store, id); err == nil {
		if info, err := os.Stat(f); err == nil {
			note.exists = true
			if data, err := os.ReadFile(f); err == nil {
				n := strings.Count(strings.TrimRight(string(data), "\n"), "\n") + 1
				when := "just now"
				if d := m.deps.Now().Sub(info.ModTime()); d >= time.Minute {
					when = Age(d) + " ago"
				}
				note.info = workflow.Count(n, "line") + " · " + when
			}
		}
	}
	m.openDialog(newChatDialog(*t, m.deps.profile(*t), m.deps.Cfg.Agent.Providers, m.st, note))
}

func (m *Model) startChat(r chat.StartRequest) tea.Cmd {
	m.status = "starting " + r.Kind + " chat…"
	s := m.starter()
	return func() tea.Msg {
		c, err := s.Start(bgctx(), r)
		return chatStartedMsg{r.TicketID, c, err}
	}
}

// resumeChat resumes a stopped chat in a new pane, or a suspended one in the
// pane it has.
func (m *Model) resumeChat(ticketID, chatID string) tea.Cmd {
	m.status = "resuming chat…"
	if t := m.ticket(ticketID); t != nil {
		if c := m.chat(t, chatID); c != nil && m.chatSuspended(*c) {
			sleeping, s := *c, m.suspender()
			return func() tea.Msg { return chatStartedMsg{ticketID, sleeping, s.Restore(bgctx(), sleeping.Pane)} }
		}
	}
	s := m.starter()
	return func() tea.Msg {
		c, err := s.Resume(bgctx(), ticketID, chatID)
		return chatStartedMsg{ticketID, c, err}
	}
}

// chatStarted shows a new or resumed chat once its pane exists.
func (m *Model) chatStarted(msg chatStartedMsg) tea.Cmd {
	if m.fail(msg.err) {
		return m.refresh()
	}
	m.status = ""
	m.panes[msg.chat.Pane] = paneAlive
	m.startedPane(msg.ticketID, msg.chat.Pane)
	return tea.Batch(m.refresh(), m.checkRestore())
}
