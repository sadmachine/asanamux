package ui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/tmux"
)

// Commit messages are untrusted. Keep paragraphs
// and indentation, but never pass control codes to tmux or Bubble Tea.
func commitText(text string) string {
	text = strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func (m *Model) closeDescription() {
	if id := m.description.ID; id != "" {
		_ = m.deps.Tmux.Kill(bgctx(), id)
		m.description = tmux.WindowPane{}
	}
}

func (m *Model) showDescription(repo, sha string) {
	m.closeDescription()
	ctx, client := bgctx(), m.deps.Tmux
	body, err := m.deps.Git.Body(ctx, repo, sha)
	if m.fail(err) {
		return
	}
	body = commitText(body)
	if strings.TrimSpace(body) == "" {
		return
	}
	w, h, err := client.Size(ctx, m.shown)
	if m.fail(err) || h < 4 {
		return
	}
	lines := strings.Split(ansi.Wrap(body, max(1, min(90, w-4)), ""), "\n")
	n := min(len(lines), h/4)
	for i := range lines[:n] {
		lines[i] = "  " + lines[i]
	}
	id, err := client.Preview(ctx, m.shown, lines[:n])
	if m.fail(err) {
		return
	}
	m.previewSize = fmt.Sprintf("%dx%d", w, n)
	m.description = tmux.WindowPane{ID: id, DescriptionSHA: sha}
	title := tt("fg=cyan", " Description ")
	if n < len(lines) {
		title += tt("fg=colour8", fmt.Sprintf("· %d more ", len(lines)-n))
	}
	if k := m.firstKey("description"); k != "" {
		title += tt("fg=cyan", " "+k) + " expand "
	}
	if m.fail(client.SetOptions(ctx,
		tmux.Option{Flags: "-p", Target: id, Name: tmux.DescriptionOption, Value: sha},
		tmux.Option{Flags: "-p", Target: id, Name: titleOption, Value: title},
	)) {
		m.closeDescription()
	}
}

// A process-free tmux pane cannot redraw itself on resize. Use the
// existing pane snapshot to reflow from the first line when needed.
func (m *Model) syncDescription() {
	id := m.description.ID
	if m.zoomed || !m.alive(id) || m.shown == "" {
		return
	}
	if !m.alive(m.shown) {
		m.closeDescription()
		return
	}
	if m.panes[id].Size != m.previewSize {
		if repo, c, ok := m.descriptionCommit(); ok {
			m.showDescription(repo.Path, c.SHA)
		}
	}
}

// Follow the displayed commit even if the cursor moved or the sidebar restarted.
func (m *Model) descriptionCommit() (gitfacts.Repo, gitfacts.Commit, bool) {
	for id := range m.repos {
		if repo, c, ok := m.commit(id, m.description.DescriptionSHA); ok {
			return repo, c, true
		}
	}
	return gitfacts.Repo{}, gitfacts.Commit{}, false
}

func (m *Model) expandDescription() {
	repo, c, ok := m.descriptionCommit()
	if !ok {
		m.status = "Open a commit with a description first"
		return
	}
	body, err := m.deps.Git.Body(bgctx(), repo.Path, c.SHA)
	if !m.fail(err) {
		m.openDialog(&descriptionDialog{m: m, subject: commitText(c.Subject), body: commitText(body)})
	}
}

type descriptionDialog struct {
	m             *Model
	subject, body string
	offset        int
}

func (d *descriptionDialog) title() string { return "Commit message" }

func (d *descriptionDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q":
		m.closeDialog()
	case "up", "k":
		d.offset--
	case "down", "j":
		d.offset++
	case "home", "g":
		d.offset = 0
	case "end", "G":
		d.offset = len(d.subject) + len(d.body) + 2
	}
	return nil
}

func (d *descriptionDialog) render(width int, _ symbolSet) string {
	lines := strings.Split(ansi.Wrap(bold.Render(d.subject)+"\n\n"+d.body, width, ""), "\n")
	room := max(1, d.m.height-4)
	d.offset = max(0, min(d.offset, len(lines)-room))
	end := min(len(lines), d.offset+room)
	hint := "esc close"
	if len(lines) > room {
		hint = "↑↓ scroll   esc close"
		if progress := fmt.Sprintf("   %d/%d", end, len(lines)); ansi.StringWidth(hint+progress) <= width {
			hint += progress
		}
	}
	return strings.Join(lines[d.offset:end], "\n") + "\n\n" + muted.Render(hint)
}
