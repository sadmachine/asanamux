package ui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// chrome is the tmux status line and pane titles the sidebar last set, so
// it sets only what changed.
type chrome struct {
	setup       bool
	left, right string
	needs       string            // the @asanamux-needs value last set
	titles      map[string]string // pane -> title
}

// needsOption holds the Needs-you count for users' own status lines.
const needsOption = "@asanamux-needs"

// titleOption holds a pane's title, drawn in its top border.
const titleOption = "@asanamux-title"

// borderFormat draws each pane's title in its top border in the text color,
// bold on the active pane; the line itself keeps the border colors.
const borderFormat = "#[fg=terminal]#{?pane_active,#[bold],}#{" + titleOption + "}"

// tmuxText escapes text for the status line, a tmux format: # starts a
// format, which could run a command, and % a time.
func tmuxText(s string) string {
	return strings.NewReplacer("#", "##", "%", "%%").Replace(s)
}

// titleText escapes text for a pane title. The border format inserts the
// title as it is, so only #, which would start a style, needs escaping.
func titleText(s string) string { return strings.ReplaceAll(s, "#", "##") }

// tc colors escaped text in the status line.
func tc(style, s string) string { return "#[" + style + "]" + tmuxText(s) + "#[default]" }

// tt colors escaped text in a pane title, then returns to the text color:
// "default" would mean the border's color there.
func tt(style, s string) string {
	return "#[" + style + "]" + titleText(s) + "#[fg=terminal,nodim]"
}

// syncChrome brings the session's status line and pane titles up to date,
// setting them up on first use.
func (m *Model) syncChrome() {
	var opts []tmux.Option
	ctx := context.Background()
	if !m.chrome.setup {
		m.chrome.setup = true
		opts = append(opts, chromeOptions()...)
		if k := m.deps.Cfg.Sidebar.FocusKey; k != "" {
			m.fail(m.deps.Tmux.BindFocus(ctx, k))
		}
	}
	left, right := m.statusLeft(), m.statusRight()
	if left != m.chrome.left {
		opts = append(opts, tmux.Option{Target: tmux.Main, Name: "status-left", Value: left})
	}
	if right != m.chrome.right {
		opts = append(opts, tmux.Option{Target: tmux.Main, Name: "status-right", Value: right})
	}
	// Global, so users can show it in any session's status line.
	needs := fmt.Sprint(m.groupCounts()[workflow.NeedsYou])
	if needs != m.chrome.needs {
		opts = append(opts, tmux.Option{Flags: "-g", Name: needsOption, Value: needs})
	}
	titles := map[string]string{m.deps.SidebarPane: m.sidebarTitle()}
	if m.shown != "" {
		titles[m.shown] = m.paneTitle(m.shown)
	}
	for _, pane := range slices.Sorted(maps.Keys(titles)) {
		if pane != "" && titles[pane] != m.chrome.titles[pane] {
			opts = append(opts, tmux.Option{Flags: "-p", Target: pane, Name: titleOption, Value: titles[pane]})
		}
	}
	if len(opts) == 0 {
		return
	}
	if !m.fail(m.deps.Tmux.SetOptions(ctx, opts...)) {
		m.chrome.left, m.chrome.right, m.chrome.needs = left, right, needs
		if m.chrome.titles == nil {
			m.chrome.titles = map[string]string{}
		}
		maps.Copy(m.chrome.titles, titles)
	}
}

// chromeOptions give the asanamux session its status line and titled pane
// borders. They are session and window options, so other sessions keep
// their own look.
func chromeOptions() []tmux.Option {
	s := func(name, value string) tmux.Option { return tmux.Option{Target: tmux.Main, Name: name, Value: value} }
	w := func(name, value string) tmux.Option {
		return tmux.Option{Flags: "-w", Target: tmux.Main + ":", Name: name, Value: value}
	}
	return []tmux.Option{
		s("status", "on"), s("status-style", "bg=default,fg=default"), s("status-interval", "15"),
		s("status-left-length", "120"), s("status-right-length", "160"), s("status-justify", "left"),
		s("window-status-format", ""), s("window-status-current-format", ""), s("window-status-separator", ""),
		w("pane-border-status", "top"), w("pane-border-format", borderFormat), w("pane-border-lines", "single"),
		w("pane-border-style", "fg=colour8"), w("pane-active-border-style", "fg=blue"),
	}
}

// groupCounts counts the shown tickets in each group.
func (m *Model) groupCounts() map[workflow.Group]int {
	n := map[workflow.Group]int{}
	for _, t := range m.st.Tickets {
		if !t.Archived {
			n[m.views[t.ID].Group]++
		}
	}
	return n
}

// counts shows queue totals, colored with style (tc or tt).
func (m *Model) counts(style func(string, string) string) string {
	n := m.groupCounts()
	feedback := ""
	if n[workflow.WaitingFeedback] > 0 {
		feedback = style("fg=blue", fmt.Sprintf("%s %d", m.sym.draft, n[workflow.WaitingFeedback])) + " "
	}
	waiting := ""
	if n[workflow.Waiting] > 0 {
		waiting = style("fg=brightcyan", fmt.Sprintf("%s %d", m.sym.waiting, n[workflow.Waiting])) + " "
	}
	return style("fg=yellow", fmt.Sprintf("%s %d", m.sym.states["waiting"], n[workflow.NeedsYou])) + " " +
		style("fg=brightcyan", fmt.Sprintf("%s %d", m.sym.states["working"], n[workflow.Working])) + " " + waiting + feedback +
		style("fg=green", fmt.Sprintf("%s %d", m.sym.done, n[workflow.DoneGroup]))
}

func (m *Model) sidebarTitle() string {
	return " " + tt("fg=blue", "Queue") + "  " + m.counts(tt) + " "
}

// statusLeft is the mode, where the cursor is, and the counts.
func (m *Model) statusLeft() string {
	mode, color := "QUEUE", "blue"
	if r, ok := m.selected(); ok && r.Kind == CommitRow {
		mode, color = "REVIEW", "magenta"
	} else if m.filter != "" {
		mode, color = "FILTER", "yellow"
	}
	left := "#[fg=black,bg=" + color + ",bold] " + mode + " #[default] "
	if m.filter != "" {
		left += tc("fg=yellow", "/"+m.filter) + "  "
	}
	if crumb := m.crumb(); crumb != "" {
		left += crumb + "  "
	}
	return left + m.counts(tc) + " "
}

// crumb names the selected row: its ticket, then its step, chat, or commit.
func (m *Model) crumb() string {
	r, ok := m.selected()
	if !ok {
		return ""
	}
	t := m.ticket(r.TicketID)
	if t == nil {
		return ""
	}
	sep := tc("fg=colour8", " › ")
	parts := []string{tmuxText(strings.TrimPrefix(ShortID(t.ID), "·"))}
	switch r.Kind {
	case TicketRow:
		parts = append(parts, tmuxText(truncate(t.Title, 40)))
	case StepRow:
		parts = append(parts, tmuxText(r.StepKey))
	case ChatRow:
		if c := m.chat(t, r.ChatID); c != nil {
			parts = append(parts, tmuxText(c.Kind), tmuxText(chatName(*c)))
		}
	case CommitRow:
		repo, _, _ := m.commit(t.ID, r.SHA)
		parts = append(parts, tmuxText(repoName(t, repo.Rel)), tc("fg=magenta", r.SHA[:min(7, len(r.SHA))]))
	}
	return strings.Join(parts, sep)
}

// statusRight is the keys for the selected row and the clock.
func (m *Model) statusRight() string {
	var hints []string
	for _, h := range m.hints() {
		hints = append(hints, tc("fg=blue,bold", m.sym.key(m.firstKey(h[0])))+" "+tc("dim", h[1]))
	}
	return strings.Join(hints, "  ") + "  " + tc("fg=colour8", "│") + " %H:%M "
}

// hints lists the actions that suit the selected row, most useful first,
// as action and label, leaving out actions with no key.
func (m *Model) hints() [][2]string {
	var out [][2]string
	add := func(action, label string) {
		if m.firstKey(action) != "" {
			out = append(out, [2]string{action, label})
		}
	}
	r, ok := m.selected()
	switch {
	case m.onHeader():
		if m.headerOpen(m.rows[m.cursor]) {
			add("show", "collapse")
		} else {
			add("show", "expand")
		}
	case m.candidate() != nil:
		add("show", "add ticket")
		add("ticket", "ticket")
	case !ok:
		add("reload", "reload")
	case r.Kind == CommitRow:
		add("reviewed", "reviewed")
		add("next_commit", "next")
		add("prev_commit", "prev")
		add("note", "note")
	case r.Kind == ChatRow:
		t := m.ticket(r.TicketID)
		if c := m.chat(t, r.ChatID); c != nil && (m.chatSuspended(*c) || !m.alive(c.Pane) && m.resumable(*c)) {
			add("show", "resume")
		} else {
			add("show", "focus chat")
		}
		add("chat", "new chat")
		add("ticket", "ticket")
	case r.Kind == StepRow:
		add("show", "open")
		add("next", "run")
		add("mark", "mark")
		add("chat", "new chat")
	default:
		t := m.ticket(r.TicketID)
		if c := m.chat(t, m.attention(t).chat); c != nil && m.chatSuspended(*c) {
			add("show", "resume chat")
		} else if c != nil {
			add("show", "focus chat")
		} else {
			add("show", "summary")
		}
		if f := t.Feedback; f != nil {
			if f.Reply == "" {
				add("feedback", "cancel wait")
			} else {
				add("acknowledge", "acknowledge")
			}
		} else {
			add("next", "run next")
			add("feedback", "wait")
		}
		add("chat", "new chat")
		add("ticket", "ticket")
		add("archive", "archive")
	}
	if ok {
		add("sessions", "linked chats")
	}
	add("help", "keys")
	return out
}

// paneTitle names what pane shows: a ticket's chat, step, Hunk window, or
// summary.
func (m *Model) paneTitle(pane string) string {
	sep := tt("fg=colour8", " › ")
	head := func(t *state.Ticket) string {
		return " " + titleText(strings.TrimPrefix(ShortID(t.ID), "·")+" "+t.Title)
	}
	right := func(s string) string { return "#[align=right]" + tt("dim", s) + " " }
	for i := range m.st.Tickets {
		t := &m.st.Tickets[i]
		for _, c := range t.Chats {
			if c.Pane == pane {
				marker, word, _ := m.chatStatus(c)
				if word == "working" {
					marker = m.sym.states["working"]
				}
				return head(t) + sep + titleText(c.Kind) + sep + titleText(marker+" "+chatName(c)+" "+word) + " " + right(t.Branch)
			}
		}
		for key, s := range t.Steps {
			if s.Pane == pane {
				return head(t) + sep + titleText(key) + " " + right(t.Branch)
			}
		}
		if h := m.hunk[t.ID]; h.pane == pane {
			label := repoName(t, ".")
			for _, r := range m.repos[t.ID] {
				if r.Path == h.repo {
					label = repoName(t, r.Rel)
				}
			}
			return head(t) + sep + "review" + sep + tt("fg=magenta", "Hunk "+label) + " " + tt("fg=magenta", h.sha[:min(7, len(h.sha))]) + " " + right(t.Branch)
		}
		if m.summary[t.ID] == pane {
			return head(t) + sep + "summary "
		}
	}
	return " asanamux "
}
