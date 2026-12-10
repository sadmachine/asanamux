package config

import (
	"context"
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

func TestMatchProfile(t *testing.T) {
	c := Config{Profiles: []Profile{
		{Name: "a", Match: []string{"check-a"}},
		{Name: "b", Match: []string{"check-b"}},
		{Name: "c"},
	}}
	f := &cmdrun.Fake{Reply: func(cmd cmdrun.Cmd) (cmdrun.Result, error) {
		if cmd.Argv[0] == "check-a" {
			return cmdrun.Result{ExitCode: 1}, nil
		}
		return cmdrun.Result{}, nil
	}}
	p, err := c.MatchProfile(context.Background(), f, "/repo")
	if err != nil || p.Name != "b" {
		t.Fatalf("%v %v", p.Name, err)
	}
	for _, call := range f.Recorded() {
		if call.Dir != "/repo" {
			t.Fatalf("dir = %q", call.Dir)
		}
	}
}

func TestMatchProfileNoMatchUsesUnconditional(t *testing.T) {
	c := Config{Profiles: []Profile{{Name: "a", Match: []string{"x"}}, {Name: "c"}}}
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) { return cmdrun.Result{ExitCode: 1}, nil }}
	p, err := c.MatchProfile(context.Background(), f, "/repo")
	if err != nil || p.Name != "c" {
		t.Fatalf("%v %v", p.Name, err)
	}
}

func TestMatchProfileNone(t *testing.T) {
	c := Config{Profiles: []Profile{{Name: "a", Match: []string{"x"}}}}
	f := &cmdrun.Fake{Reply: func(cmdrun.Cmd) (cmdrun.Result, error) { return cmdrun.Result{ExitCode: 1}, nil }}
	if _, err := c.MatchProfile(context.Background(), f, "/repo"); err == nil {
		t.Fatal("want error")
	}
}

func TestProfileByName(t *testing.T) {
	c := Config{Profiles: []Profile{{Name: "a"}, {Name: "b"}}}
	if p, ok := c.Profile("b"); !ok || p.Name != "b" {
		t.Fatal("lookup")
	}
	if _, ok := c.Profile("z"); ok {
		t.Fatal("unknown found")
	}
}
