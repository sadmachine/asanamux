package ui

import (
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
)

// Row is one sidebar line. Text is the group name for headers.
type Row struct {
	Kind                           RowKind
	TicketID, ChatID, StepKey, SHA string
	Text                           string
}

var groupNames = map[workflow.Group]string{workflow.NeedsYou: "needs you", workflow.Working: "working", workflow.DoneGroup: "done"}

// BuildRows lays out the sidebar: groups in order, then each ticket with its
// chats and visible steps when expanded. A ticket missing from expanded is
// expanded unless it is done.
func BuildRows(tickets []state.Ticket, views map[string]workflow.View, expanded map[string]bool) []Row {
	var rows []Row
	for _, g := range []workflow.Group{workflow.NeedsYou, workflow.Working, workflow.DoneGroup} {
		header := false
		for _, t := range tickets {
			v := views[t.ID]
			if t.Archived || v.Group != g {
				continue
			}
			if !header {
				rows = append(rows, Row{Kind: GroupHeader, Text: groupNames[g]})
				header = true
			}
			rows = append(rows, Row{Kind: TicketRow, TicketID: t.ID})
			open, ok := expanded[t.ID]
			if !ok {
				open = g != workflow.DoneGroup
			}
			if !open {
				continue
			}
			for _, c := range t.Chats {
				rows = append(rows, Row{Kind: ChatRow, TicketID: t.ID, ChatID: c.ID})
			}
			for _, s := range v.Steps {
				if !s.Hidden {
					rows = append(rows, Row{Kind: StepRow, TicketID: t.ID, StepKey: s.Key})
				}
			}
		}
	}
	return rows
}

func (r Row) same(o Row) bool {
	return r.Kind == o.Kind && r.TicketID == o.TicketID && r.ChatID == o.ChatID && r.StepKey == o.StepKey && r.SHA == o.SHA && r.Text == o.Text
}
