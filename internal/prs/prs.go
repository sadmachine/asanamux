// Package prs asks pull request providers, which speak asanamate's pull
// request protocol, for the merge requests of a set of tickets.
package prs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

// Remote is a git remote of a repo.
type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// RepoRef is a repo a ticket touched.
type RepoRef struct {
	Path    string   `json:"path"`
	Remotes []Remote `json:"remotes"`
}

// TicketRef is one ticket to look up.
type TicketRef struct {
	GID    string    `json:"gid"`
	URL    string    `json:"url"`
	Branch string    `json:"branch"`
	Repos  []RepoRef `json:"repos"`
}

// PR is a pull or merge request.
type PR struct {
	TicketGID   string `json:"ticket_gid"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	State       string `json:"state"`
	Checks      string `json:"checks,omitempty"`
	MergeStatus string `json:"merge_status,omitempty"`
	Repo        string `json:"repo"`
	Branch      string `json:"branch"`
}

var states = map[string]bool{"open": true, "draft": true, "merged": true, "closed": true}

// Lookup runs every command with the same request and merges the replies in
// order. A failing command is reported in the error; the others still count.
func Lookup(ctx context.Context, run cmdrun.Runner, commands [][]string, tickets []TicketRef) ([]PR, error) {
	if len(commands) == 0 || len(tickets) == 0 {
		return nil, nil
	}
	req, err := json.Marshal(map[string]any{"version": 1, "operation": "lookup", "tickets": tickets})
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range tickets {
		known[t.GID] = true
	}
	var out []PR
	seen := map[string]bool{}
	var errs []error
	for _, argv := range commands {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		r, err := run.Run(cctx, cmdrun.Cmd{Argv: cmdrun.Expand(argv, nil), Stdin: bytes.NewReader(req)})
		cancel()
		if err == nil && r.ExitCode != 0 {
			err = fmt.Errorf("exit %d: %s", r.ExitCode, strings.TrimSpace(r.Stderr))
		}
		var reply struct {
			PullRequests []PR `json:"pull_requests"`
		}
		if err == nil {
			err = json.Unmarshal([]byte(r.Stdout), &reply)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", argv[0], err))
			continue
		}
		for _, p := range reply.PullRequests {
			key := p.TicketGID + "\x00" + p.URL
			if !known[p.TicketGID] || !states[p.State] || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}
	return out, errors.Join(errs...)
}

func linked(list []PR, ticketID, link string) (PR, bool) {
	for _, pr := range list {
		if pr.TicketGID == ticketID && link != "" && pr.URL == link {
			return pr, true
		}
	}
	return PR{}, false
}

// Activity summarizes host work independently of the MR creation step.
type Activity int

const (
	Waiting Activity = iota
	Checking
	ChecksFailed
	Conflict
)

// LinkedActivity gives failures priority over pending work across repos.
func LinkedActivity(list []PR, ticketID string, links map[string]string) Activity {
	result := Waiting
	for _, link := range links {
		pr, ok := linked(list, ticketID, link)
		if !ok || pr.State == "closed" || pr.State == "merged" {
			continue
		}
		switch {
		case pr.MergeStatus == "conflict":
			return Conflict
		case pr.Checks == "failing":
			result = ChecksFailed
		case pr.MergeStatus == "checking" || pr.Checks == "pending":
			result = max(result, Checking)
		}
	}
	return result
}

// AllClosed matches only requests created for this ticket. Missing results
// cannot establish closure or reopen previously confirmed requests.
func AllClosed(list []PR, ticketID string, links map[string]string, previouslyClosed bool) bool {
	for _, link := range links {
		closed := previouslyClosed
		if pr, ok := linked(list, ticketID, link); ok {
			closed = pr.State == "closed" || pr.State == "merged"
		}
		if !closed {
			return false
		}
	}
	return len(links) > 0
}
