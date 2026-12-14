package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/chat"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
)

// chatDialog asks how to start a chat: kind, agent, extra context, the
// handoff note, and the profile's start options.
type chatDialog struct {
	ticketID  string
	title     string
	kinds     []string
	kind      int
	providers []string
	provider  int
	extra     textField
	handoff   *bool // nil when the ticket has no handoff note
	options   []config.Option
	values    map[string]bool
	focus     int
}

func newChatDialog(t state.Ticket, p config.Profile, providers map[string]config.Provider, last string, handoffExists bool) *chatDialog {
	d := &chatDialog{ticketID: t.ID, title: t.ID + " " + t.Title, kinds: []string{state.KindFix, state.KindExplore},
		options: p.Options, values: map[string]bool{}}
	for name := range providers {
		d.providers = append(d.providers, name)
	}
	slices.Sort(d.providers)
	if i := slices.Index(d.providers, last); i >= 0 {
		d.provider = i
	}
	if handoffExists {
		d.handoff = new(bool)
	}
	for _, o := range p.Options {
		d.values[o.ID] = o.Default
	}
	return d
}

// fields lists the focusable fields in order.
func (d *chatDialog) fields() []string {
	f := []string{"kind", "provider", "extra"}
	if d.handoff != nil {
		f = append(f, "handoff")
	}
	for _, o := range d.options {
		f = append(f, "opt:"+o.ID)
	}
	return f
}

func (d *chatDialog) request() chat.StartRequest {
	r := chat.StartRequest{TicketID: d.ticketID, Kind: d.kinds[d.kind], Extra: d.extra.String(), Options: map[string]bool{}}
	if len(d.providers) > 0 {
		r.Provider = d.providers[d.provider]
	}
	if d.handoff != nil {
		r.Handoff = *d.handoff
	}
	for k, v := range d.values {
		r.Options[k] = v
	}
	return r
}

func (d *chatDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	fields := d.fields()
	field := fields[d.focus]
	switch k := msg.String(); k {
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
		switch {
		case field == "kind":
			d.kind = (d.kind + 1) % len(d.kinds)
			return nil
		case field == "provider" && len(d.providers) > 0:
			step := 1
			if k == "left" {
				step = len(d.providers) - 1
			}
			d.provider = (d.provider + step) % len(d.providers)
			return nil
		case field == "handoff" && k == "space":
			*d.handoff = !*d.handoff
			return nil
		case strings.HasPrefix(field, "opt:") && k == "space":
			id := strings.TrimPrefix(field, "opt:")
			d.values[id] = !d.values[id]
			return nil
		}
	}
	if field == "extra" {
		d.extra.key(msg)
	}
	return nil
}

// paste adds pasted text to the extra context, whichever field has focus.
func (d *chatDialog) paste(text string) { d.extra.paste(text) }

func (d *chatDialog) render(width int, sym symbolSet) string {
	var b strings.Builder
	b.WriteString(accent.Render("New chat · "+truncate(d.title, width-12)) + "\n\n")
	focus := d.fields()[d.focus]
	labelWidth := len("Include handoff")
	for _, o := range d.options {
		labelWidth = max(labelWidth, len([]rune(o.Label)))
	}
	labelWidth = min(labelWidth, width/2)
	line := func(id, label, value string) {
		cursor := "  "
		if id == focus {
			cursor = accent.Render(sym.cursor + " ")
		}
		fmt.Fprintf(&b, "%s%-*s %s\n", cursor, labelWidth, truncate(label, labelWidth), value)
	}
	provider := muted.Render("none configured")
	if len(d.providers) > 0 {
		provider = "‹ " + d.providers[d.provider] + " ›"
	}
	line("kind", "Kind", "‹ "+d.kinds[d.kind]+" ›")
	line("provider", "Agent", provider)
	line("extra", "Extra context", d.extra.String()+muted.Render("▏"))
	if d.handoff != nil {
		line("handoff", "Include handoff", sym.check(*d.handoff))
	}
	for _, o := range d.options {
		line("opt:"+o.ID, o.Label, sym.check(d.values[o.ID]))
	}
	b.WriteString("\n" + muted.Render("enter start  tab next  space toggle  esc cancel"))
	return b.String()
}

type chatStartedMsg struct {
	chat state.Chat
	err  error
}

func (m *Model) starter() chat.Starter {
	return chat.Starter{Cfg: m.deps.Cfg, Store: m.deps.Store, Tmux: m.deps.Tmux, Run: m.deps.Run}
}

func (m *Model) openChatDialog(id string) {
	t := m.ticket(id)
	if t == nil {
		return
	}
	exists := false
	if f, err := chat.HandoffFile(m.deps.Store, id); err == nil {
		_, statErr := os.Stat(f)
		exists = statErr == nil
	}
	m.openDialog(newChatDialog(*t, m.deps.profile(*t), m.deps.Cfg.Agent.Providers, m.st.LastProvider, exists))
}

func (m *Model) startChat(r chat.StartRequest) tea.Cmd {
	m.status = "starting " + r.Kind + " chat…"
	s := m.starter()
	return func() tea.Msg {
		c, err := s.Start(bgctx(), r)
		return chatStartedMsg{c, err}
	}
}

func (m *Model) resumeChat(ticketID, chatID string) tea.Cmd {
	m.status = "resuming chat…"
	s := m.starter()
	return func() tea.Msg {
		c, err := s.Resume(bgctx(), ticketID, chatID)
		return chatStartedMsg{c, err}
	}
}

// chatStarted shows a new or resumed chat once its pane exists.
func (m *Model) chatStarted(msg chatStartedMsg) tea.Cmd {
	if m.fail(msg.err) {
		return nil
	}
	m.status = ""
	m.panes[msg.chat.Pane] = paneAlive
	m.showFocused(msg.chat.Pane)
	return m.refresh()
}
