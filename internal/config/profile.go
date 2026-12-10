package config

import (
	"context"
	"fmt"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/cmdrun"
)

// Profile returns the profile with the given name.
func (c Config) Profile(name string) (Profile, bool) {
	for _, p := range c.Profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}

// MatchProfile returns the first profile whose match command exits 0 in repo.
// A profile without a match command always matches.
func (c Config) MatchProfile(ctx context.Context, run cmdrun.Runner, repo string) (Profile, error) {
	for _, p := range c.Profiles {
		if len(p.Match) == 0 {
			return p, nil
		}
		r, err := run.Run(ctx, cmdrun.Cmd{Argv: cmdrun.Expand(p.Match, nil), Dir: repo})
		if err == nil && r.ExitCode == 0 {
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("no profile matches %s; add a profile without match as a fallback", repo)
}
