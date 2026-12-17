package ui

import (
	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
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
)

// Row is one sidebar entry. Text is the group name for headers, and Count
// its tickets. Nested marks a chat listed under the step whose key matches
// its kind. Last marks the last entry at its level of a ticket's tree, and
// UnderLast an entry nested under the last step, for the tree lines.
type Row struct {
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

// BuildRows lays out the sidebar: groups in order, then each expanded ticket
// with its visible steps, each step followed by the chats of the same kind
// and, for an open review step, the commits. Chats no visible step claims
// follow under a chats header. A ticket missing from expanded is expanded
// unless it is done or waiting for feedback. Waiting starts folded.
func BuildRows(tickets []state.Ticket, views map[string]workflow.View, expanded map[string]bool, repos map[string][]gitfacts.Repo) []Row {
	return buildRows(tickets, views, expanded, repos, false)
}

func buildRows(tickets []state.Ticket, views map[string]workflow.View, expanded map[string]bool, repos map[string][]gitfacts.Repo, waitingOpen bool) []Row {
	var rows []Row
	for _, g := range []workflow.Group{workflow.NeedsYou, workflow.Working, workflow.Waiting, workflow.WaitingFeedback, workflow.DoneGroup} {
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
			if g == workflow.Waiting && !waitingOpen {
				continue
			}
			rows = append(rows, Row{Kind: TicketRow, TicketID: t.ID})
			open, ok := expanded[t.ID]
			if !ok {
				open = g != workflow.DoneGroup && g != workflow.WaitingFeedback
			}
			if open {
				rows = append(rows, ticketTree(t, v, repos[t.ID])...)
			}
		}
	}
	return rows
}

// ticketTree lists a ticket's steps, each with the entries nested under it,
// marked for the tree lines.
func ticketTree(t state.Ticket, v workflow.View, repos []gitfacts.Repo) []Row {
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
		if s.Type == config.StepReview && (s.Status == workflow.Available || s.Status == workflow.Running) {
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

func (r Row) waitingHeader() bool {
	return r.Kind == GroupHeader && r.Text == groupNames[workflow.Waiting]
}

// selectable reports whether the cursor can rest on r.
func selectable(r Row) bool {
	return r.waitingHeader() || r.Kind != GroupHeader && r.Kind != ChatsHeader
}

func (r Row) same(o Row) bool {
	return r.Kind == o.Kind && r.TicketID == o.TicketID && r.ChatID == o.ChatID && r.StepKey == o.StepKey && r.SHA == o.SHA && r.Text == o.Text
}
