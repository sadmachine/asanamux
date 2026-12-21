package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sadmachine/asanamux/internal/config"
	"github.com/sadmachine/asanamux/internal/state"
)

func chatModel(t *testing.T) (*Model, *fakeTmux) {
	t.Helper()
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Title: "t", Profile: "p", Branch: "fix/42", Repo: t.TempDir()})
	m.deps.Cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"claude"}}, "codex": {Command: []string{"codex"}}}
	m.deps.Cfg.Profiles = []config.Profile{{Name: "p", Steps: []config.Step{{Type: "chat", Name: "fix"}},
		Options: []config.Option{{ID: "db", Label: "Update local database?", Default: true}}}}
	m.width, m.height = 100, 30 // the dialog zooms the sidebar to the whole window
	selectRow(t, m, TicketRow, "42")
	return m, ft
}

func TestChatDialogHidesHandoffWithoutNote(t *testing.T) {
	m, _ := chatModel(t)
	press(m, "c")
	if m.dialog == nil {
		t.Fatal("dialog not open")
	}
	view := m.View().Content
	if strings.Contains(view, "handoff") || !strings.Contains(view, "Update local database?") {
		t.Fatalf("view:\n%s", view)
	}
	press(m, "esc")
	dir, _ := m.deps.Store.TicketDir("42")
	_ = os.WriteFile(filepath.Join(dir, "handoff.md"), []byte("note"), 0o600)
	press(m, "c")
	if !strings.Contains(m.View().Content, "handoff") {
		t.Fatalf("view:\n%s", m.View().Content)
	}
}

func TestChatDialogBuildsRequest(t *testing.T) {
	m, _ := chatModel(t)
	m.st.LastProvider = "codex"
	press(m, "c")
	d := m.dialog.(*chatDialog)
	if d.request().Provider != "codex" || d.request().Kind != state.KindFix || !d.request().Options["db"] {
		t.Fatalf("defaults: %+v", d.request())
	}
	press(m, "right") // kind: explore
	press(m, "tab")
	press(m, "tab") // model
	press(m, "tab") // effort
	if d.request().Effort != "medium" {
		t.Fatalf("default effort: %+v", d.request())
	}
	press(m, "right")
	press(m, "space")
	if d.request().Effort != "low" {
		t.Fatalf("wrapped effort: %+v", d.request())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	press(m, "tab") // extra text
	for _, r := range "look at nav" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	press(m, "tab")
	press(m, "space") // db off
	r := d.request()
	if r.Effort != "high" || r.Kind != state.KindExplore || r.Extra != "look at nav" || r.Options["db"] || r.TicketID != "42" {
		t.Fatalf("%+v", r)
	}
}

func TestChatDialogModelsByProvider(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	cache := `{"models":[{"slug":"hidden","visibility":"hide"},{"slug":"visible","visibility":"list"}]}`
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}
	m, _ := chatModel(t)
	m.st.LastModels = map[string]string{"claude": "opus", "codex": "retired"}
	press(m, "c")
	d := m.dialog.(*chatDialog)
	if d.request().Model != "opus" {
		t.Fatalf("saved Claude model: %+v", d.request())
	}
	press(m, "tab") // agent
	press(m, "right")
	if d.request().Model != "" {
		t.Fatalf("missing model should use default: %+v", d.request())
	}
	press(m, "tab") // model
	press(m, "right")
	if r := d.request(); r.Provider != "codex" || r.Model != "visible" || !r.RememberModel || !strings.Contains(m.View().Content, "visible") {
		t.Fatalf("Codex selection: %+v", r)
	}
	press(m, "up")
	press(m, "left")
	if d.request().Model != "opus" {
		t.Fatalf("Claude selection changed: %+v", d.request())
	}
	press(m, "right")
	if d.request().Model != "visible" {
		t.Fatalf("Codex selection lost: %+v", d.request())
	}
}

func TestChatDialogSubmitStartsChat(t *testing.T) {
	m, ft := chatModel(t)
	m.st.LastEffort = "low"
	press(m, "c")
	press(m, "right") // explore, no worktree needed
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.dialog != nil || cmd == nil {
		t.Fatal("dialog still open or no start command")
	}
	m.Update(cmd())
	if got := ft.called("tmux respawn-pane"); len(got) != 1 || !strings.Contains(got[0], "sh -c "+`exec "$@"`) || !strings.HasSuffix(got[0], "claude --effort low") {
		t.Fatalf("%v", got)
	}
	if m.shown == "%2" {
		t.Fatal("new chat not shown")
	}
	s, _ := m.deps.Store.Load()
	if len(s.Ticket("42").Chats) != 1 {
		t.Fatal("chat not saved")
	}
}

func TestEnterResumesStoppedChat(t *testing.T) {
	ft := &fakeTmux{panes: map[string]bool{"%1": true, "%2": true}}
	m, _ := newTestModel(t, ft, state.Ticket{ID: "42", Profile: "default", Repo: t.TempDir(),
		Chats: []state.Chat{{ID: "c1", Kind: "fix", Pane: "%9", SessionID: "s1", Provider: "claude", Dir: t.TempDir()}}})
	m.deps.Cfg.Agent.Providers = map[string]config.Provider{"claude": {Command: []string{"claude"}, Resume: []string{"claude", "--resume", "{session_id}"}}}
	selectRow(t, m, ChatRow, "c1")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("no resume command")
	}
	m.Update(cmd())
	if got := ft.called("tmux respawn-pane"); len(got) != 1 || !strings.HasSuffix(got[0], "claude --resume s1") {
		t.Fatalf("%v", got)
	}
}

func TestChatDialogTakesPaste(t *testing.T) {
	m, _ := chatModel(t)
	press(m, "c")
	m.Update(tea.PasteMsg{Content: "see the\nstack trace"})
	if got := m.dialog.(*chatDialog).request().Extra; got != "see the\nstack trace" {
		t.Fatalf("extra %q", got)
	}
}

func TestChatDialogEditsWrappedContext(t *testing.T) {
	m, _ := chatModel(t)
	press(m, "c")
	d := m.dialog.(*chatDialog)
	press(m, "tab") // agent
	press(m, "tab") // model
	press(m, "tab") // effort
	press(m, "tab") // extra context
	m.View()

	// Leave room for part of the last word. The whole word wraps.
	first := strings.Repeat("a", 60) // 65 columns in the test dialog
	m.Update(tea.PasteMsg{Content: first + " abcdef"})
	m.View()
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	press(m, "z")
	press(m, "down")
	press(m, "right")
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got, want := d.request().Extra, first[:4]+"z"+first[4:]+" abcde"; got != want {
		t.Fatalf("extra %q, want %q", got, want)
	}
}

func TestChatDialogEditsPastedContext(t *testing.T) {
	m, _ := chatModel(t)
	press(m, "c")
	d := m.dialog.(*chatDialog)
	m.Update(tea.PasteMsg{Content: "12345\r\nx\n界ab"})
	press(m, "tab")
	press(m, "tab")
	press(m, "tab")
	press(m, "tab") // extra context
	m.View()

	// Keep display column four across a shorter line and a wide character.
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // stay in the field at the top
	m.Update(tea.PasteMsg{Content: "!"})
	if got := d.request().Extra; got != "1234!5\nx\n界ab" {
		t.Fatalf("extra %q", got)
	}
	press(m, "down")
	press(m, "down")
	press(m, "down") // stay in the field at the bottom
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := d.request().Extra; got != "1234!5\nx\nab" {
		t.Fatalf("extra %q", got)
	}
}

func TestNoContextToggleKeepsFocus(t *testing.T) {
	m, _ := chatModel(t)
	press(m, "c")
	d := m.dialog.(*chatDialog)
	press(m, "up")
	press(m, "space")
	if !d.request().NoContext || len(d.request().Options) != 0 || d.promptParts() != "none" || strings.Contains(m.View().Content, "Update local database") {
		t.Fatal(m.View().Content)
	}
	d.paste(m, "instructions")
	if d.promptParts() != "extra context" {
		t.Fatal(d.promptParts())
	}
	press(m, "space")
	if d.request().NoContext || !d.request().Options["db"] {
		t.Fatalf("%+v", d.request())
	}
}
