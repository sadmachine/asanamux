// Package ui is the asanamux sidebar: the ticket list, its chats and steps,
// and the keys that swap their panes into the work pane.
package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/chat"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/status"
	"github.com/sadmachine/asanamux/internal/suspend"
	"github.com/sadmachine/asanamux/internal/tmux"
	"github.com/sadmachine/asanamux/internal/workflow"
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
	deps        Deps
	sym         symbolSet
	st          state.State
	views       map[string]workflow.View
	repos       map[string][]gitfacts.Repo
	dirty       map[string]bool // tickets whose worktree has uncommitted changes
	agents      map[string]agentsrc.Row
	prs         []prs.PR
	panes       map[string]tmux.PaneInfo
	rows        []Row
	cursor      int
	offset      int // first visible line above Waiting
	expanded    map[string]bool
	filter      string          // shows only tickets whose title or ID holds it
	active      string          // ticket owning the visible panes
	previous    string          // the ticket active before it, for last_ticket
	shown       string          // pane in the work slot
	reader      tmux.WindowPane // excludes saved draft editors
	description tmux.WindowPane
	previewSize string
	summary     map[string]string // ticket ID -> parked summary pane
	hunk        map[string]hunkPane
	// visit counts ticket switches; restoreVisit is the last one whose
	// suspended panes were scheduled to start again.
	visit, restoreVisit int
	sweeping            bool
	placeholder         map[string]string // the text last drawn in the shown placeholder
	status              string            // what the last action said
	// refreshErr is the last refresh's first error, shown while status is
	// empty and cleared by a refresh without errors.
	refreshErr              string
	lastSlow                time.Time
	width                   int
	height                  int
	dialog                  dialog
	zoomed                  bool // the open dialog zoomed the sidebar
	inbox                   []candidate
	inboxOpen, inboxLoading bool
	inboxErr                string
	waitingOpen             bool
	closed                  map[string]bool // group headers folded shut, by name
	waitingOffset           int             // first visible line below the Waiting header
	// startingFeedback names the ticket whose initial comment lookup is running.
	startingFeedback string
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
	// spin is the working glyphs' animation frame; spinning while its timer runs.
	spin     int
	spinning bool
	// selBg is the selected row's background, for a dark or light terminal.
	selBg string
	// chrome is the tmux status line and pane titles last set.
	chrome chrome
	// server is the tmux server ID; prev is the status file found at
	// startup (prevOK when it read cleanly).
	server string
	prev   status.File
	prevOK bool
	// restarted is set when tmux restarted since the previous status, until
	// the first snapshot offers to resume the chats that were running.
	restarted bool
	// since is when each ticket's sinceKey last changed.
	since    map[string]time.Time
	sinceKey map[string]string
	// published is the last status written, at publishedAt.
	published   status.File
	publishedAt time.Time
}

var paneAlive = tmux.PaneInfo{Session: tmux.Park}

func bgctx() context.Context { return context.Background() }

type tickMsg struct{ gen int }

type spinMsg struct{}

// spinEvery is how often working glyphs move.
const spinEvery = 150 * time.Millisecond

// New returns a sidebar model; Init starts its refresh loop.
func New(d Deps) *Model {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Model{deps: d, visit: 1, sym: configSymbols(d.Cfg), lastCleanup: d.Now(), views: map[string]workflow.View{}, expanded: map[string]bool{}, closed: map[string]bool{}, summary: map[string]string{}, hunk: map[string]hunkPane{},
		panes: map[string]tmux.PaneInfo{}, agents: map[string]agentsrc.Row{}, since: map[string]time.Time{}, sinceKey: map[string]string{}, width: 36, height: 40, selBg: selDark}
}

// Init starts the refresh loop. The first snapshot identifies the visible panes.
func (m *Model) Init() tea.Cmd {
	m.loadStatus()
	return tea.Batch(m.refresh(), tea.RequestBackgroundColor)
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
	return func() tea.Msg {
		s := d.snapshot(context.Background(), slow, prev)
		// A sidebar can survive its tmux pane. Stop polling shared state
		// once tmux confirms the pane is gone.
		if pane, ok := s.panes[d.SidebarPane]; s.panes != nil && (!ok || pane.Dead) {
			return tea.Quit()
		}
		return s
	}
}

// apply takes in a refresh's results and rebuilds the rows, keeping the
// cursor on the same row.
func (m *Model) apply(s snapshotMsg) {
	m.st, m.repos, m.dirty, m.agents, m.prs = s.state, s.repos, s.dirty, s.agents, s.prs
	if s.panes != nil {
		m.panes = s.panes
		m.syncDescription()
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
		m.views[t.ID] = m.ticketView(t)
	}
	m.rebuild()
}

func (m *Model) ticketView(t state.Ticket) workflow.View {
	return workflow.Evaluate(m.deps.profile(t), t, workflow.Facts{Repos: m.repos[t.ID], PRs: m.prs, Agents: m.agents})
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
	m.rebuildAt(cur)
}

// rebuildAt reveals the requested row when it is present.
func (m *Model) rebuildAt(cur Row) {
	old := m.cursor
	tickets := m.matching()
	var collapsed []workflow.Group
	for g, name := range groupNames {
		if m.closed[name] {
			collapsed = append(collapsed, g)
		}
	}
	build := func(focus string) []Row {
		return append(m.inboxRows(), buildRows(tickets, m.views, m.expanded, m.repos, focus, m.waitingOpen, collapsed...)...)
	}
	m.rows = build(cur.TicketID)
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
	if cur == (Row{}) && len(m.rows) > 1 && m.rows[0].inboxHeader() {
		m.cursor = 1
	}
	m.move(0)
	// Start on the first ticket, as before headers were selectable.
	if cur == (Row{}) && m.onHeader() && m.headerOpen(m.rows[m.cursor]) && m.cursor+1 < len(m.rows) {
		m.cursor++
	}
	if r, ok := m.selected(); ok && r.TicketID != cur.TicketID {
		// The fallback row is a different ticket. Its tree starts below it.
		m.rows = build(r.TicketID)
	}
}

// matching lists the tickets the filter lets through, all of them when it
// is empty. It matches the title or ID, ignoring case.
func (m *Model) matching() []state.Ticket {
	if m.filter == "" {
		return m.st.Tickets
	}
	f := strings.ToLower(m.filter)
	var out []state.Ticket
	for _, t := range m.st.Tickets {
		if strings.Contains(strings.ToLower(t.Title), f) || strings.Contains(strings.ToLower(t.ID), f) {
			out = append(out, t)
		}
	}
	return out
}

// move steps the cursor one row up (-1) or down (1), skipping static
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
	m.moveTo(delta, selectable)
}

func (m *Model) moveTicket(delta int) {
	current, _ := m.selected()
	m.moveTo(delta, func(r Row) bool {
		return r.Kind == TicketRow && r.TicketID != current.TicketID
	})
}

func (m *Model) moveTo(delta int, match func(Row) bool) {
	for i := m.cursor + delta; i >= 0 && i < len(m.rows); i += delta {
		if match(m.rows[i]) {
			old := m.rows[m.cursor].TicketID
			m.cursor = i
			if m.rows[i].TicketID != old {
				m.rebuild()
				// Each removed tree row occupied one line above the new
				// selection. Keep its screen position when space permits.
				if delta > 0 && m.cursor < i {
					offset := &m.offset
					if m.views[old].Group == workflow.Waiting {
						offset = &m.waitingOffset
					}
					*offset = max(0, *offset-(i-m.cursor))
				}
			}
			return
		}
	}
}

// Update handles keys, refresh results, and the refresh timer, then brings
// the tmux status line and pane titles up to date.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	after, _ := m.selected()
	if !m.zoomed && after.TicketID != m.active {
		m.switchTicket(after.TicketID)
	}
	m.drawPlaceholder()
	m.syncChrome()
	if restore := m.scheduleRestore(); restore != nil {
		cmd = tea.Batch(cmd, restore)
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		if !msg.IsDark() {
			m.selBg = selLight
		}
	case spinMsg:
		m.spin++
		m.spinning = false
		return m, m.animate()
	case feedbackMsg:
		m.startWait(msg)
	case snapshotMsg:
		m.refreshing = false
		m.apply(msg)
		m.settleRestores()
		m.offerResume()
		m.selectPending()
		next := m.selectNext()
		m.publishStatus()
		if m.shown == "" && msg.panes != nil {
			m.findWork()
		}
		var inbox, sweep, closing tea.Cmd
		if msg.slow {
			inbox, sweep, closing = m.refreshInbox(), m.sweep(), m.closePanes()
		}
		poll := tea.Batch(m.pollSteps(msg.slow), m.animate(), inbox, sweep, closing, next)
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
	case restoreMsg:
		return m, m.restoreVisible(msg.visit)
	case checkRestoreMsg:
		return m, m.refresh()
	case suspendedMsg:
		m.sweeping = false
		if msg.err != nil {
			m.status = "suspend: " + msg.err.Error()
		}
		if msg.count > 0 {
			return m, m.refresh()
		}
	case panesClosedMsg:
		if msg.err != nil {
			m.status = "closing unused panes: " + msg.err.Error()
		}
		if msg.count > 0 {
			return m, m.refresh()
		}
	case notePastedMsg:
		if !m.fail(msg.err) {
			m.status = "note pasted into the fix chat; send it there"
		}
		return m, m.refresh()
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
		return m, tea.Batch(m.refresh(), m.closePanes())
	case archivedMsg:
		return m, m.archived(msg)
	case sessionsMsg:
		if m.dialog == msg.dialog {
			if msg.err != nil {
				msg.dialog.message = msg.err.Error()
			} else {
				msg.dialog.rows = msg.rows
				msg.dialog.message = "No linked chats"
			}
		}
	case inboxMsg:
		m.inboxLoading = false
		if msg.err != nil {
			m.inboxErr = msg.err.Error()
		} else {
			m.inbox = msg.items
			m.inboxErr = ""
		}
		m.rebuild()
	case addedMsg:
		if m.dialog == msg.dialog {
			if msg.err != nil {
				msg.dialog.busy = false
				msg.dialog.problem = msg.err.Error()
				return m, nil
			}
			m.closeDialog()
		}
		return m, m.refresh()
	case chatStartedMsg:
		return m, m.chatStarted(msg)
	case tea.PasteMsg:
		if p, ok := m.dialog.(paster); ok {
			p.paste(m, msg.Content)
		}
	case tea.KeyPressMsg:
		if m.dialog != nil {
			return m, m.dialog.handle(m, msg)
		}
		return m, m.key(msg.String())
	}
	return m, nil
}

// selectPending runs only in the sidebar. Leave dialogs undisturbed and
// never clear a newer request that arrived while gathering this snapshot.
func (m *Model) selectPending() {
	id := m.st.PendingSelection
	if id == "" || m.dialog != nil {
		return
	}
	st, err := m.deps.Store.Update(func(s *state.State) error {
		if s.PendingSelection == id {
			s.PendingSelection = ""
		}
		return nil
	})
	if m.fail(err) || st.PendingSelection != "" {
		return
	}
	m.st.PendingSelection = ""
	if t := st.Ticket(id); t == nil || t.Archived {
		return
	}
	m.reveal(id)
}

// reveal selects ticket id, clearing a filter that hides it and opening its
// section.
func (m *Model) reveal(id string) {
	if m.filter != "" && !slices.ContainsFunc(m.matching(), func(t state.Ticket) bool { return t.ID == id }) {
		m.filter = ""
	}
	if g := m.views[id].Group; g == workflow.Waiting {
		m.waitingOpen = true
	} else {
		delete(m.closed, groupNames[g])
	}
	m.rebuildAt(Row{Kind: TicketRow, TicketID: id})
}

// selectNext answers `asanamux next` once no dialog is open: it shows the
// Needs-you ticket after the active one, wrapping around.
func (m *Model) selectNext() tea.Cmd {
	if !m.st.PendingNext || m.dialog != nil {
		return nil
	}
	_, err := m.deps.Store.Update(func(s *state.State) error { s.PendingNext = false; return nil })
	if m.fail(err) {
		return nil
	}
	m.st.PendingNext = false
	var needs []string
	for _, t := range m.st.Tickets {
		if !t.Archived && m.views[t.ID].Group == workflow.NeedsYou {
			needs = append(needs, t.ID)
		}
	}
	if len(needs) == 0 {
		m.status = "Nothing needs you"
		return nil
	}
	id := needs[(slices.Index(needs, m.active)+1)%len(needs)]
	m.reveal(id)
	if id != m.active {
		m.switchTicket(id)
	}
	// Going to a ticket is browsing, which never resumes a chat.
	if t := m.ticket(id); t != nil {
		if c := m.chat(t, m.attention(t).chat); c != nil && m.chatSuspended(*c) {
			m.showFocused(c.Pane)
			return nil
		}
	}
	return m.show(Row{Kind: TicketRow, TicketID: id})
}

// animate keeps the working glyphs moving while anything works.
func (m *Model) animate() tea.Cmd {
	if m.spinning || !m.anyWorking() {
		return nil
	}
	m.spinning = true
	return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} })
}

// anyWorking reports whether a shown ticket has a working agent or a running
// step.
func (m *Model) anyWorking() bool {
	for _, t := range m.st.Tickets {
		if !t.Archived && m.views[t.ID].Group == workflow.Working {
			return true
		}
	}
	for _, a := range m.agents {
		if a.State == agentsrc.Working {
			return true
		}
	}
	return false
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

// collapseReview returns an explicitly expanded ticket to its focused
// layout, which hides completed commits but keeps the steps visible.
func (m *Model) collapseReview(r Row) bool {
	if !m.expanded[r.TicketID] || !slices.ContainsFunc(m.rows, func(row Row) bool {
		return row.TicketID == r.TicketID && row.Kind == CommitRow
	}) {
		return false
	}
	for _, step := range m.views[r.TicketID].Steps {
		if step.Type != config.StepReview || step.Status != workflow.Done || step.Hidden {
			continue
		}
		delete(m.expanded, r.TicketID)
		if r.Kind == CommitRow {
			r = Row{Kind: StepRow, TicketID: r.TicketID, StepKey: step.Key}
		}
		m.rebuildAt(r)
		return true
	}
	return false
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
		open := k == "right" || k == "l"
		if m.onHeader() {
			return m.setHeaderOpen(open)
		} else if r, ok := m.selected(); ok {
			if !open && m.collapseReview(r) {
				return nil
			}
			m.expanded[r.TicketID] = open
			m.rebuild()
		}
		return nil
	case "ctrl+c":
		return tea.Quit
	}
	m.status = ""
	return m.runAction(m.action(k))
}

// runAction runs the sidebar action named name.
func (m *Model) runAction(name string) tea.Cmd {
	switch name {
	case "prev_ticket":
		m.moveTicket(-1)
	case "next_ticket":
		m.moveTicket(1)
	case "last_ticket":
		if t := m.ticket(m.previous); t == nil || t.Archived {
			m.status = "No previous ticket"
		} else {
			m.reveal(m.previous)
		}
	case "top":
		m.cursor = 0
		m.move(0)
		m.rebuild()
	case "bottom":
		m.cursor = max(0, len(m.rows)-1)
		m.move(0)
		m.rebuild()
		// Focusing the last ticket may have revealed more rows.
		m.cursor = max(0, len(m.rows)-1)
	case "filter":
		m.openDialog(&filterDialog{text: textField{value: m.filter, cursor: len(m.filter)}})
	case "show":
		if m.onHeader() {
			return m.setHeaderOpen(!m.headerOpen(m.rows[m.cursor]))
		} else if item := m.candidate(); item != nil {
			d := &addDialog{item: *item}
			d.repo.insert(m.deps.Cfg.Inbox.Repo)
			m.openDialog(d)
		} else if r, ok := m.selected(); ok {
			return m.show(r)
		}
	case "ticket":
		if m.fail(m.syncReader()) {
			return nil
		}
		r, _ := m.selected()
		id := r.TicketID
		if item := m.candidate(); item != nil {
			id = item.ID
		}
		open := m.reader
		if open.ID != "" {
			if m.fail(m.deps.Tmux.Kill(bgctx(), open.ID)) {
				return nil
			}
			m.reader = tmux.WindowPane{}
		}
		// Inbox rows share one work pane, so the open reader may show
		// another ticket; T then replaces it.
		if id != "" && id != open.ReaderTicket {
			if err := m.openTicket(id, false); err != nil {
				m.openDialog(ticketError(err.Error()))
			}
		}
	case "sessions":
		if r, ok := m.selected(); ok {
			return m.openSessions(r.TicketID)
		}
	case "chat":
		if r, ok := m.selected(); ok {
			m.openChatDialog(r.TicketID)
		}
	case "description":
		m.expandDescription()
	case "review", "reviewed", "next_commit", "prev_commit", "note":
		return m.reviewKey(name)
	case "next":
		if r, ok := m.selected(); ok {
			return m.nextStep(r)
		}
	case "mark":
		if r, ok := m.selected(); ok && r.Kind == StepRow {
			sv, _, _ := m.stepView(r.TicketID, r.StepKey)
			m.openDialog(&markDialog{ticketID: r.TicketID, key: r.StepKey, status: string(sv.Status)})
		}
	case "feedback":
		if r, ok := m.selected(); ok {
			return m.toggleFeedback(r.TicketID)
		}
	case "acknowledge":
		if r, ok := m.selected(); ok {
			m.acknowledgeReply(r.TicketID)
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
	case "palette":
		m.openPalette()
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

// syncReader forgets a reader closed or moved out of the sidebar window
// since the last snapshot. Never replace a draft editor or a work pane.
func (m *Model) syncReader() error {
	if m.reader.ID == "" {
		return nil
	}
	panes, err := m.deps.Tmux.WindowPanes(bgctx(), m.deps.SidebarPane)
	if err == nil && !slices.Contains(panes, m.reader) {
		m.reader = tmux.WindowPane{}
	}
	return err
}

func (m *Model) draftReader(id string, parked bool) (string, error) {
	if err := m.syncPanes(); err != nil {
		return "", err
	}
	for pane, info := range m.panes {
		if info.Dead || info.ReaderTicket != id {
			continue
		}
		if parked {
			if info.Session == tmux.Park && info.Owner == "split/"+id {
				return pane, nil
			}
		} else if info.Session == tmux.Main && info.Window == m.panes[m.deps.SidebarPane].Window {
			return pane, nil
		}
	}
	return "", nil
}

func (m *Model) openTicket(id string, comment bool) error {
	spec, err := suspend.TicketSpec(m.deps.Cfg, id, comment)
	if err != nil {
		return err
	}
	ctx, client := bgctx(), m.deps.Tmux
	park := comment && id != m.active
	var pane string
	if comment {
		pane, err = m.draftReader(id, park)
		if err != nil {
			return err
		}
		if pane != "" {
			// Clear the toggle marker before T can close a draft editor.
			if err := client.SetOptions(ctx, tmux.Option{Flags: "-p", Target: pane, Name: tmux.ReaderOption, Value: ""}); err != nil {
				return err
			}
			if m.reader.ID == pane {
				m.reader = tmux.WindowPane{}
			}
			if park {
				_, err := m.suspender().NewDraft(ctx, pane, id)
				return err
			}
			if err := client.Respawn(ctx, pane, spec); err != nil {
				return err
			}
			// The reader may have been suspended or on its way back.
			if err := client.Awake(ctx, pane, tmux.KindDraft); err != nil {
				return err
			}
			if err := client.SetOptions(ctx, tmux.PaneOption(pane, tmux.KindOption, tmux.KindDraft), tmux.PaneOption(pane, tmux.TicketOption, id)); err != nil {
				return err
			}
			return client.Focus(ctx, pane)
		}
	}
	if park {
		pane, err = m.suspender().NewDraft(ctx, "", id)
	} else {
		if m.shown == "" {
			return errors.New("Open a work pane with Enter first.")
		}
		pane, err = client.Split(ctx, m.shown, 0, spec)
		if err == nil && !comment {
			m.fail(client.Focus(ctx, m.deps.SidebarPane))
		}
	}
	if err != nil {
		return err
	}
	title := " " + titleText(strings.TrimPrefix(ShortID(id), "·")) + tt("fg=colour8", " › ") + "ticket "
	kind := tmux.KindReader
	if comment {
		kind = tmux.KindDraft
	}
	opts := []tmux.Option{{Flags: "-p", Target: pane, Name: titleOption, Value: title},
		tmux.PaneOption(pane, tmux.KindOption, kind), tmux.PaneOption(pane, tmux.TicketOption, id)}
	if park {
		opts = append(opts, owner(pane, "split/"+id), tmux.Option{Flags: "-p", Target: pane, Name: "remain-on-exit", Value: "off"})
	}
	if !comment {
		m.reader = tmux.WindowPane{ID: pane, ReaderTicket: id}
		opts = append(opts, tmux.Option{Flags: "-p", Target: pane, Name: tmux.ReaderOption, Value: id})
	}
	return client.SetOptions(ctx, opts...)
}

func (m *Model) onHeader() bool {
	return m.cursor < len(m.rows) && m.rows[m.cursor].Kind == GroupHeader
}

func (m *Model) headerOpen(r Row) bool {
	if r.inboxHeader() {
		return m.inboxOpen
	}
	if r.waitingHeader() {
		return m.waitingOpen
	}
	return !m.closed[r.Text]
}

func (m *Model) setHeaderOpen(open bool) tea.Cmd {
	var cmd tea.Cmd
	if m.rows[m.cursor].inboxHeader() {
		m.inboxOpen = open
		if open {
			cmd = m.refreshInbox()
		}
	} else if m.rows[m.cursor].waitingHeader() {
		m.waitingOpen = open
	} else {
		m.closed[m.rows[m.cursor].Text] = !open
	}
	m.rebuild()
	return cmd
}

// selected returns only rows that support ticket actions.
func (m *Model) selected() (Row, bool) {
	if m.cursor < len(m.rows) && m.rows[m.cursor].TicketID != "" && selectable(m.rows[m.cursor]) {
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
// own pane, else the ticket's summary pane, which keeps focus here. A commit opens in Hunk, and a
// suspended chat, or a stopped one that can resume, is resumed.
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
	if r.Kind == TicketRow {
		if id := m.attention(t).chat; id != "" {
			r = Row{Kind: ChatRow, TicketID: t.ID, ChatID: id}
		}
	}
	if r.Kind == ChatRow {
		if c := m.chat(t, r.ChatID); c != nil {
			if m.chatSuspended(*c) {
				return m.resumeChat(t.ID, c.ID)
			} else if m.alive(c.Pane) {
				m.showFocused(c.Pane)
				return nil
			} else if m.resumable(*c) {
				return m.resumeChat(t.ID, c.ID)
			}
		}
	}
	// The summary takes no keys, so focus stays here, where its keys work.
	if target := m.summaryPane(t.ID); target != "" {
		m.display(target)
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
	return chat.CanResume(c, m.deps.Cfg)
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
	argv := []string{m.deps.Self, "summary"}
	if id != "" {
		argv = append(argv, id)
	}
	p, err := m.deps.Tmux.NewParkedPane(ctx, tmux.PaneSpec{Dir: home, Argv: argv})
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
func (m *Model) syncPanes() error {
	panes, err := m.deps.Tmux.Panes(bgctx())
	if err == nil {
		m.panes = panes
	}
	return err
}

// display swaps pane into the work slot, recreating the slot when its pane
// is gone (tmux restarted, or the pane was killed). A summary swapped out is
// closed, since it would keep reading git while parked.
func (m *Model) display(pane string) {
	if pane == m.shown {
		return
	}
	if !m.fail(m.syncPanes()) {
		m.swapWork(pane, m.active)
	}
}

// swapWork uses the fresh pane snapshot from display or switchTicket.
func (m *Model) swapWork(pane, ticket string) {
	ctx := bgctx()
	if _, ok := m.panes[m.shown]; !ok || m.shown == "" {
		m.closeDescription()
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
	m.closeDescription()
	old := m.shown
	m.shown = pane
	m.rememberWork(ticket, pane)
	if m.panes[old].Summary {
		_ = m.deps.Tmux.Kill(ctx, old)
	}
	for id, p := range m.summary {
		if p == old {
			delete(m.summary, id)
		}
	}
}
