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

// Row is one sidebar line. Text is the group name for headers, and Count
// its tickets. Nested marks a chat listed under the step whose key matches
// its kind.
type Row struct {
	Kind                           RowKind
	TicketID, ChatID, StepKey, SHA string
	Text                           string
	Count                          int
	Nested                         bool
}

var groupNames = map[workflow.Group]string{workflow.NeedsYou: "needs you", workflow.Working: "working", workflow.DoneGroup: "done"}

// BuildRows lays out the sidebar: groups in order, then each expanded ticket
// with its visible steps, each step followed by the chats of the same kind
// and, for an open review step, the commits. Chats no visible step claims
// follow under a chats header. A ticket missing from expanded is expanded
// unless it is done.
func BuildRows(tickets []state.Ticket, views map[string]workflow.View, expanded map[string]bool, repos map[string][]gitfacts.Repo) []Row {
	var rows []Row
	for _, g := range []workflow.Group{workflow.NeedsYou, workflow.Working, workflow.DoneGroup} {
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
			rows = append(rows, Row{Kind: TicketRow, TicketID: t.ID})
			open, ok := expanded[t.ID]
			if !ok {
				open = g != workflow.DoneGroup
			}
			if !open {
				continue
			}
			nested := map[string]bool{}
			for _, s := range v.Steps {
				if s.Hidden {
					continue
				}
				rows = append(rows, Row{Kind: StepRow, TicketID: t.ID, StepKey: s.Key})
				for _, c := range t.Chats {
					if c.Kind == s.Key {
						rows = append(rows, Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID, Nested: true})
						nested[c.ID] = true
					}
				}
				if s.Type == config.StepReview && (s.Status == workflow.Available || s.Status == workflow.Running) {
					for _, r := range repos[t.ID] {
						for _, c := range r.Commits {
							rows = append(rows, Row{Kind: CommitRow, TicketID: t.ID, SHA: c.SHA})
						}
					}
				}
			}
			header := Row{Kind: ChatsHeader, TicketID: t.ID}
			for _, c := range t.Chats {
				if nested[c.ID] {
					continue
				}
				if header.TicketID != "" {
					rows = append(rows, header)
					header = Row{}
				}
				rows = append(rows, Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID})
			}
		}
	}
	return rows
}

// selectable reports whether the cursor can rest on r.
func selectable(r Row) bool { return r.Kind != GroupHeader && r.Kind != ChatsHeader }

func (r Row) same(o Row) bool {
	return r.Kind == o.Kind && r.TicketID == o.TicketID && r.ChatID == o.ChatID && r.StepKey == o.StepKey && r.SHA == o.SHA && r.Text == o.Text
}
