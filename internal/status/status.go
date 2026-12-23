// Package status holds the ticket status the sidebar publishes to
// status.json, next to state.json. The sidebar is the only writer; the CLI
// and other tools read it.
package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// File is the published status.
type File struct {
	Version   int            `json:"version"`
	UpdatedAt time.Time      `json:"updated_at"`
	Server    string         `json:"server,omitempty"` // tmux "#{pid}:#{start_time}"
	Counts    map[string]int `json:"counts"`
	Tickets   []Ticket       `json:"tickets"`
}

// Ticket is one non-archived ticket's evaluated status.
type Ticket struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	URL    string    `json:"url,omitempty"`
	Branch string    `json:"branch,omitempty"`
	Group  string    `json:"group"`
	Stage  string    `json:"stage,omitempty"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since,omitzero"` // when the group and reason last changed
	Dirty  bool      `json:"dirty,omitempty"`
	Chats  []Chat    `json:"chats,omitempty"`
}

// Chat is one of a ticket's chats.
type Chat struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Live     bool   `json:"live"` // its pane is open, running or suspended
	// Suspended chats keep their pane and resume in it.
	Suspended bool `json:"suspended,omitempty"`
}

func file(dir string) string { return filepath.Join(dir, "status.json") }

// Read returns the file under dir. ok is false, with no error, when there
// is none yet.
func Read(dir string) (File, bool, error) {
	var f File
	b, err := os.ReadFile(file(dir))
	if errors.Is(err, os.ErrNotExist) {
		return f, false, nil
	}
	if err != nil {
		return f, false, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, false, fmt.Errorf("%s: %w", file(dir), err)
	}
	return f, true, nil
}

// Write saves f under dir atomically, readable only by the user.
func Write(dir string, f File) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f.Version = 1
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "status-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file(dir))
}

// Same reports whether f and o differ at most in UpdatedAt.
func (f File) Same(o File) bool {
	f.UpdatedAt, o.UpdatedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(f, o)
}

// Ticket returns the ticket with id, or nil.
func (f File) Ticket(id string) *Ticket {
	for i := range f.Tickets {
		if f.Tickets[i].ID == id {
			return &f.Tickets[i]
		}
	}
	return nil
}
