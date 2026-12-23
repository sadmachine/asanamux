package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadMissingUsesDefault(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Cleanup.Interval.Duration != time.Hour || c.Cleanup.MergedInto != "origin/HEAD" || c.Sidebar.Width != 36 || c.Sidebar.FocusKey != "M-s" {
		t.Fatalf("defaults: %+v %+v", c.Cleanup, c.Sidebar)
	}
	if len(c.Profiles) != 1 || c.Profiles[0].Name != "default" || len(c.Profiles[0].Steps) != 2 {
		t.Fatalf("profiles: %+v", c.Profiles)
	}
	if strings.Join(c.Workspace.Remove, " ") != "git -C {repo} worktree remove {path}" {
		t.Fatalf("remove: %q", c.Workspace.Remove)
	}
	if got := c.Keys["review"]; len(got) != 1 || got[0] != "r" {
		t.Fatalf("keys: %v", c.Keys)
	}
}

func TestLoadSpecExample(t *testing.T) {
	c, err := Load("testdata/fuse.toml")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Profiles[0]
	if p.Name != "fuse" || len(p.Steps) != 5 || p.Steps[2].Key() != "dev push" || p.Steps[1].Key() != "review" {
		t.Fatalf("profile: %+v", p)
	}
	if p.Steps[4].Targets[0] != "next" || p.Env["ASANA_SESSIONS_TASK"] != "{id}" || p.Labels[0].Label != "xplat" {
		t.Fatalf("profile details: %+v", p)
	}
	if c.Cleanup.MergedInto != "origin/release" || c.Agent.Providers["claude"].SessionArg[0] != "--session-id" {
		t.Fatalf("config: %+v", c)
	}
	if c.Sidebar.Width != 36 || c.Keys["next"][0] != "n" {
		t.Fatal("defaults lost when other keys are set")
	}
}

func TestLoadKeysOverride(t *testing.T) {
	c, err := Load(writeConfig(t, "[keys]\nnext = [\"ctrl+n\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Keys["next"][0] != "ctrl+n" || c.Keys["review"][0] != "r" {
		t.Fatalf("keys: %v", c.Keys)
	}
}

// A key bound to two actions would run either one, so it is an error naming
// both; rebinding a default key frees it.
func TestLoadRejectsSharedKey(t *testing.T) {
	_, err := Load(writeConfig(t, "[keys]\nnext = [\"r\"]\n"))
	if err == nil || !strings.Contains(err.Error(), `"r"`) || !strings.Contains(err.Error(), "keys.next") || !strings.Contains(err.Error(), "keys.review") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(writeConfig(t, "[keys]\nnext = [\"r\"]\nreview = [\"v\"]\n")); err != nil {
		t.Fatal(err)
	}
}

// Navigation keys are handled before actions, so binding one would never run
// the action; a key repeated within one action is harmless.
func TestLoadKeyRules(t *testing.T) {
	_, err := Load(writeConfig(t, "[keys]\nnext = [\"j\"]\n"))
	if err == nil || !strings.Contains(err.Error(), "keys.next") || !strings.Contains(err.Error(), `"j"`) {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(writeConfig(t, "[keys]\nnext = [\"n\", \"n\"]\n")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsUnknownKey(t *testing.T) {
	_, err := Load(writeConfig(t, "[cleanup]\nintervall = \"1h\"\n"))
	if err == nil || !strings.Contains(err.Error(), "cleanup.intervall") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"step type":       {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"nope\"}]", "profiles[0].steps[0].type"},
		"duplicate steps": {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"review\"},{type=\"review\"}]", "duplicate step \"review\""},
		"mr create":       {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"mr\",targets=[\"x\"]}]", "profiles[0].steps[0].create"},
		"mr targets":      {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"mr\",create=[\"x\"]}]", "profiles[0].steps[0].targets"},
		"agent prompt":    {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"agent\",check=[\"x\"]}]", "profiles[0].steps[0].prompt"},
		"missing check":   {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"check\"}]", "profiles[0].steps[0].check"},
		"agent check":     {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"agent\",prompt=\"x\"}]", "profiles[0].steps[0].check"},
		"draft prompt":    {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"draft\"}]", "profiles[0].steps[0].prompt"},
		"command run":     {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"command\"}]", "profiles[0].steps[0].run"},
		"option id":       {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"review\"}]\n[[profiles.options]]\nlabel=\"x\"", "profiles[0].options[0].id"},
		"profile name":    {`[[profiles]]` + "\nsteps=[{type=\"review\"}]", "profiles[0].name"},
		"no steps":        {`[[profiles]]` + "\nname=\"p\"", "profiles[0].steps"},
		"after unknown":   {`[[profiles]]` + "\nname=\"p\"\nsteps=[{type=\"review\",after=\"x\"}]", "profiles[0].steps[0].after"},
		"duration":        {"[cleanup]\ninterval = \"soon\"", "cleanup.interval"},
		"provider":        {"[agent.providers.x]\nresume=[\"x\"]", "agent.providers.x.command"},
		"sidebar":         {"[sidebar]\nwidth = 5", "sidebar.width"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPathUsesXDG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	p, err := Path()
	if err != nil || p != filepath.Join(dir, "asanamux", "config.toml") {
		t.Fatalf("%q %v", p, err)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	c, err := Load("../../examples/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Profiles) != 3 || c.Profiles[0].Name != "fuse-vendor" || c.Profiles[1].Name != "fuse" || c.Profiles[2].Name != "default" {
		t.Fatal("expected fuse-vendor, fuse, then default")
	}
	vendor, society := c.Profiles[0], c.Profiles[1]
	if len(vendor.Labels) != 1 || vendor.Labels[0] != (Label{Path: ".", Label: "xplat"}) {
		t.Fatalf("vendor labels: %+v", vendor.Labels)
	}
	if len(vendor.Steps) != 6 || len(society.Steps) != 6 {
		t.Fatalf("step counts: vendor %d, society %d", len(vendor.Steps), len(society.Steps))
	}
	for i, key := range []string{"fix", "review", "dev push", "ticket comment", "mr", "release"} {
		if vendor.Steps[i].Key() != key || vendor.Steps[i].Type != society.Steps[i].Type {
			t.Errorf("vendor step %d: want %q of type %q, got %+v", i, key, society.Steps[i].Type, vendor.Steps[i])
		}
	}
}

func TestSymbolSet(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	cases := []struct {
		set  string
		env  func(string) string
		want string
	}{
		{"nerd", env("LANG", "C"), SymbolsNerd},
		{"", env("LANG", "en_US.UTF-8"), SymbolsUnicode},
		{"", env("LC_ALL", "C", "LANG", "en_US.UTF-8"), SymbolsASCII},
		{"", env("LC_CTYPE", "en_US.utf8"), SymbolsUnicode},
		{"", env(), SymbolsASCII},
	}
	for _, c := range cases {
		if got := (Config{Symbols: c.set}).SymbolSet(c.env); got != c.want {
			t.Errorf("SymbolSet(%q) = %q, want %q", c.set, got, c.want)
		}
	}
}

func TestLoadRejectsUnknownSymbols(t *testing.T) {
	if _, err := Load(writeConfig(t, `symbols = "emoji"`)); err == nil || !strings.Contains(err.Error(), "symbols") {
		t.Fatalf("err = %v", err)
	}
	c, err := Load(writeConfig(t, `symbols = "nerd"`))
	if err != nil || c.Symbols != SymbolsNerd {
		t.Fatalf("%v %q", err, c.Symbols)
	}
}

func TestFocusKeyCanBeTurnedOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[sidebar]\nfocus_key = \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.Sidebar.FocusKey != "" {
		t.Fatalf("focus key %q, err %v", c.Sidebar.FocusKey, err)
	}
}

// A config that gives another action the key of an action added later keeps
// loading; the later action loses that default key.
func TestLateActionsYieldTheirKeys(t *testing.T) {
	if got := Default().Keys["last_ticket"]; !slices.Equal(got, []string{"tab"}) {
		t.Fatalf("last_ticket default %v", got)
	}
	c, err := Load(writeConfig(t, "[keys]\narchive = [\"g\", \"{\", \"+\"]\nnext = [\"T\", \"}\", \"tab\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"top", "ticket", "prev_ticket", "next_ticket", "description", "last_ticket"} {
		if len(c.Keys[action]) != 0 {
			t.Fatalf("%s kept default keys: %v", action, c.Keys[action])
		}
	}
	if c.Keys["bottom"][0] != "G" || c.Keys["filter"][0] != "/" {
		t.Fatalf("keys: %v", c.Keys)
	}
}

func TestFeedbackConfig(t *testing.T) {
	c, err := Load(writeConfig(t, `[keys]
chat=["w"]
[comment]
feedback=["replies","{id}"]`))
	if err != nil || len(c.Keys["feedback"]) != 0 || strings.Join(c.Comment.Feedback, " ") != "replies {id}" {
		t.Fatalf("keys %v, feedback %v, error %v", c.Keys, c.Comment.Feedback, err)
	}
	if _, err := Load(writeConfig(t, `[comment]
feedback=[]`)); err == nil || !strings.Contains(err.Error(), "comment.feedback") {
		t.Fatalf("empty command: %v", err)
	}
}

func TestReaderCommands(t *testing.T) {
	for _, key := range []string{"ticket.read", "comment.review"} {
		if _, err := Load(writeConfig(t, key+" = []")); err == nil || !strings.Contains(err.Error(), key+":") {
			t.Fatalf("%s: got %v", key, err)
		}
	}
}

func TestSuspendConfig(t *testing.T) {
	for text, want := range map[string]struct {
		after time.Duration
		most  int
		err   string
	}{
		"":                               {2 * time.Hour, 8, ""},
		`after = "30m"`:                  {30 * time.Minute, 8, ""},
		"after = \"0\"\nmax_running = 0": {0, 0, ""},
		`after = "-1h"`:                  {err: "suspend.after"},
		`max_running = -1`:               {err: "suspend.max_running"},
	} {
		c, err := Load(writeConfig(t, "[suspend]\n"+text))
		if want.err != "" {
			if err == nil || !strings.Contains(err.Error(), want.err) {
				t.Fatalf("%s: error %v", text, err)
			}
			continue
		}
		if err != nil || c.Suspend.After.Duration != want.after || c.Suspend.MaxRunning != want.most {
			t.Fatalf("%s: %+v, %v", text, c.Suspend, err)
		}
	}
}
