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
		case ChatsHeader:
			parts = append(parts, "L")
		case ChatRow:
			if r.Nested {
				parts = append(parts, ">C"+r.ChatID)
			} else {
				parts = append(parts, "C"+r.ChatID)
			}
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
	got := describe(buildRows(tickets, views, nil, nil, "3", false))
	want := "#Needs you T3 Sfix Sreview #Working T1 #Done T2"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestBuildRowsCollapsed(t *testing.T) {
	tickets := []state.Ticket{{ID: "1", Chats: []state.Chat{{ID: "c1"}}}, {ID: "2"}}
	views := map[string]workflow.View{"1": {Group: workflow.Working, Steps: stepViews("fix")}, "2": {Group: workflow.DoneGroup, Steps: stepViews("fix")}}
	got := describe(buildRows(tickets, views, map[string]bool{"1": false, "2": true}, nil, "1", false))
	if got != "#Working T1 #Done T2 Sfix" {
		t.Fatal(got)
	}
}

func TestBuildRowsHidesHiddenSteps(t *testing.T) {
	v := workflow.View{Group: workflow.NeedsYou, Steps: []workflow.StepView{{Key: "fix"}, {Key: "review", Hidden: true}}}
	got := describe(buildRows([]state.Ticket{{ID: "1"}}, map[string]workflow.View{"1": v}, nil, nil, "1", false))
	if got != "#Needs you T1 Sfix" {
		t.Fatal(got)
	}
}

func TestBuildRowsNestsChatsUnderMatchingStep(t *testing.T) {
	chats := []state.Chat{{ID: "c1", Kind: "fix"}, {ID: "c2", Kind: "explore"}, {ID: "c3", Kind: "fix"}, {ID: "c4", Kind: "review"}}
	v := workflow.View{Group: workflow.Working, Steps: []workflow.StepView{{Key: "fix"}, {Key: "review", Hidden: true}}}
	got := describe(buildRows([]state.Ticket{{ID: "1", Chats: chats}}, map[string]workflow.View{"1": v}, nil, nil, "1", false))
	if want := "#Working T1 Sfix >Cc1 >Cc3 L Cc2 Cc4"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Each group header counts its tickets, archived ones left out.
func TestBuildRowsCountsGroups(t *testing.T) {
	tickets := []state.Ticket{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4", Archived: true}}
	views := map[string]workflow.View{
		"1": {Group: workflow.NeedsYou}, "2": {Group: workflow.Working}, "3": {Group: workflow.NeedsYou}, "4": {Group: workflow.NeedsYou},
	}
	counts := map[string]int{}
	for _, r := range buildRows(tickets, views, nil, nil, "3", false) {
		if r.Kind == GroupHeader {
			counts[r.Text] = r.Count
		}
	}
	if counts["Needs you"] != 2 || counts["Working"] != 1 {
		t.Fatalf("%v", counts)
	}
}
