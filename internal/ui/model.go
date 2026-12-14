// Package ui is the asanamux sidebar: the ticket list, its chats and steps,
// and the keys that swap their panes into the work pane.
package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/prs"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
)

// Deps are the sidebar's collaborators.
type Deps struct {
	Cfg         config.Config
	Store       state.Store
	Tmux        tmux.Client
	Run         cmdrun.Runner
	Git         gitfacts.Git
	Self        string // the asanamux executable
	SidebarPane string // $TMUX_PANE of the sidebar
	Now         func() time.Time
}

func (d Deps) profile(t state.Ticket) config.Profile {
	if p, ok := d.Cfg.Profile(t.Profile); ok {
		return p
	}
	return config.Default().Profiles[0]
}

// Model is the sidebar's Bubble Tea model.
type Model struct {
	deps     Deps
	sym      symbolSet
	st       state.State
	views    map[string]workflow.View
	repos    map[string][]gitfacts.Repo
	agents   map[string]agentsrc.Row
	prs      []prs.PR
	panes    map[string]tmux.PaneInfo
	rows     []Row
	cursor   int
	offset   int // first row drawn
	expanded map[string]bool
	shown    string            // pane in the work slot
	summary  map[string]string // ticket ID -> parked summary pane
	hunk     map[string]hunkPane
	status   string // what the last action said
	// refreshErr is the last refresh's first error, shown while status is
	// empty and cleared by a refresh without errors.
	refreshErr string
	lastSlow   time.Time
	width      int
	height     int
	dialog     dialog
	// lastCleanup is when the last cleanup check started.
	lastCleanup time.Time
	// One refresh and one step poll run at a time. refreshAgain runs a
	// refresh asked for meanwhile; pollAgents carries a skipped agent check
	// to the next poll. Only the timer numbered tickGen refreshes.
	refreshing, refreshAgain bool
	polling, pollAgents      bool
	tickGen                  int
	// reloading asks the caller to start a fresh sidebar once this one quits.
	reloading bool
}

var paneAlive = tmux.PaneInfo{Session: tmux.Park}

func bgctx() context.Context { return context.Background() }

type tickMsg struct{ gen int }

type workPaneMsg struct{ pane string }

// New returns a sidebar model; Init starts its refresh loop.
func New(d Deps) *Model {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Model{deps: d, sym: configSymbols(d.Cfg), lastCleanup: d.Now(), views: map[string]workflow.View{}, expanded: map[string]bool{}, summary: map[string]string{}, hunk: map[string]hunkPane{},
		panes: map[string]tmux.PaneInfo{}, agents: map[string]agentsrc.Row{}, width: 36, height: 40}
}

// Init finds the work pane and starts refreshing.
func (m *Model) Init() tea.Cmd {
	d := m.deps
	findWork := func() tea.Msg {
		panes, _ := d.Tmux.WindowPanes(context.Background(), d.SidebarPane)
		for _, p := range panes {
			if p != d.SidebarPane {
				return workPaneMsg{p}
			}
		}
		return workPaneMsg{}
	}
	return tea.Batch(findWork, m.refresh())
}

// refresh reads a snapshot in the background; while one runs, it queues
// another for when that one lands.
func (m *Model) refresh() tea.Cmd {
	if m.refreshing {
		m.refreshAgain = true
		return nil
	}
	m.refreshing = true
	d, prev := m.deps, m.prs
	slow := d.Now().Sub(m.lastSlow) >= slowRefresh
	if slow {
		m.lastSlow = d.Now()
	}
	return func() tea.Msg { return d.snapshot(context.Background(), slow, prev) }
}

// apply takes in a refresh's results and rebuilds the rows, keeping the
// cursor on the same row.
func (m *Model) apply(s snapshotMsg) {
	m.st, m.repos, m.agents, m.prs = s.state, s.repos, s.agents, s.prs
	if s.panes != nil {
		m.panes = s.panes
	}
	m.refreshErr = ""
	if len(s.errs) > 0 {
		m.refreshErr = s.errs[0]
	}
	m.evaluate()
}

// evaluate recomputes every ticket's workflow view and the rows.
func (m *Model) evaluate() {
	for _, t := range m.st.Tickets {
		m.views[t.ID] = workflow.Evaluate(m.deps.profile(t), t, workflow.Facts{Repos: m.repos[t.ID], PRs: m.prs, Agents: m.agents})
	}
	m.rebuild()
}

// rebuild lays the rows out again, keeping the cursor on the same row, else
// on its ticket (a collapsed ticket's step), else at the same place (an
// archived ticket's neighbor).
func (m *Model) rebuild() {
	var cur Row
	old := m.cursor
	if old < len(m.rows) {
		cur = m.rows[old]
	}
	m.rows = BuildRows(m.st.Tickets, m.views, m.expanded, m.repos)
	for i, r := range m.rows {
		if r.same(cur) {
			m.cursor = i
			return
		}
	}
	for i, r := range m.rows {
		if cur.TicketID != "" && r.Kind == TicketRow && r.TicketID == cur.TicketID {
			m.cursor = i
			return
		}
	}
	m.cursor = max(0, min(old, len(m.rows)-1))
	m.move(0)
}

// move steps the cursor one row up (-1) or down (1), skipping group
// headers; 0 moves it off a header onto the nearest row.
func (m *Model) move(delta int) {
	ok := func(i int) bool { return i >= 0 && i < len(m.rows) && selectable(m.rows[i]) }
	if delta == 0 {
		for i := m.cursor; i < len(m.rows); i++ {
			if ok(i) {
				m.cursor = i
				return
			}
		}
		for i := min(m.cursor, len(m.rows)-1); i >= 0; i-- {
			if ok(i) {
				m.cursor = i
				return
			}
		}
		return
	}
	for i := m.cursor + delta; i >= 0 && i < len(m.rows); i += delta {
		if ok(i) {
			m.cursor = i
			return
		}
	}
}

// Update handles keys, refresh results, and the refresh timer.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case workPaneMsg:
		if msg.pane != "" {
			m.shown = msg.pane
		}
	case snapshotMsg:
		m.refreshing = false
		m.apply(msg)
		poll := m.pollSteps(msg.slow)
		if m.refreshAgain {
			m.refreshAgain = false
			return m, tea.Batch(m.refresh(), poll)
		}
		m.tickGen++
		gen := m.tickGen
		return m, tea.Batch(tea.Tick(fastRefresh, func(time.Time) tea.Msg { return tickMsg{gen} }), poll)
	case pollMsg:
		m.polling = false
		m.fail(msg.err)
		for _, id := range msg.drafts {
			if err := m.openTicket(id, true); err != nil {
				m.status = "Draft saved. Cannot open ticket: " + err.Error()
			}
		}
	case stepStartedMsg:
		return m, m.stepStarted(msg)
	case tickMsg:
		if msg.gen != m.tickGen {
			return m, nil
		}
		if m.deps.Now().Sub(m.lastCleanup) >= m.deps.Cfg.Cleanup.Interval.Duration && m.dialog == nil {
			return m, tea.Batch(m.refresh(), m.findCleanup(false))
		}
		return m, m.refresh()
	case cleanupFoundMsg:
		m.cleanupFound(msg)
	case cleanupDoneMsg:
		if !m.fail(msg.err) {
			m.status = fmt.Sprintf("removed %d worktrees; branches kept", msg.removed)
		}
		return m, m.refresh()
	case archivedMsg:
		return m, m.archived(msg)
	case chatStartedMsg:
		return m, m.chatStarted(msg)
	case tea.PasteMsg:
		if p, ok := m.dialog.(paster); ok {
			p.paste(msg.Content)
		}
	case tea.KeyPressMsg:
		if m.dialog != nil {
			return m, m.dialog.handle(m, msg)
		}
		return m, m.key(msg.String())
	}
	return m, nil
}

// action returns the configured action bound to key.
func (m *Model) action(key string) string {
	for name, keys := range m.deps.Cfg.Keys {
		if slices.Contains(keys, key) {
			return name
		}
	}
	return ""
}

func (m *Model) key(k string) tea.Cmd {
	switch k {
	case "up", "k":
		m.move(-1)
		return nil
	case "down", "j":
		m.move(1)
		return nil
	case "left", "h", "right", "l":
		if r, ok := m.selected(); ok {
			m.expanded[r.TicketID] = k == "right" || k == "l"
			m.rebuild()
		}
		return nil
	case "ctrl+c":
		return tea.Quit
	}
	m.status = ""
	switch m.action(k) {
	case "show":
		if r, ok := m.selected(); ok {
			return m.show(r)
		}
	case "ticket":
		if r, ok := m.selected(); ok {
			if err := m.openTicket(r.TicketID, false); err != nil {
				m.openDialog(ticketError(err.Error()))
			}
		}
	case "chat":
		if r, ok := m.selected(); ok {
			m.openChatDialog(r.TicketID)
		}
	case "review", "reviewed", "next_commit", "prev_commit", "note":
		return m.reviewKey(m.action(k))
	case "next":
		if r, ok := m.selected(); ok {
			return m.nextStep(r.TicketID)
		}
	case "mark":
		if r, ok := m.selected(); ok && r.Kind == StepRow {
			m.openDialog(&markDialog{ticketID: r.TicketID, key: r.StepKey})
		}
	case "dismiss":
		if r, ok := m.selected(); ok {
			m.dismissDraft(r.TicketID)
		}
	case "archive":
		if r, ok := m.selected(); ok {
			m.openArchiveDialog(r.TicketID)
		}
	case "cleanup":
		return m.findCleanup(true)
	case "help":
		m.openHelp()
	case "reload":
		return m.reload()
	case "quit":
		m.fail(m.deps.Tmux.Detach(context.Background()))
	}
	return nil
}

// reload quits so the caller can start the sidebar again on the asanamux
// binary and config now on disk, once `asanamux check` passes with them.
// Summary panes restart on the new binary too; chats, steps, and Hunk
// windows keep running.
func (m *Model) reload() tea.Cmd {
	ctx := context.Background()
	r, err := m.deps.Run.Run(ctx, cmdrun.Cmd{Argv: []string{m.deps.Self, "check"}})
	if err == nil && r.ExitCode != 0 {
		err = errors.New(cmp.Or(strings.TrimSpace(r.Stderr), "asanamux check failed"))
	}
	if err != nil {
		m.status = "Cannot reload: " + err.Error()
		return nil
	}
	m.syncPanes()
	for pane, info := range m.panes {
		switch {
		case !info.Summary:
		case pane != m.shown:
			_ = m.deps.Tmux.Kill(ctx, pane)
		default:
			argv := []string{m.deps.Self, "summary"}
			for id, p := range m.summary {
				if p == pane {
					argv = append(argv, id)
				}
			}
			_ = m.deps.Tmux.Respawn(ctx, pane, tmux.PaneSpec{Argv: argv})
		}
	}
	m.reloading = true
	return tea.Quit
}

// Reloading reports whether the sidebar quit to be started again.
func (m *Model) Reloading() bool { return m.reloading }

func (m *Model) openTicket(id string, comment bool) error {
	bin, err := exec.LookPath("asanamate")
	switch {
	case err != nil:
		return errors.New("Install asanamate and make sure it is on PATH.")
	case id == "" || strings.Trim(id, "0123456789") != "":
		return errors.New("Asanamate needs a numeric Asana ticket ID.")
	case m.shown == "":
		return errors.New("Open a work pane with Enter first.")
	default:
		argv := []string{bin, "read"}
		if comment {
			argv = append(argv, "--comment")
		}
		_, err := m.deps.Tmux.Split(bgctx(), m.shown, 0, tmux.PaneSpec{Argv: append(argv, id)})
		return err
	}
}

func (m *Model) selected() (Row, bool) {
	if m.cursor < len(m.rows) && selectable(m.rows[m.cursor]) {
		return m.rows[m.cursor], true
	}
	return Row{}, false
}

func (m *Model) fail(err error) bool {
	if err != nil {
		m.status = err.Error()
		return true
	}
	return false
}

func (m *Model) ticket(id string) *state.Ticket { return m.st.Ticket(id) }

func (m *Model) chat(t *state.Ticket, id string) *state.Chat {
	for i := range t.Chats {
		if t.Chats[i].ID == id {
			return &t.Chats[i]
		}
	}
	return nil
}

func (m *Model) alive(pane string) bool {
	info, ok := m.panes[pane]
	return pane != "" && ok && !info.Dead
}

// show swaps the row's pane into the work slot and focuses it: a live chat's
// own pane, else the ticket's summary pane. A commit opens in Hunk, and a
// stopped chat that can resume is resumed.
func (m *Model) show(r Row) tea.Cmd {
	t := m.ticket(r.TicketID)
	if t == nil {
		return nil
	}
	m.syncPanes()
	if r.Kind == CommitRow {
		m.openCommit(r.TicketID, r.SHA)
		m.focus(m.hunk[r.TicketID].pane)
		return nil
	}
	if r.Kind == StepRow {
		if cmd, handled := m.showStep(r); handled {
			return cmd
		}
	}
	if r.Kind == ChatRow {
		if c := m.chat(t, r.ChatID); c != nil {
			if m.alive(c.Pane) {
				m.showFocused(c.Pane)
				return nil
			} else if m.resumable(*c) {
				return m.resumeChat(t.ID, c.ID)
			}
		}
	}
	if target := m.summaryPane(t.ID); target != "" {
		m.showFocused(target)
	}
	return nil
}

// showFocused displays pane and moves focus to it, so the user can work in
// it straight away.
func (m *Model) showFocused(pane string) {
	m.display(pane)
	m.focus(pane)
}

// focus moves tmux focus to pane when it is in the work slot.
func (m *Model) focus(pane string) {
	if pane != "" && m.shown == pane {
		m.fail(m.deps.Tmux.Focus(context.Background(), pane))
	}
}

func (m *Model) resumable(c state.Chat) bool {
	return c.SessionID != "" && len(m.deps.Cfg.Agent.Providers[c.Provider].Resume) > 0
}

func (m *Model) summaryPane(id string) string {
	if p := m.summary[id]; m.alive(p) {
		return p
	}
	home := ""
	if t := m.ticket(id); t != nil {
		home = t.Repo
	}
	ctx := context.Background()
	p, err := m.deps.Tmux.NewParkedPane(ctx, tmux.PaneSpec{Dir: home, Argv: []string{m.deps.Self, "summary", id}})
	if m.fail(err) {
		return ""
	}
	m.summary[id] = p
	m.panes[p] = tmux.PaneInfo{Session: tmux.Park, Summary: true}
	m.fail(m.deps.Tmux.MarkSummary(ctx, p))
	return p
}

// syncPanes reads pane liveness now: the last refresh may not have landed
// yet (startup) or may be stale (a pane closed since).
func (m *Model) syncPanes() {
	if panes, err := m.deps.Tmux.Panes(context.Background()); err == nil {
		m.panes = panes
	}
}

// display swaps pane into the work slot, recreating the slot when its pane
// is gone (tmux restarted, or the pane was killed). A summary swapped out is
// closed, since it would keep reading git while parked.
func (m *Model) display(pane string) {
	if pane == m.shown {
		return
	}
	ctx := context.Background()
	m.syncPanes()
	if _, ok := m.panes[m.shown]; !ok || m.shown == "" {
		slot, err := m.deps.Tmux.Split(ctx, m.deps.SidebarPane, m.deps.Cfg.Sidebar.Width, tmux.PaneSpec{Argv: []string{m.deps.Self, "summary"}})
		if m.fail(err) {
			return
		}
		m.shown = slot
		m.panes[slot] = tmux.PaneInfo{Session: tmux.Main, Summary: true}
		m.fail(m.deps.Tmux.MarkSummary(ctx, slot))
	}
	if m.fail(m.deps.Tmux.Swap(ctx, m.shown, pane)) {
		return
	}
	old := m.shown
	m.shown = pane
	if m.panes[old].Summary {
		_ = m.deps.Tmux.Kill(ctx, old)
	}
	for id, p := range m.summary {
		if p == old {
			delete(m.summary, id)
		}
	}
}

// View renders the sidebar, with the open dialog floating over it.
func (m *Model) View() tea.View {
	body := m.sidebarView()
	if m.dialog != nil {
		body = m.dialogView(body)
	}
	v := tea.NewView(body)
	v.AltScreen = true
	return v
}

func (m *Model) sidebarView() string {
	var b strings.Builder
	active := 0
	for _, t := range m.st.Tickets {
		if !t.Archived {
			active++
		}
	}
	head := accent.Render(" asanamux")
	count := fmt.Sprintf("%d active", active)
	if len(count) > m.width-11 {
		count = "" // a narrow pane keeps just the name
	}
	b.WriteString(head + muted.Render(fmt.Sprintf("%*s", max(0, m.width-10), count)) + "\n\n")
	lines := make([]string, 0, len(m.rows))
	for i, r := range m.rows {
		line := truncate(m.renderRow(r), m.width)
		if i == m.cursor && selectable(r) {
			line = selected.Render(pad(stripTo(line, m.width), m.width))
		}
		lines = append(lines, line)
	}
	room := max(1, m.height-3)
	start := m.scroll(room)
	shown := make([]string, room)
	copy(shown, lines[start:min(len(lines), start+room)])
	b.WriteString(strings.Join(shown, "\n"))
	names := rowFooter
	if r, ok := m.selected(); ok && r.Kind == CommitRow {
		names = commitFooter
	}
	foot := muted.Render(truncate(m.footer(names), m.width))
	if msg := cmp.Or(m.status, m.refreshErr); msg != "" {
		foot = warn.Render(" " + truncate(msg, m.width-1))
	}
	b.WriteString("\n" + foot)
	return b.String()
}

// scroll returns the first row to draw. The view moves only when the cursor
// leaves it, keeps a group header above the cursor in sight, and leaves no
// blank rows below the list.
func (m *Model) scroll(room int) int {
	top := m.cursor
	if top > 0 && top < len(m.rows) && m.rows[top-1].Kind == GroupHeader {
		top--
	}
	m.offset = min(m.offset, top)
	m.offset = max(m.offset, m.cursor-room+1, 0)
	m.offset = max(0, min(m.offset, len(m.rows)-room))
	return m.offset
}

func (m *Model) renderRow(r Row) string {
	switch r.Kind {
	case GroupHeader:
		style := map[string]func(...string) string{"needs you": warn.Render, "working": working.Render, "done": okStyle.Render}[r.Text]
		text := fmt.Sprintf("%s %d", r.Text, r.Count)
		return style(" " + strings.Repeat(m.sym.rule, 2) + " " + text + " " + strings.Repeat(m.sym.rule, max(0, m.width-len(text)-6)))
	case TicketRow:
		t := m.ticket(r.TicketID)
		arrow := m.sym.expanded
		if open, ok := m.expanded[r.TicketID]; ok && !open || !ok && m.views[r.TicketID].Group == workflow.DoneGroup {
			arrow = m.sym.collapsed
		}
		badge, style := "", muted.Render
		v := m.views[r.TicketID]
		switch {
		case t.Draft:
			badge, style = m.sym.draft+" draft", viewing.Render
		case len(v.Reasons) > 0:
			badge, style = "! "+v.Reasons[0], errStyle.Render
		case len(v.Labels) > 0:
			badge = strings.Join(v.Labels, " + ")
		}
		// The title leads and the ID sits at the right edge, whole when the
		// row has room for it. The badge says why the ticket is here, so it
		// keeps its room and the title takes what is left, down to a few cells.
		prefix := " " + arrow + " "
		id := " " + t.ID
		need := lipgloss.Width(prefix + t.Title + id)
		if badge != "" {
			need += 1 + lipgloss.Width(badge)
		}
		if need > m.width {
			id = " " + shortID(t.ID)
		}
		room := m.width - lipgloss.Width(prefix+id)
		if badge = truncate(badge, room-min(6, lipgloss.Width(t.Title))-1); badge != "" {
			badge = " " + badge
		}
		title := truncate(t.Title, room-lipgloss.Width(badge))
		gap := strings.Repeat(" ", max(0, room-lipgloss.Width(title+badge)))
		return " " + muted.Render(arrow) + " " + title + style(badge) + gap + muted.Render(id)
	case ChatsHeader:
		return "       " + muted.Render("chats")
	case ChatRow:
		t := m.ticket(r.TicketID)
		c := m.chat(t, r.ChatID)
		marker, text, style := m.chatStatus(*c)
		label := c.Kind
		if r.Nested {
			label = c.Provider
		} else if c.Provider != "" {
			label += " · " + c.Provider
		}
		label = fmt.Sprintf("%-7s ", label)
		return "       " + style(marker) + " " + label + style(truncate(text, m.width-8-lipgloss.Width(marker+label)))
	case CommitRow:
		return m.renderCommit(r)
	case StepRow:
		for _, s := range m.views[r.TicketID].Steps {
			if s.Key == r.StepKey {
				return m.renderStep(s)
			}
		}
	}
	return ""
}

func (m *Model) chatStatus(c state.Chat) (marker, text string, style func(...string) string) {
	if !m.alive(c.Pane) {
		if m.resumable(c) {
			return m.sym.states["stopped"], "stopped · resumable", warn.Render
		}
		return m.sym.states["stopped"], "ended", muted.Render
	}
	switch s := m.agents[c.ID].State; s {
	case agentsrc.Working:
		return m.sym.states[s], s, working.Render
	case agentsrc.Waiting, agentsrc.Idle, agentsrc.Completed:
		return m.sym.states[s], s, warn.Render
	}
	return m.sym.states["unknown"], "running", muted.Render
}

func (m *Model) renderStep(s workflow.StepView) string {
	marker, style := m.sym.open, muted.Render
	switch s.Status {
	case workflow.Done:
		marker, style = m.sym.done, okStyle.Render
	case workflow.Available:
		style = func(v ...string) string { return strings.Join(v, "") }
	case workflow.Running:
		marker, style = m.sym.running, working.Render
	case workflow.Failed:
		marker, style = m.sym.failed, errStyle.Render
	case workflow.Skipped:
		marker = m.sym.skipped
	}
	text := s.Key
	if s.Detail != "" {
		text += "  " + s.Detail
	}
	return "     " + style(marker+" "+text)
}

// shortID keeps the ends of a long ticket ID, such as a 16-digit Asana GID,
// which is enough to tell tickets apart in a narrow sidebar.
func shortID(id string) string {
	r := []rune(id)
	if len(r) <= 7 {
		return id
	}
	return string(r[:3]) + "…" + string(r[len(r)-3:])
}

// truncate cuts s to n cells, ending it with … when cut.
func truncate(s string, n int) string {
	return ansi.Truncate(s, max(0, n), "…")
}

// stripTo removes styling so a selected row renders in one style.
func stripTo(s string, n int) string {
	return truncate(ansi.Strip(s), n)
}

func pad(s string, n int) string {
	if l := lipgloss.Width(s); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}
