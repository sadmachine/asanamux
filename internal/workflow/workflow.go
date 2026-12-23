// Package workflow works out each step's status, the ticket's stage, and
// whether it needs the user, from stored progress and facts read from git,
// agents, and merge request providers.
package workflow

import (
	"fmt"
	"path"
	"time"

	"github.com/sadmachine/asanamux/internal/agentsrc"
	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/gitfacts"
	"github.com/sadmachine/asanamux/internal/prs"
	"github.com/sadmachine/asanamux/internal/state"
)

// Status is a step's status.
type Status string

// Step statuses.
const (
	Pending   Status = "pending"
	Available Status = "available"
	Running   Status = "running"
	Done      Status = "done"
	Skipped   Status = "skipped"
	Failed    Status = "failed"
)

// Group is where a ticket sits in the sidebar, in display order.
type Group int

// Sidebar groups.
const (
	NeedsYou Group = iota
	Working
	Waiting
	WaitingFeedback
	DoneGroup
)

// Key names the group in published status, such as "needs_you".
func (g Group) Key() string {
	return [...]string{"needs_you", "working", "waiting", "waiting_feedback", "done"}[g]
}

// Facts are what asanamux read about a ticket. Agents is keyed by chat ID.
type Facts struct {
	Repos  []gitfacts.Repo
	PRs    []prs.PR
	Agents map[string]agentsrc.Row
}

// StepView is one step as the sidebar shows it. Hidden steps (review and
// after, while the ticket has no commits) are not listed.
type StepView struct {
	Key, Type  string
	Status     Status
	Detail     string
	FollowUp   bool   // optional comment after changes, still counts as done
	CanRepeat  bool   // completed with prerequisites still satisfied
	Blocked    string // MR creation or update blocker, independent of provider status
	Hidden     bool
	MRActivity prs.Activity
}

// Waiting reports a passive check or merge wait while polling continues.
func (s StepView) Waiting() bool {
	return s.Status == Running && (s.Type == config.StepCheck || s.Type == config.StepMR && s.MRActivity == prs.Waiting)
}

// MRFailed reports a provider failure while polling continues.
func (s StepView) MRFailed() bool {
	return s.MRActivity == prs.ChecksFailed || s.MRActivity == prs.Conflict
}

// View is a ticket's evaluated workflow.
type View struct {
	Steps      []StepView
	Stage      string
	Group      Group
	Reasons    []string
	Labels     []string
	Unreviewed int
}

// Evaluate applies the workflow rules to one ticket.
func Evaluate(p config.Profile, t state.Ticket, f Facts) View {
	v := View{Labels: Labels(p, f.Repos)}
	reviewed := map[string]bool{}
	for _, sha := range t.Reviewed {
		reviewed[sha] = true
	}
	commits, unpushed := 0, 0
	for _, r := range f.Repos {
		commits += len(r.Commits)
		unpushed += len(r.Unpushed)
		for _, c := range r.Commits {
			if !reviewed[c.SHA] {
				v.Unreviewed++
			}
		}
	}
	tips := gitfacts.Tips(f.Repos)
	finished := map[string]bool{}
	allBefore := true
	hide := false
	for _, s := range p.Steps {
		sv := StepView{Key: s.Key(), Type: s.Type}
		if s.Type == config.StepReview && commits == 0 && !hasRequests(t) {
			hide = true
		}
		sv.Hidden = hide
		stored, ok := t.Steps[sv.Key]
		switch {
		case s.Type == config.StepReview && stored.Status == state.StatusDone && v.Unreviewed > 0:
			sv.Status = Available
			v.Reasons = append(v.Reasons, Count(v.Unreviewed, "new commit")+" since review")
		case s.Type == config.StepAgent && !s.Auto && stored.Status == state.StatusDone && changedTips(stored.Tips, tips):
			sv.Status = ifAvailable(allBefore || finished[s.After])
			sv.Detail = "new commits"
			if sv.Status == Available {
				v.Reasons = append(v.Reasons, sv.Key+" ready again")
			}
		case ok && stored.Status != "":
			sv.Status, sv.Detail = Status(stored.Status), stored.Detail
		case s.Type == config.StepReview:
			sv.Status = ifAvailable(commits > 0)
		case s.Type == config.StepMR:
			sv.Status = ifAvailable(commits > 0 && unpushed == 0)
		default:
			sv.Status = ifAvailable(allBefore || finished[s.After])
		}
		sv.FollowUp = s.Type == config.StepDraft && sv.Status == Done && !t.Draft && changedTips(stored.Tips, tips)
		if sv.Status == Done && (allBefore || finished[s.After]) {
			switch s.Type {
			case config.StepAgent, config.StepCommand, config.StepDraft, config.StepCheck:
				sv.CanRepeat = true
			}
		}
		if sv.Type == config.StepMR && sv.Status != Skipped {
			switch {
			case unpushed > 0:
				sv.Blocked = Count(unpushed, "unpushed commit")
			case commits == 0 && (sv.Status == Pending || sv.Status == Failed):
				sv.Blocked = "no commits on branch"
			}
			if sv.Blocked != "" && !sv.Hidden && (sv.Status == Running || v.Stage == "" && sv.Status != Done) {
				v.Reasons = append(v.Reasons, sv.Key+" · "+sv.Blocked)
			}
		}
		if sv.Type == config.StepMR && sv.Status == Running {
			sv.MRActivity = prs.LinkedActivity(f.PRs, t.ID, stored.Links)
			switch sv.MRActivity {
			case prs.ChecksFailed:
				sv.Detail = "checks failed"
			case prs.Conflict:
				sv.Detail = "merge conflict"
			}
			if sv.MRFailed() {
				v.Reasons = append(v.Reasons, sv.Key+" "+sv.Detail)
			}
		}
		if sv.Status == Failed {
			v.Reasons = append(v.Reasons, sv.Key+" failed")
		}
		end := sv.Status == Done || sv.Status == Skipped
		finished[sv.Key] = end
		allBefore = allBefore && end
		if !end && v.Stage == "" {
			v.Stage = sv.Key
		}
		v.Steps = append(v.Steps, sv)
	}
	if v.Stage == "" && unpushed > 0 {
		v.Reasons = append(v.Reasons, fmt.Sprintf("done but %d unpushed", unpushed))
	}
	if t.Draft {
		v.Reasons = append(v.Reasons, "draft waiting")
	}
	for _, c := range t.Chats {
		if f.Agents[c.ID].State == agentsrc.Waiting {
			v.Reasons = append(v.Reasons, "agent waiting")
			break
		}
	}
	v.Group = group(v, t, f)
	return v
}

func changedTips(previous, current map[string]string) bool {
	// Old completions have no baseline. Leave them available for manual repeat.
	if previous == nil {
		return false
	}
	for rel, sha := range current {
		if previous[rel] != sha {
			return true
		}
	}
	return false
}

func hasRequests(t state.Ticket) bool {
	for _, step := range t.Steps {
		if len(step.Links) > 0 {
			return true
		}
	}
	return false
}

func ifAvailable(ok bool) Status {
	if ok {
		return Available
	}
	return Pending
}

func group(v View, t state.Ticket, f Facts) Group {
	if t.Feedback != nil {
		if t.Feedback.Reply != "" {
			return NeedsYou
		}
		return WaitingFeedback
	}
	if len(v.Reasons) > 0 {
		return NeedsYou
	}
	for _, c := range t.Chats {
		if f.Agents[c.ID].State == agentsrc.Working {
			return Working
		}
	}
	waiting := false
	for _, s := range v.Steps {
		if s.Waiting() {
			waiting = true
		} else if s.Status == Running {
			return Working
		}
	}
	if waiting {
		return Waiting
	}
	if v.Stage == "" {
		return DoneGroup
	}
	return NeedsYou
}

// Labels names the touched repos with the profile's label rules, in rule
// order, each label once.
func Labels(p config.Profile, repos []gitfacts.Repo) []string {
	var out []string
	for _, rule := range p.Labels {
		for _, r := range repos {
			if ok, _ := path.Match(rule.Path, r.Rel); ok {
				out = append(out, rule.Label)
				break
			}
		}
	}
	return out
}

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

// Count is n and noun, plural unless n is 1, such as "2 new commits".
func Count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
