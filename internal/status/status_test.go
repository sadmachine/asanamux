package status

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func sample() File {
	return File{
		UpdatedAt: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
		Server:    "1:2",
		Counts:    map[string]int{"needs_you": 1},
		Tickets: []Ticket{{
			ID: "42", Title: "Fix nav", Group: "needs_you", Reason: "claude idle",
			Since: time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC), Dirty: true,
			Chats: []Chat{{ID: "c1", Provider: "claude", Live: true}},
		}},
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "asanamux")
	want := sample()
	if err := Write(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Read(dir)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if got.Version != 1 || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("version/updated: %+v", got)
	}
	want.Version = 1
	if !got.Same(want) || !reflect.DeepEqual(got.Tickets[0].Chats, want.Tickets[0].Chats) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	info, err := os.Stat(filepath.Join(dir, "status.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", info.Mode(), err)
	}
}

func TestReadMissing(t *testing.T) {
	_, ok, err := Read(t.TempDir())
	if ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestReadCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(dir); err == nil {
		t.Fatal("corrupt file read without error")
	}
}

func TestSameIgnoresUpdatedAt(t *testing.T) {
	a, b := sample(), sample()
	b.UpdatedAt = b.UpdatedAt.Add(time.Hour)
	if !a.Same(b) {
		t.Fatal("files differing only in UpdatedAt are not Same")
	}
	b.Tickets[0].Reason = "other"
	if a.Same(b) {
		t.Fatal("files with different reasons are Same")
	}
}

func TestTicket(t *testing.T) {
	f := sample()
	if f.Ticket("42") == nil || f.Ticket("nope") != nil {
		t.Fatal("Ticket lookup")
	}
}
