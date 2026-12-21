package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/state"
)

type candidate struct {
	ID    string `json:"gid"`
	Title string `json:"name"`
	URL   string `json:"permalink_url"`
	Due   string `json:"due_on"` // YYYY-MM-DD, or empty
	// Memberships are the projects holding the ticket and its section in each.
	Memberships []struct {
		Project struct {
			Name string `json:"name"`
		} `json:"project"`
		Section struct {
			Name string `json:"name"`
		} `json:"section"`
	} `json:"memberships"`
}

// place names the ticket's first project and its section there.
func (c *candidate) place() string {
	if len(c.Memberships) == 0 {
		return ""
	}
	in := c.Memberships[0]
	place := singleLine(in.Project.Name)
	if section := singleLine(in.Section.Name); section != "" {
		place = strings.TrimPrefix(place+" · "+section, " · ")
	}
	return place
}

// dueLabel says how soon a YYYY-MM-DD date is, colored once it is urgent.
func dueLabel(due string, now time.Time) string {
	day, err := time.Parse(time.DateOnly, due)
	if err != nil {
		return ""
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch days := int(day.Sub(today).Hours() / 24); {
	case days < 0:
		return errStyle.Render(fmt.Sprintf("%dd late", -days))
	case days == 0:
		return warn.Render("today")
	case days == 1:
		return muted.Render("tomorrow")
	case days < 7:
		return muted.Render(day.Format("Mon"))
	case day.Year() != today.Year():
		return muted.Render(day.Format("Jan 2 2006"))
	default:
		return muted.Render(day.Format("Jan 2"))
	}
}

// renderCandidate draws an Inbox ticket like a queued one: its title and ID,
// then where it lives and when it is due, if known.
func (m *Model) renderCandidate(c *candidate, mark string, sel bool) []string {
	title := c.Title
	if sel {
		title = bold.Render(title)
	}
	out := []string{m.spread(mark+muted.Render(m.sym.pending)+" "+title, muted.Render(ShortID(c.ID)))}
	place, due := c.place(), dueLabel(c.Due, m.deps.Now())
	if place != "" || due != "" {
		out = append(out, m.spread(mark+"  "+muted.Render(place), due))
	}
	return out
}

type inboxMsg struct {
	items []candidate
	err   error
}

func (m *Model) refreshInbox() tea.Cmd {
	filter, run := m.deps.Cfg.Inbox.Filter, m.deps.Run
	if filter == "" || m.inboxLoading {
		return nil
	}
	m.inboxLoading = true
	return func() tea.Msg {
		out, err := commandOutput(run, "asanamate", "list", "--filter", filter, "--format", "jsonl")
		if err != nil {
			return inboxMsg{err: err}
		}
		dec := json.NewDecoder(strings.NewReader(out))
		var items []candidate
		seen := map[string]bool{}
		for {
			var item candidate
			err := dec.Decode(&item)
			if err == io.EOF {
				break
			}
			if err != nil {
				return inboxMsg{err: fmt.Errorf("inbox: %w", err)}
			}
			item.Title = singleLine(item.Title)
			if state.ValidID(item.ID) != nil || item.Title == "" {
				return inboxMsg{err: errors.New("invalid inbox ticket")}
			}
			if !seen[item.ID] {
				items = append(items, item)
				seen[item.ID] = true
			}
		}
		return inboxMsg{items: items}
	}
}

func (m *Model) inboxRows() []Row {
	if m.deps.Cfg.Inbox.Filter == "" {
		return nil
	}
	rows := []Row{{Kind: GroupHeader, Text: "Inbox"}}
	tracked := make(map[string]bool, len(m.st.Tickets))
	for _, t := range m.st.Tickets {
		tracked[t.ID] = true
	}
	for i := range m.inbox {
		item := &m.inbox[i]
		if tracked[item.ID] {
			continue
		}
		rows[0].Count++
		if m.inboxOpen {
			rows = append(rows, Row{Kind: CandidateRow, Text: item.ID, candidate: item})
		}
	}
	return rows
}

func (m *Model) candidate() *candidate {
	if m.cursor < len(m.rows) && m.rows[m.cursor].Kind == CandidateRow {
		return m.rows[m.cursor].candidate
	}
	return nil
}

type addDialog struct {
	item              candidate
	repo, branch      textField
	branchFocus, busy bool
	problem           string
}

type addedMsg struct {
	dialog *addDialog
	err    error
}

func (d *addDialog) title() string { return "Add ticket · " + d.item.ID }
func (d *addDialog) field() *textField {
	if d.branchFocus {
		return &d.branch
	}
	return &d.repo
}
func (d *addDialog) paste(_ *Model, text string) {
	if !d.busy {
		d.field().paste(text)
	}
}

func (d *addDialog) handle(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if d.busy {
		return nil
	}
	switch msg.String() {
	case "esc":
		m.closeDialog()
	case "tab", "shift+tab", "up", "down":
		d.branchFocus = !d.branchFocus
	case "enter":
		repo := strings.TrimSpace(d.repo.String())
		if repo == "" {
			d.problem = "Choose a git checkout"
			return nil
		}
		repo = cmdrun.Expand([]string{repo}, nil)[0]
		argv := []string{m.deps.Self, "add", "--select", "--new-only", "--id", d.item.ID, "--title", d.item.Title, "--url", d.item.URL, "--repo", repo, "--branch", strings.TrimSpace(d.branch.String())}
		run := m.deps.Run
		d.busy = true
		return func() tea.Msg {
			_, err := commandOutput(run, argv...)
			return addedMsg{d, err}
		}
	default:
		d.field().key(msg)
	}
	return nil
}

func (d *addDialog) render(width, height int, sym symbolSet) string {
	footer := keyHints(sym, "tab", "field", "enter", "add", "esc", "cancel")
	if d.busy {
		footer = "Adding ticket…"
	} else if d.problem != "" {
		footer = errStyle.Render(truncate(d.problem, width)) + "\n" + footer
	}
	return truncate(d.item.Title, width) + "\n\nRepo    " + d.repo.view(width-8, "Absolute checkout path", !d.branchFocus) + "\nBranch  " + d.branch.view(width-8, "Optional for explore", d.branchFocus) + "\n\n" + footer
}
