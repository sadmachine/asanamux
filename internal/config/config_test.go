package config

import (
	"os"
	"path/filepath"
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
	if c.Cleanup.Interval.Duration != time.Hour || c.Cleanup.MergedInto != "origin/HEAD" || c.Sidebar.Width != 36 {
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
	if len(c.Profiles) != 2 || c.Profiles[0].Name != "fuse" || len(c.Profiles[0].Steps) != 5 || c.Profiles[1].Name != "default" {
		t.Fatalf("%+v", c.Profiles)
	}
}
