package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLoadMissingIsEmpty(t *testing.T) {
	s, err := Store{Dir: t.TempDir()}.Load()
	if err != nil || s.Version != 1 || len(s.Tickets) != 0 {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	_, err := st.Update(func(s *State) error {
		s.Tickets = append(s.Tickets, Ticket{ID: "42", Title: "t", Chats: []Chat{{ID: "c1", Kind: "fix"}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	tk := s.Ticket("42")
	if tk == nil || tk.Title != "t" || tk.Chats[0].Kind != "fix" {
		t.Fatalf("%+v", s)
	}
	if s.Ticket("nope") != nil {
		t.Fatal("found missing ticket")
	}
}

func TestUpdateErrorWritesNothing(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	boom := errors.New("boom")
	_, err := st.Update(func(s *State) error {
		s.Tickets = append(s.Tickets, Ticket{ID: "1"})
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	s, _ := st.Load()
	if len(s.Tickets) != 0 {
		t.Fatal("wrote on error")
	}
}

func TestFilesArePrivate(t *testing.T) {
	st := Store{Dir: filepath.Join(t.TempDir(), "asanamux")}
	if _, err := st.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	dir, err := st.TicketDir("42")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Join(st.Dir, "state.json"): 0o600,
		dir:                                 0o700 | os.ModeDir,
		st.Dir:                              0o700 | os.ModeDir,
	} {
		fi, err := os.Stat(path)
		if err != nil || fi.Mode() != want {
			t.Fatalf("%s: %v %v", path, fi.Mode(), err)
		}
	}
}

func TestValidIDRejects(t *testing.T) {
	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`, "a b", strings.Repeat("a", 129)} {
		if ValidID(id) == nil {
			t.Errorf("accepted %q", id)
		}
	}
	for _, id := range []string{"1201", "ABC-12", "a.b_c"} {
		if err := ValidID(id); err != nil {
			t.Errorf("rejected %q: %v", id, err)
		}
	}
}

func TestTicketDirRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	st := Store{Dir: filepath.Join(root, "asanamux")}
	if _, err := st.TicketDir("../../escape"); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(filepath.Join(root, "escape")); !os.IsNotExist(err) {
		t.Fatal("created directory outside store")
	}
}

func TestConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := Store{Dir: dir}
			if _, err := st.Update(func(s *State) error {
				s.Tickets = append(s.Tickets, Ticket{ID: fmt.Sprint(i)})
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, _ := Store{Dir: dir}.Load()
	if len(s.Tickets) != 20 {
		t.Fatalf("got %d tickets", len(s.Tickets))
	}
}

func TestAcknowledgeReply(t *testing.T) {
	waiting := &Feedback{CommentID: "c1"}
	replied := &Feedback{CommentID: "c1", Reply: "Victoria"}
	for _, tc := range []struct {
		name      string
		now, seen *Feedback
		cleared   bool
	}{
		{"seen reply", replied, &Feedback{CommentID: "c1", Reply: "Victoria"}, true},
		{"reply arrived after seen", replied, waiting, false},
		{"still waiting", waiting, waiting, false},
		{"nothing seen", replied, nil, false},
	} {
		tk := Ticket{Feedback: tc.now}
		tk.AcknowledgeReply(tc.seen)
		if (tk.Feedback == nil) != tc.cleared {
			t.Errorf("%s: feedback %+v", tc.name, tk.Feedback)
		}
	}
}

// ForgetPanes clears the panes of open tickets only; their IDs belonged to
// a tmux server that is gone.
func TestForgetPanes(t *testing.T) {
	withPanes := func(id string, archived bool) Ticket {
		return Ticket{ID: id, Archived: archived, Chats: []Chat{{ID: "c" + id, Pane: "%1"}},
			Steps: map[string]StepState{"build": {Status: StatusRunning, Pane: "%2"}}}
	}
	s := State{Tickets: []Ticket{withPanes("1", false), withPanes("2", true)}}
	s.ForgetPanes()
	open, archived := s.Ticket("1"), s.Ticket("2")
	if open.Chats[0].Pane != "" || open.Steps["build"].Pane != "" || open.Steps["build"].Status != StatusRunning {
		t.Fatalf("open ticket: %+v", open)
	}
	if archived.Chats[0].Pane != "%1" || archived.Steps["build"].Pane != "%2" {
		t.Fatalf("archived ticket: %+v", archived)
	}
}
