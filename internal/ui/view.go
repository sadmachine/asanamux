package ui

import (
	"cmp"
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/review"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// line is one drawn sidebar line and the row it belongs to (-1 for none).
type line struct {
	text string
	row  int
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
	// The keys for the selected row are in the tmux status line; the
	// sidebar's last line is kept for what the last action said.
	var foot []string
	inboxErr := ""
	if m.inboxOpen {
		inboxErr = m.inboxErr
	}
	if msg := cmp.Or(m.status, inboxErr, m.refreshErr); msg != "" {
		foot = append(foot, warn.Render(" "+truncate(msg, m.width-1)))
	}
	if box := m.inlineView(); box != "" {
		foot = append(foot, strings.Split(box, "\n")...)
	}
	room := max(1, m.height-len(foot))
	lines := m.lines()
	if len(lines) == 0 {
		return strings.Join(append([]string{m.emptyView(room)}, foot...), "\n")
	}
	var pinned []string
	if room > 1 && m.rows[0].inboxHeader() {
		pinned = []string{lines[0].text}
		lines = lines[1:]
		room--
	}
	shown := make([]string, room)
	i := slices.IndexFunc(lines, func(l line) bool { return l.row >= 0 && m.rows[l.row].waitingHeader() })
	if i >= 0 && room > 1 {
		// Waiting grows upward into unused space. When both lists are
		// long, share the sidebar and scroll each independently.
		header, waiting := lines[i], lines[i+1:]
		lines = lines[:i]
		height := max(room-i, (room+1)/2)
		// Keep room for the gap and a two-line ticket in the focused section.
		if m.cursor > header.row {
			height = max(height, min(room, 4))
		} else if m.cursor < header.row {
			height = min(height, max(1, room-2))
		}
		room -= min(height, 1+len(waiting))
		shown[room] = header.text
		body := shown[room+1:]
		m.waitingOffset = m.drawLines(body, waiting, m.waitingOffset)
	}
	m.offset = m.drawLines(shown[:room], lines, m.offset)
	return strings.Join(append(append(pinned, shown...), foot...), "\n")
}

// lines draws every row; the selected row's lines get the selection bar and
// background.
func (m *Model) lines() []line {
	var out []line
	for i, r := range m.rows {
		if i > 0 {
			// Gaps, not rules, part sections and tickets, so only section
			// headers draw lines.
			switch {
			case r.Kind == GroupHeader:
				if !r.waitingHeader() && !m.rows[i-1].inboxHeader() {
					out = append(out, line{row: -1})
				}
			case r.Kind == TicketRow || m.rows[i-1].Kind == GroupHeader:
				out = append(out, line{m.gutter(r), -1})
			}
		}
		sel := i == m.cursor && selectable(r)
		for _, text := range m.renderRow(r, sel) {
			text = truncate(text, m.width)
			if sel {
				text = onBackground(text, m.selBg, m.width)
			}
			out = append(out, line{text, i})
		}
	}
	return out
}

func (m *Model) drawLines(dst []string, lines []line, offset int) int {
	start := m.scrollOffset(lines, len(dst), offset)
	for i, l := range lines[start:min(len(lines), start+len(dst))] {
		dst[i] = l.text
	}
	return start
}

// Keep the selected row and its group header visible when they fit.
func (m *Model) scrollOffset(lines []line, room, offset int) int {
	if room == 0 {
		return 0
	}
	offset = min(offset, max(0, len(lines)-room))
	first, last := -1, -1
	for i, l := range lines {
		if l.row == m.cursor {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return offset
	}
	if last-first >= room {
		return first
	}
	if r := lines[first].row; r > 0 && m.rows[r-1].Kind == GroupHeader {
		// Back past the gap to the header, when it is in this list.
		for first > 0 && lines[first].row != r-1 {
			first--
		}
	}
	return max(min(offset, first), last-room+1)
}

// emptyView fills room lines with how to hand a ticket over, or, when the
// filter hides every ticket, how to clear it.
func (m *Model) emptyView(room int) string {
	w := max(10, m.width-4)
	msg := []string{
		bold.Render("No tickets yet"),
		"",
		muted.Width(w).Align(lipgloss.Center).Render("Send a ticket from your tracker or run"),
		working.Render(truncate("asanamux add --id …", w)),
	}
	if m.filter != "" {
		msg = []string{
			bold.Render("No tickets match"),
			"",
			working.Render(truncate("/"+m.filter, w)),
			muted.Width(w).Align(lipgloss.Center).Render("Press " + m.keys("filter") + ", then esc to clear the filter."),
		}
	}
	body := lipgloss.NewStyle().Width(m.width).Align(lipgloss.Center).Render(strings.Join(msg, "\n"))
	top := max(0, (room-lipgloss.Height(body))/3)
	return lipgloss.NewStyle().Height(room).MaxHeight(room).Render(strings.Repeat("\n", top) + body)
}

// sectionColor is the ANSI color of the section named name.
func sectionColor(name string) color.Color {
	return lipgloss.Color(cmp.Or(sectionColors[name], "14"))
}

// gutter is the bar in the section's color that leads every line of a row
// under a section header, so each section reads as one block.
func (m *Model) gutter(r Row) string {
	name := ""
	switch {
	case r.Kind == CandidateRow:
		name = "Inbox"
	case r.Kind != GroupHeader && r.TicketID != "":
		name = groupNames[m.views[r.TicketID].Group]
	default:
		return " "
	}
	return lipgloss.NewStyle().Foreground(sectionColor(name)).Render(m.sym.gutter)
}

// renderRow draws row r as one or more lines.
func (m *Model) renderRow(r Row, sel bool) []string {
	mark := m.gutter(r)
	if sel {
		mark = accent.Render(m.sym.marker)
	}
	switch r.Kind {
	case GroupHeader:
		// A filled band in the section's color, so headers never read as
		// ticket text or dividers.
		fg := lipgloss.NewStyle().Foreground(sectionColor(r.Text))
		band := lipgloss.NewStyle().Background(sectionColor(r.Text)).Foreground(lipgloss.Color("0")).Bold(true)
		prefix := "+ "
		if m.headerOpen(r) {
			prefix = "- "
		}
		count := fmt.Sprint(r.Count)
		if r.inboxHeader() {
			if m.inboxLoading {
				count += "…"
			} else if m.inboxErr != "" {
				count += " !"
			}
		}
		head := mark + fg.Render(prefix) + band.Render(" "+strings.ToUpper(r.Text)+" "+count+" ") + " "
		return []string{head + fg.Render(strings.Repeat(m.sym.sectionRule, max(0, m.width-lipgloss.Width(head))))}
	case CandidateRow:
		return []string{mark + " " + muted.Render(ShortID(r.Text)) + " " + r.candidate.Title}
	case TicketRow:
		return m.renderTicket(r.TicketID, mark, sel)
	case ChatsHeader:
		return []string{m.gutter(r) + m.treeStep(r) + " " + muted.Render("· chats")}
	case StepRow:
		left, right := m.renderStep(r)
		return []string{m.spread(mark+m.treeStep(r)+" "+left, right)}
	case ChatRow:
		left, right := m.renderChat(r)
		return []string{m.spread(mark+m.treeNested(r)+" "+left, right)}
	case CommitRow:
		left, right := m.renderCommit(r)
		return []string{m.spread(mark+m.treeNested(r)+" "+left, right)}
	}
	return nil
}

// treeStep is a step's tree line: a branch, or the last branch.
func (m *Model) treeStep(r Row) string {
	if r.Last {
		return border.Render(m.sym.last)
	}
	return border.Render(m.sym.branch)
}

// treeNested is the tree line of an entry under a step: the step's line
// carried down past it, then the entry's own branch.
func (m *Model) treeNested(r Row) string {
	pipe := m.sym.pipe
	if r.UnderLast {
		pipe = " "
	}
	return border.Render(pipe+" ") + m.treeStep(r)
}

// spread lays left at the start and right at the end of a sidebar line,
// cutting left to make room. A right part that cannot fit is dropped.
func (m *Model) spread(left, right string) string {
	if right == "" {
		return left
	}
	room := m.width - lipgloss.Width(right) - 1
	if room < 8 {
		return left
	}
	left = truncate(left, room)
	return left + strings.Repeat(" ", max(1, m.width-lipgloss.Width(left)-lipgloss.Width(right))) + right
}

// attention is why a ticket is where it is: the glyph that leads its row,
// the line under its title, and the action that answers it.
type attention struct {
	glyph   string
	text    string
	elapsed string
	action  string // a key action name, or ""
	chat    string // the chat enter opens instead of the summary, if any
}

// attention reads a ticket's state into the reason its row shows.
func (m *Model) attention(t *state.Ticket) attention {
	v := m.views[t.ID]
	if f := t.Feedback; f != nil {
		if f.Reply != "" {
			return attention{glyph: warn.Render(m.sym.draft), text: warn.Render("Reply from " + f.Reply), action: "ticket"}
		}
		return attention{glyph: muted.Render(m.sym.draft), text: muted.Render("Waiting " + Age(m.deps.Now().Sub(f.Since))), action: "feedback"}
	}
	for _, s := range v.Steps {
		if s.MRFailed() {
			return attention{glyph: errStyle.Render(m.sym.failed), text: errStyle.Render(s.Key + " " + s.Detail)}
		}
		if s.Status == workflow.Failed {
			return attention{glyph: errStyle.Render(m.sym.failed), text: errStyle.Render(s.Key + " failed"), action: "next"}
		}
	}
	idle := -1
	for i, c := range t.Chats {
		if !m.alive(c.Pane) {
			continue
		}
		switch m.agents[c.ID].State {
		case agentsrc.Waiting:
			return attention{glyph: warn.Render(m.sym.states["waiting"]), text: warn.Render(chatName(c)+" waiting") + muted.Render(" · "+c.Kind), action: "show", chat: c.ID}
		case agentsrc.Idle, agentsrc.Completed:
			idle = i
		}
	}
	if v.Unreviewed > 0 && slices.ContainsFunc(v.Steps, func(s workflow.StepView) bool {
		return s.Type == config.StepReview && s.Status == workflow.Available && t.Steps[s.Key].Status == state.StatusDone
	}) {
		return attention{glyph: warn.Render(m.sym.next), text: warn.Render(workflow.Count(v.Unreviewed, "new commit") + " to review"), action: "review"}
	}
	if t.Draft {
		return attention{glyph: viewing.Render(m.sym.draft), text: viewing.Render("comment draft ready"), action: "ticket"}
	}
	for _, s := range v.Steps {
		if s.Key == v.Stage && s.Blocked != "" {
			return attention{glyph: warn.Render(m.sym.pending), text: warn.Render(s.Key + " · " + s.Blocked), action: "next"}
		}
	}
	if idle >= 0 && v.Group == workflow.NeedsYou {
		c := t.Chats[idle]
		state := m.agents[c.ID].State
		return attention{glyph: warn.Render(m.sym.states[state]), text: warn.Render(chatName(c)+" "+state) + muted.Render(" · "+c.Kind), action: "show", chat: c.ID}
	}
	switch v.Group {
	case workflow.Working, workflow.Waiting:
		return m.workingAttention(t, v)
	case workflow.DoneGroup:
		return attention{glyph: okStyle.Render(m.sym.done)}
	}
	for _, r := range v.Reasons {
		if strings.Contains(r, "unpushed") && v.Stage == "" {
			return attention{glyph: warn.Render(m.sym.states["waiting"]), text: warn.Render(r)}
		}
	}
	for _, s := range v.Steps {
		if s.Key != v.Stage {
			continue
		}
		switch {
		case s.Type == config.StepChat:
			return attention{glyph: accent.Render(m.sym.ready), text: accent.Render(s.Key) + muted.Render(" · start a chat, or mark it done"), action: "chat"}
		case s.Type == config.StepReview:
			return attention{glyph: accent.Render(m.sym.ready), text: accent.Render("review") + muted.Render(" · "+workflow.Count(v.Unreviewed, "commit")+" to read"), action: "review"}
		case s.Status == workflow.Available:
			return attention{glyph: accent.Render(m.sym.ready), text: accent.Render(s.Key) + muted.Render(" · ready to run"), action: "next"}
		}
		return attention{glyph: muted.Render(m.sym.pending), text: muted.Render(s.Key + " · waiting on earlier steps")}
	}
	return attention{glyph: warn.Render(m.sym.states["waiting"])}
}

// runningStep distinguishes passive waits from active work.
func (m *Model) runningStep(s workflow.StepView) (glyph, status string) {
	if s.Waiting() {
		if s.Type == config.StepMR {
			return working.Render(m.sym.waiting), "waiting for merge"
		}
		return working.Render(m.sym.waiting), "waiting"
	}
	return working.Render(m.sym.spinner(m.spin)), "running"
}

func (m *Model) workingAttention(t *state.Ticket, v workflow.View) attention {
	for _, s := range v.Steps {
		if s.Status == workflow.Running && (v.Group == workflow.Waiting || !s.Waiting()) {
			glyph, status := m.runningStep(s)
			text := working.Render(s.Key + " " + status)
			if at := t.Steps[s.Key].Started; !at.IsZero() {
				text += muted.Render(" · " + Age(m.deps.Now().Sub(at)))
			}
			return attention{glyph: glyph, text: text}
		}
	}
	a := attention{glyph: working.Render(m.sym.spinner(m.spin)), text: muted.Render(v.Stage)}
	for _, c := range t.Chats {
		if m.alive(c.Pane) && m.agents[c.ID].State == agentsrc.Working {
			a.text = working.Render(chatName(c)+" working") + muted.Render(" · "+c.Kind)
			if !c.Created.IsZero() {
				a.elapsed = Age(m.deps.Now().Sub(c.Created))
			}
			break
		}
	}
	return a
}

// renderTicket draws a ticket's title line and, unless it is done, the
// line saying why it is here with the key that answers it.
func (m *Model) renderTicket(id, mark string, sel bool) []string {
	t := m.ticket(id)
	v := m.views[id]
	a := m.attention(t)
	title := t.Title
	switch {
	case v.Group == workflow.DoneGroup:
		title = muted.Render(title)
	case sel:
		title = bold.Render(title)
	}
	tag := muted.Render(ShortID(t.ID))
	if m.dirty[t.ID] {
		tag = warn.Render(m.sym.dirty) + " " + tag
	}
	head := m.spread(mark+a.glyph+" "+title, tag)
	if v.Group == workflow.DoneGroup {
		return []string{head}
	}
	text := m.pipeline(v)
	if a.text != "" {
		text += " " + a.text
	}
	if len(v.Labels) > 0 {
		text += muted.Render(" · " + strings.Join(v.Labels, " + "))
	}
	right := ""
	if k := m.firstKey(a.action); k != "" {
		right = chip.Render(" " + m.sym.key(k) + " ")
	} else if a.elapsed != "" {
		right = muted.Render(a.elapsed)
	}
	// On the right, so a long reason cannot push it out of sight.
	if at, ok := m.since[id]; ok && v.Group == workflow.NeedsYou {
		right = strings.TrimSpace(muted.Render(Age(m.deps.Now().Sub(at))) + " " + right)
	}
	return []string{head, m.spread(mark+"  "+text, right)}
}

// pipeline draws one cell per visible step: done, the current stage,
// failed, or still to come.
func (m *Model) pipeline(v workflow.View) string {
	var b strings.Builder
	for _, s := range v.Steps {
		if s.Hidden {
			continue
		}
		switch {
		case s.Status == workflow.Failed || s.MRFailed():
			b.WriteString(errStyle.Render(m.sym.full))
		case s.Status == workflow.Done || s.Status == workflow.Skipped:
			b.WriteString(okStyle.Render(m.sym.full))
		case s.Key == v.Stage:
			b.WriteString(accent.Render(m.sym.full))
		default:
			b.WriteString(border.Render(m.sym.empty))
		}
	}
	return b.String()
}

// renderStep is a step's marker and name, with its progress, time, or type
// at the right.
func (m *Model) renderStep(r Row) (string, string) {
	for _, sv := range m.views[r.TicketID].Steps {
		if sv.Key == r.StepKey {
			glyph, name, right := m.stepLook(m.ticket(r.TicketID), sv)
			return glyph + " " + name, right
		}
	}
	return "", ""
}

// stepLook is a step's styled marker and name, and its progress, time, or
// type.
func (m *Model) stepLook(t *state.Ticket, s workflow.StepView) (glyph, name, right string) {
	if s.MRFailed() {
		return errStyle.Render(m.sym.failed), errStyle.Render(s.Key), errStyle.Render(s.Detail)
	}
	glyph, name = muted.Render(m.sym.pending), muted.Render(s.Key)
	switch s.Status {
	case workflow.Done:
		glyph, name = okStyle.Render(m.sym.done), s.Key
	case workflow.Available:
		glyph, name = accent.Render(m.sym.ready), accent.Render(s.Key)
	case workflow.Running:
		glyph, _ = m.runningStep(s)
		name = working.Render(s.Key)
		if at := t.Steps[s.Key].Started; !at.IsZero() {
			right = working.Render(Age(m.deps.Now().Sub(at)))
		}
	case workflow.Failed:
		glyph, name = errStyle.Render(m.sym.failed), errStyle.Render(s.Key)
	case workflow.Skipped:
		glyph, name = muted.Render(m.sym.skipped), struck.Render(s.Key)
	}
	switch {
	case s.FollowUp:
		glyph = warn.Render(m.sym.states["unknown"])
		right = warn.Render("follow-up")
	case s.Type == config.StepReview && s.Status != workflow.Pending:
		done, total := m.reviewed(t)
		right = m.bar(done, total) + muted.Render(fmt.Sprintf(" %d/%d", done, total))
	case s.Blocked != "":
		right = warn.Render(s.Blocked)
	case s.Detail != "":
		right = muted.Render(s.Detail)
	case right == "" && s.Type != config.StepChat && s.Status != workflow.Done:
		right = muted.Render(s.Type)
	}
	return glyph, name, right
}

// reviewed counts a ticket's reviewed commits and all its commits.
func (m *Model) reviewed(t *state.Ticket) (done, total int) {
	q := review.Queue(m.repos[t.ID], t.Reviewed)
	for _, it := range q {
		if it.Reviewed {
			done++
		}
	}
	return done, len(q)
}

// bar draws n of total as filled cells, at most 5.
func (m *Model) bar(n, total int) string {
	cells := min(total, 5)
	if cells == 0 {
		return ""
	}
	full := n * cells / total
	return okStyle.Render(strings.Repeat(m.sym.full, full)) + border.Render(strings.Repeat(m.sym.empty, cells-full))
}

// renderChat is a chat's marker, name, and state, with its age at the right.
func (m *Model) renderChat(r Row) (string, string) {
	c := m.chat(m.ticket(r.TicketID), r.ChatID)
	marker, text, style := m.chatStatus(*c)
	name := chatName(*c)
	if !r.Nested {
		name = c.Kind + " · " + name
	}
	right := ""
	if !c.Created.IsZero() {
		right = muted.Render(Age(m.deps.Now().Sub(c.Created)))
	}
	return style(marker) + " " + name + " " + style(text), right
}

func (m *Model) chatStatus(c state.Chat) (marker, text string, style func(...string) string) {
	if !m.alive(c.Pane) {
		if m.resumable(c) {
			if c.SessionID == "" {
				return m.sym.states["stopped"], "resume · pick session", warn.Render
			}
			return m.sym.states["stopped"], "stopped · resumable", warn.Render
		}
		return m.sym.states["stopped"], "ended", muted.Render
	}
	switch s := m.agents[c.ID].State; s {
	case agentsrc.Working:
		return m.sym.spinner(m.spin), s, working.Render
	case agentsrc.Waiting, agentsrc.Idle, agentsrc.Completed:
		return m.sym.states[s], s, warn.Render
	}
	return m.sym.states["unknown"], "running", muted.Render
}

// renderCommit is a commit's review mark and subject, with the repo name
// at the right. The next commit to review stands out.
func (m *Model) renderCommit(r Row) (string, string) {
	repo, c, _ := m.commit(r.TicketID, r.SHA)
	subject := c.Subject
	t := m.ticket(r.TicketID)
	right := muted.Render(repoName(t, repo.Rel))
	switch {
	case slices.Contains(t.Reviewed, r.SHA):
		return okStyle.Render(m.sym.done) + " " + struck.Render(subject), right
	case r.SHA == m.nextCommit(t):
		return warn.Render(m.sym.next) + " " + subject, right
	}
	return muted.Render(m.sym.open) + " " + subject, right
}

// nextCommit is the first commit of a ticket's review not yet reviewed.
func (m *Model) nextCommit(t *state.Ticket) string {
	for _, it := range review.Queue(m.repos[t.ID], t.Reviewed) {
		if !it.Reviewed {
			return it.Commit.SHA
		}
	}
	return ""
}

// repoLabel describes the change using the profile's label when available.
func (m *Model) repoLabel(t *state.Ticket, rel string) string {
	for _, l := range m.deps.profile(*t).Labels {
		if ok, _ := filepath.Match(l.Path, rel); ok {
			return l.Label
		}
	}
	return repoName(t, rel)
}

// repoName uses the original repo name for the worktree root.
func repoName(t *state.Ticket, rel string) string {
	if rel == "." || rel == "" {
		if t.Repo == "" {
			return ""
		}
		return filepath.Base(t.Repo)
	}
	return filepath.Base(rel)
}

// chatName is the agent a chat runs, or its kind when it has none.
func chatName(c state.Chat) string { return cmp.Or(c.Provider, c.Kind) }

// Age is a duration as minutes, hours, or days.
func Age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// ShortID keeps the last four characters of a long ticket ID, such as a
// 16-digit Asana GID, whose leading digits every ticket shares.
func ShortID(id string) string {
	r := []rune(id)
	if len(r) <= 5 {
		return id
	}
	return "·" + string(r[len(r)-4:])
}

// truncate cuts s to n cells, ending it with … when cut.
func truncate(s string, n int) string {
	return ansi.Truncate(s, max(0, n), "…")
}

func pad(s string, n int) string {
	if l := lipgloss.Width(s); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}
