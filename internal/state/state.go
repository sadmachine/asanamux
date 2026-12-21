// Package state stores asanamux's tickets, chats, and step progress in one
// JSON file. Writers take a file lock, so the sidebar and `asanamux add`
// can update it at the same time without losing changes.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

// State is everything asanamux remembers.
type State struct {
	Version          int               `json:"version"`
	PendingSelection string            `json:"pending_selection,omitempty"` // consumed once by the sidebar
	PendingNext      bool              `json:"pending_next,omitempty"`      // asks the sidebar for the next Needs-you ticket
	LastProvider     string            `json:"last_provider,omitempty"`
	LastModels       map[string]string `json:"last_models,omitempty"`
	LastEffort       string            `json:"last_effort,omitempty"`
	Tickets          []Ticket          `json:"tickets"`
}

// Ticket is one work item handed to asanamux.
type Ticket struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	URL         string               `json:"url,omitempty"`
	Branch      string               `json:"branch,omitempty"`
	Repo        string               `json:"repo"`
	Profile     string               `json:"profile"`
	Worktree    string               `json:"worktree,omitempty"`
	ContextFile string               `json:"context_file,omitempty"`
	Chats       []Chat               `json:"chats,omitempty"`
	Steps       map[string]StepState `json:"steps,omitempty"`
	Reviewed    []string             `json:"reviewed,omitempty"`
	Feedback    *Feedback            `json:"feedback,omitempty"`
	Draft       bool                 `json:"draft,omitempty"`
	Archived    bool                 `json:"archived,omitempty"`
	Added       time.Time            `json:"added"`
}

// Feedback records the latest other person's comment when waiting began.
// Reply holds the author's name until the user acknowledges it.
type Feedback struct {
	Since     time.Time `json:"since"`
	CommentID string    `json:"comment_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Reply     string    `json:"reply,omitempty"`
}

// AcknowledgeReply clears the feedback when it holds the reply in seen. A
// reply that arrived after seen was read stays.
func (t *Ticket) AcknowledgeReply(seen *Feedback) {
	f := t.Feedback
	if f != nil && seen != nil && f.Reply != "" && f.Reply == seen.Reply && f.Since.Equal(seen.Since) && f.CommentID == seen.CommentID {
		t.Feedback = nil
	}
}

// Chat is one agent session under a ticket.
type Chat struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // KindExplore or KindFix
	Provider  string          `json:"provider"`
	Model     string          `json:"model,omitempty"`
	Effort    string          `json:"effort,omitempty"`
	Pane      string          `json:"pane,omitempty"`
	Linked    bool            `json:"linked,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Dir       string          `json:"dir"`
	Options   map[string]bool `json:"options,omitempty"`
	Created   time.Time       `json:"created"`
}

// Chat kinds.
const (
	KindExplore = "explore"
	KindFix     = "fix"
)

// StepState is a step's stored progress. Steps without one are computed.
type StepState struct {
	Status string `json:"status"` // StatusRunning, StatusDone, StatusSkipped, StatusFailed
	Detail string `json:"detail,omitempty"`
	Pane   string `json:"pane,omitempty"` // a command step's pane
	// Started is when a running step started, for its elapsed time.
	Started time.Time `json:"started,omitzero"`
	// Tips records the branch tips covered by an agent or draft, by relative repo path.
	Tips map[string]string `json:"tips,omitempty"`
	// Links holds merge request URLs by repo path relative to the worktree.
	Links map[string]string `json:"links,omitempty"`
	// MRTarget and MROutput describe the last failed creation attempt.
	MRTarget string `json:"mr_target,omitempty"`
	MROutput string `json:"mr_output,omitempty"`
	// Closed distinguishes provider-confirmed closure from older versions
	// that marked the step done as soon as the requests were created.
	Closed bool `json:"closed,omitempty"`
}

// Stored step statuses.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusSkipped = "skipped"
	StatusFailed  = "failed"
)

// Ticket returns the ticket with id, or nil.
func (s *State) Ticket(id string) *Ticket {
	for i := range s.Tickets {
		if s.Tickets[i].ID == id {
			return &s.Tickets[i]
		}
	}
	return nil
}

// ForgetPanes clears the chat and step panes of open tickets. Call it when
// the tmux server has restarted: pane IDs start over with each server, so
// the stored ones could name unrelated new panes.
func (s *State) ForgetPanes() {
	for i := range s.Tickets {
		t := &s.Tickets[i]
		if t.Archived {
			continue
		}
		for j := range t.Chats {
			t.Chats[j].Pane = ""
		}
		for key, step := range t.Steps {
			step.Pane = ""
			t.Steps[key] = step
		}
	}
}

// Store reads and writes state under Dir.
type Store struct{ Dir string }

// DefaultStore uses $XDG_STATE_HOME/asanamux (default ~/.local/state).
func DefaultStore() (Store, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Store{}, err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return Store{Dir: filepath.Join(dir, "asanamux")}, nil
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ValidID rejects ticket ids that could not safely name a directory.
func ValidID(id string) error {
	if !idPattern.MatchString(id) || id == "." || id == ".." {
		return fmt.Errorf("invalid ticket id %q: use 1 to 128 letters, digits, dots, dashes, or underscores", id)
	}
	return nil
}

func (s Store) file() string { return filepath.Join(s.Dir, "state.json") }

// Load returns the saved state; no file gives an empty state.
func (s Store) Load() (State, error) {
	st := State{Version: 1}
	b, err := os.ReadFile(s.file())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s: %w", s.file(), err)
	}
	for _, t := range st.Tickets {
		for key, step := range t.Steps {
			if len(step.Links) > 0 && step.Status == StatusDone && !step.Closed {
				step.Status = StatusRunning
				t.Steps[key] = step
			}
		}
	}
	return st, nil
}

// Update loads the state under an exclusive lock, applies fn, and saves the
// result atomically. When fn fails nothing is written.
func (s Store) Update(fn func(*State) error) (State, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return State{}, err
	}
	lock, err := os.OpenFile(filepath.Join(s.Dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return State{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return State{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) //nolint:errcheck // closing releases it anyway
	st, err := s.Load()
	if err != nil {
		return st, err
	}
	if err := fn(&st); err != nil {
		return st, err
	}
	st.Version = 1
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return st, err
	}
	tmp, err := os.CreateTemp(s.Dir, "state-*.json")
	if err != nil {
		return st, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return st, err
	}
	if err := tmp.Close(); err != nil {
		return st, err
	}
	return st, os.Rename(tmp.Name(), s.file())
}

// TicketDir returns the private directory for a ticket's files, creating it.
func (s Store) TicketDir(id string) (string, error) {
	if err := ValidID(id); err != nil {
		return "", err
	}
	dir := filepath.Join(s.Dir, "tickets", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
