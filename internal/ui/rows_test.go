package ui

import (
	"strings"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/state"
	"github.com/sadmachine/asanamate/packages/asanamux/internal/workflow"
)

func describe(rows []Row) string {
	var parts []string
	for _, r := range rows {
		switch r.Kind {
		case GroupHeader:
			parts = append(parts, "#"+r.Text)
		case TicketRow:
			parts = append(parts, "T"+r.TicketID)
		case ChatRow:
			parts = append(parts, "C"+r.ChatID)
		case StepRow:
			parts = append(parts, "S"+r.StepKey)
		case CommitRow:
			parts = append(parts, "R"+r.SHA)
		}
	}
	return strings.Join(parts, " ")
}

func stepViews(keys ...string) []workflow.StepView {
	var out []workflow.StepView
	for _, k := range keys {
		out = append(out, workflow.StepView{Key: k, Status: workflow.Pending})
	}
	return out
}

func TestBuildRowsGroupsAndOrder(t *testing.T) {
	tickets := []state.Ticket{
		{ID: "1", Chats: []state.Chat{{ID: "c1"}}},
		{ID: "2"},
		{ID: "3"},
		{ID: "4", Archived: true},
	}
	views := map[string]workflow.View{
		"1": {Group: workflow.Working, Steps: stepViews("fix")},
		"2": {Group: workflow.DoneGroup, Steps: stepViews("fix")},
		"3": {Group: workflow.NeedsYou, Steps: stepViews("fix", "review")},
		"4": {Group: workflow.NeedsYou},
	}
	got := describe(BuildRows(tickets, views, nil, nil))
	want := "#needs you T3 Sfix Sreview #working T1 Cc1 Sfix #done T2"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestBuildRowsCollapsed(t *testing.T) {
	tickets := []state.Ticket{{ID: "1", Chats: []state.Chat{{ID: "c1"}}}, {ID: "2"}}
	views := map[string]workflow.View{"1": {Group: workflow.Working, Steps: stepViews("fix")}, "2": {Group: workflow.DoneGroup, Steps: stepViews("fix")}}
	got := describe(BuildRows(tickets, views, map[string]bool{"1": false, "2": true}, nil))
	if got != "#working T1 #done T2 Sfix" {
		t.Fatal(got)
	}
}

func TestBuildRowsHidesHiddenSteps(t *testing.T) {
	v := workflow.View{Group: workflow.NeedsYou, Steps: []workflow.StepView{{Key: "fix"}, {Key: "review", Hidden: true}}}
	got := describe(BuildRows([]state.Ticket{{ID: "1"}}, map[string]workflow.View{"1": v}, nil, nil))
	if got != "#needs you T1 Sfix" {
		t.Fatal(got)
	}
}
