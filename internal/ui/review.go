package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/review"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/suspend"
	"github.com/sadmachine/asanamux/internal/tmux"
)

// hunkPane is a ticket's Hunk window, the repo it is open on, and the
// commit it shows.
type hunkPane struct{ pane, repo, sha string }

func (m *Model) reviewKey(action string) tea.Cmd {
	r, ok := m.selected()
	if !ok {
		return nil
	}
	switch action {
	case "review":
		m.openReview(r.TicketID)
	case "reviewed":
		if r.Kind == CommitRow {
			m.toggleReviewed(r.TicketID, r.SHA)
		}
	case "next_commit", "prev_commit":
		m.stepCommit(r, action == "next_commit")
	case "note":
		m.openNote(r.TicketID)
	}
	return nil
}

// commit finds a ticket's commit and the repo holding it.
func (m *Model) commit(ticketID, sha string) (gitfacts.Repo, gitfacts.Commit, bool) {
	for _, r := range m.repos[ticketID] {
		for _, c := range r.Commits {
			if c.SHA == sha {
				return r, c, true
			}
		}
	}
	return gitfacts.Repo{}, gitfacts.Commit{}, false
}

// openCommit shows sha in the ticket's Hunk window, reloading it in place
// when one is already open on the same repo.
func (m *Model) openCommit(ticketID, sha string) {
	repo, _, ok := m.commit(ticketID, sha)
	if !ok {
		return
	}
	ctx := context.Background()
	// The window may have been suspended since the last refresh.
	if m.fail(m.syncPanes()) {
		return
	}
	h := review.Hunk{Run: m.deps.Run}
	hp := m.hunk[ticketID]
	pane := hp.pane
	if !m.alive(pane) || hp.repo != repo.Path {
		pane = m.liveHunk(ctx, ticketID, repo.Path)
	}
	switch info := m.panes[pane]; {
	case pane == "":
		p, err := m.deps.Tmux.NewParkedPane(ctx, suspend.HunkSpec(repo.Path, sha))
		if m.fail(err) {
			return
		}
		pane = p
		m.panes[p] = paneAlive
	case info.Suspended():
		// Restore reads the commit from the pane's tags.
		if m.fail(m.tagHunk(ticketID, pane, repo.Path, sha)) || m.fail(m.suspender().Restore(ctx, pane)) {
			return
		}
	default:
		err := h.Reload(ctx, pane, sha)
		if err != nil && info.Restoring() {
			// Hunk is still starting and has not joined its session list.
			err = m.deps.Tmux.Respawn(ctx, pane, suspend.HunkSpec(repo.Path, sha))
		}
		if m.fail(err) {
			return
		}
	}
	if m.fail(m.tagHunk(ticketID, pane, repo.Path, sha)) {
		return
	}
	m.hunk[ticketID] = hunkPane{pane: pane, repo: repo.Path, sha: sha}
	m.display(pane)
	if m.shown == pane {
		m.showDescription(repo.Path, sha)
	}
	// Close the Hunk window for the other repo only once it is off screen.
	if hp.pane != "" && hp.pane != pane && hp.pane != m.shown {
		_ = m.deps.Tmux.Kill(ctx, hp.pane)
	}
}

// liveHunk returns the pane of a Hunk window already open on repo, such as
// one left from before the sidebar restarted, or "" when there is none. A
// suspended window counts, though Hunk does not list it.
func (m *Model) liveHunk(ctx context.Context, ticketID, repo string) string {
	for pane, info := range m.panes {
		if info.Suspended() && info.Kind == tmux.KindHunk && info.Ticket == ticketID && info.Repo == repo {
			return pane
		}
	}
	list, _ := review.Hunk{Run: m.deps.Run}.Sessions(ctx)
	for _, s := range list {
		owner := m.panes[s.Pane].Owner
		if s.Repo == repo && m.alive(s.Pane) && (owner == "" || owner == "work/"+ticketID || owner == "idle/"+ticketID) {
			return s.Pane
		}
	}
	return ""
}

// openReview opens the ticket's first unreviewed commit, else its first.
func (m *Model) openReview(ticketID string) {
	t := m.ticket(ticketID)
	if t == nil {
		return
	}
	q := review.Queue(m.repos[ticketID], t.Reviewed)
	if len(q) == 0 {
		m.status = "no commits to review"
		return
	}
	pick := q[0]
	for _, it := range q {
		if !it.Reviewed {
			pick = it
			break
		}
	}
	if pick.Reviewed {
		m.expanded[ticketID] = true
	} else if !m.expanded[ticketID] {
		delete(m.expanded, ticketID)
	}
	m.rebuild()
	for i, r := range m.rows {
		if r.Kind == CommitRow && r.TicketID == ticketID && r.SHA == pick.Commit.SHA {
			m.cursor = i
		}
	}
	m.openCommit(ticketID, pick.Commit.SHA)
}

func (m *Model) stepCommit(from Row, forward bool) {
	step := -1
	if forward {
		step = 1
	}
	for i := m.cursor + step; i >= 0 && i < len(m.rows); i += step {
		r := m.rows[i]
		if r.Kind == CommitRow && r.TicketID == from.TicketID {
			m.cursor = i
			m.openCommit(r.TicketID, r.SHA)
			return
		}
	}
}

// toggleReviewed marks or unmarks a commit; reviewing the last one finishes
// the review step, unmarking one reopens it.
func (m *Model) toggleReviewed(ticketID, sha string) {
	t := m.ticket(ticketID)
	if t == nil {
		return
	}
	key := ""
	for _, s := range m.deps.profile(*t).Steps {
		if s.Type == config.StepReview {
			key = s.Key()
		}
	}
	marked := false
	all := review.Queue(m.repos[ticketID], nil)
	st, err := m.deps.Store.Update(func(s *state.State) error {
		tk := s.Ticket(ticketID)
		if tk == nil {
			return nil
		}
		if i := slices.Index(tk.Reviewed, sha); i >= 0 {
			tk.Reviewed = slices.Delete(tk.Reviewed, i, i+1)
		} else {
			marked = true
			tk.Reviewed = append(tk.Reviewed, sha)
		}
		done := len(all) > 0
		for _, it := range all {
			done = done && slices.Contains(tk.Reviewed, it.Commit.SHA)
		}
		if key == "" {
			return nil
		}
		if tk.Steps == nil {
			tk.Steps = map[string]state.StepState{}
		}
		if done {
			tk.Steps[key] = state.StepState{Status: state.StatusDone}
		} else if tk.Steps[key].Status == state.StatusDone {
			delete(tk.Steps, key)
		}
		return nil
	})
	if m.fail(err) {
		return
	}
	m.st = st
	m.evaluate()
	if !marked || m.views[ticketID].Unreviewed == 0 {
		return
	}

	// Wrap to earlier gaps when no later commit needs review.
	reviewed := st.Ticket(ticketID).Reviewed
	for offset := 1; offset < len(m.rows); offset++ {
		i := (m.cursor + offset) % len(m.rows)
		r := m.rows[i]
		if r.Kind == CommitRow && r.TicketID == ticketID && !slices.Contains(reviewed, r.SHA) {
			m.cursor = i
			m.openCommit(ticketID, r.SHA)
			return
		}
	}
}

// latestFixChat returns the newest fix chat with a live pane.
func (m *Model) latestFixChat(ticketID string) (state.Chat, bool) {
	t := m.ticket(ticketID)
	if t == nil {
		return state.Chat{}, false
	}
	for i := len(t.Chats) - 1; i >= 0; i-- {
		if c := t.Chats[i]; c.Kind == state.KindFix && m.alive(c.Pane) {
			return c, true
		}
	}
	return state.Chat{}, false
}

// sendNote pastes a review note about what Hunk shows into the fix chat,
// without pressing Enter, so the user can edit it there. It runs in the
// background, since a suspended chat has to resume first.
func (m *Model) sendNote(ticketID, note string) tea.Cmd {
	hp := m.hunk[ticketID]
	if !m.alive(hp.pane) {
		m.status = "open a commit in Hunk first"
		return nil
	}
	c, ok := m.latestFixChat(ticketID)
	if !ok {
		m.status = "no running fix chat"
		return nil
	}
	ctx := context.Background()
	loc, err := review.Hunk{Run: m.deps.Run}.Context(ctx, hp.pane)
	if m.fail(err) {
		return nil
	}
	rel := filepath.Base(hp.repo)
	for _, r := range m.repos[ticketID] {
		if r.Path == hp.repo {
			rel = r.Rel
		}
	}
	m.status = "pasting the note…"
	if m.chatSuspended(c) {
		m.status = "resuming the fix chat for the note…"
	}
	s, text := m.starter(), review.NoteText(rel, loc, note)
	return func() tea.Msg { return notePastedMsg{s.Send(ctx, ticketID, c, text, false)} }
}

// openNote opens the note box at the sidebar's foot, naming the fix chat
// it goes to and where Hunk is, once both exist.
func (m *Model) openNote(ticketID string) {
	hp := m.hunk[ticketID]
	if !m.alive(hp.pane) {
		m.status = "open a commit in Hunk first"
		return
	}
	c, ok := m.latestFixChat(ticketID)
	if !ok {
		m.status = "no running fix chat"
		return
	}
	target := c.Kind + " chat"
	if c.Provider != "" {
		target = c.Provider + " (" + c.Kind + ")"
	}
	d := &noteDialog{ticketID: ticketID, target: target}
	if loc, err := (review.Hunk{Run: m.deps.Run}).Context(context.Background(), hp.pane); err == nil {
		d.place = loc.File
		if loc.Line > 0 {
			d.place = fmt.Sprintf("%s:%d", loc.File, loc.Line)
		}
	}
	if t := m.ticket(ticketID); t != nil {
		for _, r := range m.repos[ticketID] {
			if r.Path == hp.repo {
				if label := m.repoLabel(t, r.Rel); label != "" {
					d.place = strings.TrimSuffix(label+" · "+d.place, " · ")
				}
			}
		}
	}
	m.openDialog(d)
}

// noteDialog asks for a one-line review note, in a box at the sidebar's foot
// so Hunk stays in sight.
type noteDialog struct {
	ticketID, target, place string
	text                    textField
}

func (d *noteDialog) inline() {}

func (d *noteDialog) title() string { return "Note → " + d.target }

func (d *noteDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "enter":
		m.closeDialog()
		if note := d.text.String(); note != "" {
			return m.sendNote(d.ticketID, note)
		}
	default:
		d.text.key(msg)
	}
	return nil
}

func (d *noteDialog) paste(_ *Model, text string) { d.text.paste(text) }

func (d *noteDialog) render(width, height int, sym symbolSet) string {
	var b strings.Builder
	if d.place != "" {
		b.WriteString(muted.Render(truncate(d.place, width)) + "\n")
	}
	b.WriteString(d.text.view(width, "What should change here?", true) + "\n")
	b.WriteString(keyHints(sym, "enter", "paste", "esc", "cancel"))
	return b.String()
}
