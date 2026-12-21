package ui

import (
	"slices"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/state"
	"github.com/sadmachine/asanamux/internal/workflow"
)

// RowKind is what a sidebar row shows.
type RowKind int

// Row kinds.
const (
	GroupHeader RowKind = iota
	TicketRow
	ChatRow
	StepRow
	CommitRow
	ChatsHeader
	CandidateRow
)

// Row is one sidebar entry. Text is the group name for headers, and Count
// its tickets. Nested marks a chat listed under the step whose key matches
// its kind. Last marks the last entry at its level of a ticket's tree, and
// UnderLast an entry nested under the last step, for the tree lines.
type Row struct {
	candidate                      *candidate // Only Inbox rows, which have no tracked TicketID.
	Kind                           RowKind
	TicketID, ChatID, StepKey, SHA string
	Text                           string
	Count                          int
	Nested, Last, UnderLast        bool
}

var groupNames = map[workflow.Group]string{
	workflow.NeedsYou:        "Needs you",
	workflow.Working:         "Working",
	workflow.Waiting:         "Waiting",
	workflow.WaitingFeedback: "Waiting for feedback",
	workflow.DoneGroup:       "Done",
}

// sectionColors are the ANSI colors of each section's header band and
// gutter; other sections (Working, Waiting) use 14.
var sectionColors = map[string]string{
	"Inbox":                              "4",
	groupNames[workflow.NeedsYou]:        "3",
	groupNames[workflow.WaitingFeedback]: "5",
	groupNames[workflow.DoneGroup]:       "2",
}

// buildRows shows the focused ticket's tree unless the user explicitly
// folded it. Explicitly opened trees stay visible across focus changes.
func buildRows(tickets []state.Ticket, views map[string]workflow.View, expanded map[string]bool, repos map[string][]gitfacts.Repo, focus string, waitingOpen bool, collapsed ...workflow.Group) []Row {
	var rows []Row
	for _, g := range []workflow.Group{workflow.NeedsYou, workflow.Working, workflow.WaitingFeedback, workflow.DoneGroup, workflow.Waiting} {
		header := -1
		for _, t := range tickets {
			v := views[t.ID]
			if t.Archived || v.Group != g {
				continue
			}
			if header < 0 {
				header = len(rows)
				rows = append(rows, Row{Kind: GroupHeader, Text: groupNames[g]})
			}
			rows[header].Count++
			if (g == workflow.Waiting && !waitingOpen) || slices.Contains(collapsed, g) {
				continue
			}
			rows = append(rows, Row{Kind: TicketRow, TicketID: t.ID})
			open, ok := expanded[t.ID]
			if !ok {
				open = t.ID == focus
			}
			if open {
				rows = append(rows, ticketTree(t, v, repos[t.ID], expanded[t.ID])...)
			}
		}
	}
	return rows
}

// ticketTree lists a ticket's steps, each with the entries nested under it,
// marked for the tree lines.
func ticketTree(t state.Ticket, v workflow.View, repos []gitfacts.Repo, explicitlyExpanded bool) []Row {
	var kids [][]Row // each a parent followed by its nested entries
	nested := map[string]bool{}
	for _, s := range v.Steps {
		if s.Hidden {
			continue
		}
		k := []Row{{Kind: StepRow, TicketID: t.ID, StepKey: s.Key}}
		for _, c := range t.Chats {
			if c.Kind == s.Key {
				k = append(k, Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID, Nested: true})
				nested[c.ID] = true
			}
		}
		if s.Type == config.StepReview && (s.Status == workflow.Available || s.Status == workflow.Running ||
			(explicitlyExpanded && s.Status == workflow.Done)) {
			for _, r := range repos {
				for _, c := range r.Commits {
					k = append(k, Row{Kind: CommitRow, TicketID: t.ID, SHA: c.SHA})
				}
			}
		}
		kids = append(kids, k)
	}
	var loose []Row
	for _, c := range t.Chats {
		if !nested[c.ID] {
			loose = append(loose, Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID})
		}
	}
	if len(loose) > 0 {
		kids = append(kids, append([]Row{{Kind: ChatsHeader, TicketID: t.ID}}, loose...))
	}
	var rows []Row
	for i, k := range kids {
		last := i == len(kids)-1
		k[0].Last = last
		for j := 1; j < len(k); j++ {
			k[j].UnderLast, k[j].Last = last, j == len(k)-1
		}
		rows = append(rows, k...)
	}
	return rows
}

func (r Row) inboxHeader() bool {
	return r.Kind == GroupHeader && r.Text == "Inbox"
}

func (r Row) waitingHeader() bool {
	return r.Kind == GroupHeader && r.Text == groupNames[workflow.Waiting]
}

// selectable reports whether the cursor can rest on r.
func selectable(r Row) bool {
	return r.Kind != ChatsHeader
}

func (r Row) same(o Row) bool {
	return r.Kind == o.Kind && r.TicketID == o.TicketID && r.ChatID == o.ChatID && r.StepKey == o.StepKey && r.SHA == o.SHA && r.Text == o.Text
}
