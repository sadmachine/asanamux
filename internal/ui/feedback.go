package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/cmdrun"
	"github.com/sadmachine/asanamux/internal/state"
)

type comment struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

func (d Deps) latestComment(ctx context.Context, id string) (comment, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := d.Run.Run(ctx, cmdrun.Cmd{Argv: cmdrun.Expand(d.Cfg.Comment.Feedback, cmdrun.Vars{"id": id})})
	if err != nil {
		return comment{}, err
	}
	if r.ExitCode != 0 {
		return comment{}, fmt.Errorf("comment.feedback exited %d: %s", r.ExitCode, strings.TrimSpace(r.Stderr))
	}
	var c *comment
	if err := json.Unmarshal([]byte(r.Stdout), &c); err != nil {
		return comment{}, fmt.Errorf("comment.feedback: %w", err)
	}
	if c == nil {
		return comment{}, nil
	}
	c.Author = strings.TrimSpace(c.Author)
	if c.ID == "" || c.CreatedAt.IsZero() || c.Author == "" || strings.IndexFunc(c.Author, unicode.IsControl) >= 0 {
		return comment{}, fmt.Errorf("comment.feedback: invalid id, author or created_at")
	}
	return *c, nil
}

type feedbackMsg struct {
	id       string
	baseline comment
	err      error
}

func (m *Model) toggleFeedback(id string) tea.Cmd {
	if f := m.ticket(id).Feedback; f != nil {
		if f.Reply != "" {
			m.status = "Reply from " + f.Reply + " · acknowledge it with " + cmp.Or(m.keys("acknowledge"), "keys.acknowledge") + " first"
			return nil
		}
		m.setFeedback(id, f, nil)
		return nil
	}
	if m.startingFeedback != "" {
		m.status = "Checking feedback for " + m.startingFeedback
		return nil
	}
	m.startingFeedback = id
	m.status = "Checking feedback for " + id
	d := m.deps
	return func() tea.Msg {
		c, err := d.latestComment(context.Background(), id)
		return feedbackMsg{id, c, err}
	}
}

// acknowledgeReply clears a reply the user has seen.
func (m *Model) acknowledgeReply(id string) {
	f := m.ticket(id).Feedback
	if f == nil || f.Reply == "" {
		m.status = "no reply to acknowledge"
		return
	}
	m.setFeedback(id, f, nil)
}

func (m *Model) startWait(msg feedbackMsg) {
	m.startingFeedback = ""
	m.status = ""
	if m.fail(msg.err) {
		return
	}
	c := msg.baseline
	m.setFeedback(msg.id, nil, &state.Feedback{Since: m.deps.Now(), CommentID: c.ID, CreatedAt: c.CreatedAt})
}

// Compare instants across the JSON round trip, which drops monotonic time.
func sameFeedback(a, b *state.Feedback) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Since.Equal(b.Since) && a.CommentID == b.CommentID && a.Reply == b.Reply
}

func (m *Model) setFeedback(id string, expected, next *state.Feedback) {
	st, err := m.deps.Store.Update(func(s *state.State) error {
		t := s.Ticket(id)
		if t == nil || t.Archived {
			return fmt.Errorf("ticket %s no longer active", id)
		}
		// Do not acknowledge a reply that arrived after the last refresh.
		if !sameFeedback(t.Feedback, expected) {
			return fmt.Errorf("feedback changed for %s, retry", id)
		}
		t.Feedback = next
		return nil
	})
	if !m.fail(err) {
		m.st = st
		m.evaluate()
		if m.refreshing {
			m.refreshAgain = true
		}
	}
}

// A deleted comment can expose an older one. Never move the checkpoint back.
func (d Deps) checkFeedback(ctx context.Context, t *state.Ticket) error {
	c, err := d.latestComment(ctx, t.ID)
	f := t.Feedback
	if err != nil || c.ID == "" || c.ID == f.CommentID || c.CreatedAt.Before(f.CreatedAt) {
		return err
	}
	st, err := d.Store.Update(func(s *state.State) error {
		current := s.Ticket(t.ID)
		// A slow lookup may finish after cancellation or a new wait.
		if current != nil && !current.Archived && sameFeedback(current.Feedback, f) {
			current.Feedback.Reply = c.Author
		}
		return nil
	})
	if err == nil {
		if current := st.Ticket(t.ID); current != nil {
			*t = *current
		}
	}
	return err
}
