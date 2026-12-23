// Package config loads asanamux's TOML config: the commands it uses to reach
// other tools, and the workflow profiles tickets run through.
package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the whole config file.
type Config struct {
	Symbols string `toml:"symbols"`
	Inbox   struct {
		Filter string `toml:"filter"`
		Repo   string `toml:"repo"`
	} `toml:"inbox"`
	Ticket struct {
		// Read opens the interactive ticket reader for {id}.
		Read []string `toml:"read"`
		Show []string `toml:"show"`
	} `toml:"ticket"`
	Comment struct {
		// Review opens the saved draft editor for {id}.
		Review []string `toml:"review"`
		Draft  []string `toml:"draft"`
		// Feedback returns the newest comment from another person, or JSON null.
		Feedback    []string `toml:"feedback"`
		DraftExists []string `toml:"draft_exists"`
	} `toml:"comment"`
	Agents struct {
		Command []string            `toml:"command"`
		States  map[string][]string `toml:"states"`
	} `toml:"agents"`
	PullRequests struct {
		Commands [][]string `toml:"commands"`
	} `toml:"pull_requests"`
	Agent struct {
		Providers map[string]Provider `toml:"providers"`
	} `toml:"agent"`
	Workspace struct {
		Create []string `toml:"create"`
		Remove []string `toml:"remove"`
	} `toml:"workspace"`
	Cleanup struct {
		Interval   Duration `toml:"interval"`
		MergedInto string   `toml:"merged_into"`
	} `toml:"cleanup"`
	Suspend struct {
		// After is how long a pane stays parked before it is suspended, and
		// MaxRunning how many parked panes keep running; 0 disables each.
		After      Duration `toml:"after"`
		MaxRunning int      `toml:"max_running"`
	} `toml:"suspend"`
	Sidebar struct {
		Width int `toml:"width"`
		// FocusKey is the tmux key that moves focus back to the sidebar from
		// any pane of the asanamux session; empty binds none.
		FocusKey string `toml:"focus_key"`
	} `toml:"sidebar"`
	Keys     map[string][]string `toml:"keys"`
	Profiles []Profile           `toml:"profiles"`
}

// Provider starts and resumes one coding agent CLI.
type Provider struct {
	Command    []string `toml:"command"`
	Resume     []string `toml:"resume"`
	SessionArg []string `toml:"session_arg"`
}

// Profile is a workflow for the repos its Match command accepts.
type Profile struct {
	Name    string            `toml:"name"`
	Match   []string          `toml:"match"`
	Base    string            `toml:"base"`
	Repos   []string          `toml:"repos"`
	Env     map[string]string `toml:"env"`
	Prompt  string            `toml:"prompt"`
	Labels  []Label           `toml:"labels"`
	Options []Option          `toml:"options"`
	Steps   []Step            `toml:"steps"`
}

// Label names the touched repos whose path relative to the worktree matches Path.
type Label struct {
	Path  string `toml:"path"`
	Label string `toml:"label"`
}

// Option is a yes/no question asked when a chat starts.
type Option struct {
	ID      string `toml:"id"`
	Label   string `toml:"label"`
	Prompt  string `toml:"prompt"`
	Default bool   `toml:"default"`
}

// Step is one unit of a profile's workflow.
type Step struct {
	Type    string   `toml:"type"`
	Name    string   `toml:"name"`
	Prompt  string   `toml:"prompt"`
	After   string   `toml:"after"`
	Check   []string `toml:"check"`
	Run     []string `toml:"run"`
	Create  []string `toml:"create"`
	Targets []string `toml:"targets"`
	Auto    bool     `toml:"auto"`
}

// Step types.
const (
	StepChat    = "chat"
	StepReview  = "review"
	StepAgent   = "agent"
	StepCommand = "command"
	StepDraft   = "draft"
	StepMR      = "mr"
	StepCheck   = "check"
)

// Key identifies a step within its profile: its name, else its type.
func (s Step) Key() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Type
}

// Duration is a time.Duration written as text, such as "1h".
type Duration struct{ time.Duration }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// DefaultKeys maps each sidebar action to its default keys.
var DefaultKeys = map[string][]string{
	"show": {"enter"}, "ticket": {"T"}, "chat": {"c"}, "sessions": {"C"}, "next": {"n"}, "mark": {"x"}, "review": {"r"},
	"reviewed": {"space"}, "next_commit": {"]"}, "prev_commit": {"["}, "note": {"N"}, "description": {"+"},
	"feedback": {"w"}, "acknowledge": {"a"}, "dismiss": {"d"}, "cleanup": {"K"}, "archive": {"A"}, "reload": {"R"}, "help": {"?"}, "quit": {"q"},
	"prev_ticket": {"{"}, "next_ticket": {"}"}, "last_ticket": {"tab"}, "palette": {":"}, "top": {"g"}, "bottom": {"G"}, "filter": {"/"},
}

// lateActions were added after configs were written against the others.
// Their default keys give way to a key the config gives another action, so
// those configs keep loading.
var lateActions = []string{"ticket", "top", "bottom", "filter", "feedback", "acknowledge", "prev_ticket", "next_ticket", "description", "sessions", "last_ticket", "palette"}

// NavKeys move, expand, and quit in the sidebar. They are handled before
// actions (ui.Model.key), so no action may use them.
var NavKeys = []string{"up", "down", "left", "right", "k", "j", "h", "l", "ctrl+c"}

// sharedKey fails when one key is bound to two actions, or to an action and
// navigation.
func (c Config) sharedKey() error {
	owner := map[string]string{}
	for _, action := range slices.Sorted(maps.Keys(c.Keys)) {
		for _, k := range c.Keys[action] {
			if slices.Contains(NavKeys, k) {
				return fmt.Errorf("keys.%s uses %q, which the sidebar keeps for moving around", action, k)
			}
			if prev, ok := owner[k]; ok && prev != action {
				return fmt.Errorf("keys.%s and keys.%s both use %q", prev, action, k)
			}
			owner[k] = action
		}
	}
	return nil
}

// Default returns the config used when no file exists.
func Default() Config {
	var c Config
	c.Ticket.Read = []string{"asanamate", "read", "{id}"}
	c.Comment.Review = []string{"asanamate", "read", "--comment", "{id}"}
	c.Comment.Feedback = []string{"asanamate", "show", "--format", "feedback", "{id}"}
	c.Workspace.Remove = []string{"git", "-C", "{repo}", "worktree", "remove", "{path}"}
	c.Cleanup.Interval = Duration{time.Hour}
	c.Cleanup.MergedInto = "origin/HEAD"
	c.Suspend.After = Duration{2 * time.Hour}
	c.Suspend.MaxRunning = 8
	c.Sidebar.Width = 36
	c.Sidebar.FocusKey = "M-s"
	c.Profiles = []Profile{defaultProfile()}
	c.Keys = map[string][]string{}
	for k, v := range DefaultKeys {
		c.Keys[k] = v
	}
	return c
}

func defaultProfile() Profile {
	return Profile{Name: "default", Steps: []Step{{Type: StepChat, Name: "fix"}, {Type: StepReview}}}
}

// Path returns $XDG_CONFIG_HOME/asanamux/config.toml (default ~/.config).
func Path() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "asanamux", "config.toml"), nil
}

// Symbol sets, from most to least capable terminal font.
const (
	SymbolsNerd    = "nerd"
	SymbolsUnicode = "unicode"
	SymbolsASCII   = "ascii"
)

// SymbolSet returns the symbol set to use. When none is configured it is
// unicode if the locale is UTF-8, else ascii; nerd is opt-in, since no
// terminal reports its font.
func (c Config) SymbolSet(getenv func(string) string) string {
	if c.Symbols != "" {
		return c.Symbols
	}
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToLower(getenv(k)); v != "" {
			if strings.Contains(v, "utf-8") || strings.Contains(v, "utf8") {
				return SymbolsUnicode
			}
			return SymbolsASCII
		}
	}
	return SymbolsASCII
}

// Load reads the config at path on top of Default. A missing file gives the
// defaults; an unknown key or invalid value is an error naming the key.
func Load(path string) (Config, error) {
	c := Default()
	keys := c.Keys
	c.Keys, c.Profiles = nil, nil
	md, err := toml.DecodeFile(path, &c)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		names := make([]string, len(un))
		for i, k := range un {
			names[i] = k.String()
		}
		return c, fmt.Errorf("%s: unknown key %s", path, strings.Join(names, ", "))
	}
	for action, v := range c.Keys {
		if _, ok := keys[action]; !ok {
			return c, fmt.Errorf("%s: keys.%s: unknown action", path, action)
		}
		keys[action] = v
	}
	for _, late := range lateActions {
		if _, set := c.Keys[late]; set {
			continue
		}
		keys[late] = slices.DeleteFunc(slices.Clone(keys[late]), func(k string) bool {
			for action, v := range c.Keys {
				if action != late && slices.Contains(v, k) {
					return true
				}
			}
			return false
		})
	}
	c.Keys = keys
	if err := c.sharedKey(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if len(c.Profiles) == 0 {
		c.Profiles = []Profile{defaultProfile()}
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c Config) validate() error {
	switch c.Symbols {
	case "", SymbolsNerd, SymbolsUnicode, SymbolsASCII:
	default:
		return fmt.Errorf("symbols: %q is not nerd, unicode, or ascii", c.Symbols)
	}
	for _, cmd := range []struct {
		key  string
		argv []string
	}{{"ticket.read", c.Ticket.Read}, {"comment.review", c.Comment.Review}} {
		if len(cmd.argv) < 2 || strings.TrimSpace(cmd.argv[0]) == "" || strings.Contains(cmd.argv[0], "{id}") ||
			!slices.ContainsFunc(cmd.argv[1:], func(arg string) bool { return strings.Contains(arg, "{id}") }) {
			return fmt.Errorf("%s: command with an {id} argument required", cmd.key)
		}
	}
	if len(c.Comment.Feedback) == 0 || strings.TrimSpace(c.Comment.Feedback[0]) == "" {
		return errors.New("comment.feedback: command required")
	}
	if c.Sidebar.Width < 20 {
		return errors.New("sidebar.width: want at least 20")
	}
	if c.Cleanup.Interval.Duration <= 0 {
		return errors.New("cleanup.interval: want a positive duration")
	}
	if c.Suspend.After.Duration < 0 {
		return errors.New("suspend.after: want a duration such as \"2h\", or \"0\" for no limit")
	}
	if c.Suspend.MaxRunning < 0 {
		return errors.New("suspend.max_running: want 0 (no limit) or more")
	}
	names := make([]string, 0, len(c.Agent.Providers))
	for n := range c.Agent.Providers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if len(c.Agent.Providers[n].Command) == 0 {
			return fmt.Errorf("agent.providers.%s.command: required", n)
		}
	}
	for i, p := range c.Profiles {
		if err := p.validate(); err != nil {
			return fmt.Errorf("profiles[%d].%w", i, err)
		}
	}
	return nil
}

func (p Profile) validate() error {
	if p.Name == "" {
		return errors.New("name: required")
	}
	if len(p.Steps) == 0 {
		return errors.New("steps: want at least one step")
	}
	for i, o := range p.Options {
		if o.ID == "" {
			return fmt.Errorf("options[%d].id: required", i)
		}
	}
	seen := map[string]bool{}
	for i, s := range p.Steps {
		field := func(name string) error { return fmt.Errorf("steps[%d].%s: required for %s steps", i, name, s.Type) }
		switch s.Type {
		case StepChat, StepReview:
		case StepAgent, StepCheck:
			if s.Type == StepAgent && s.Prompt == "" {
				return field("prompt")
			}
			if len(s.Check) == 0 || s.Check[0] == "" {
				return field("check")
			}
		case StepDraft:
			if s.Prompt == "" {
				return field("prompt")
			}
		case StepCommand:
			if len(s.Run) == 0 {
				return field("run")
			}
		case StepMR:
			if len(s.Create) == 0 {
				return field("create")
			}
			if len(s.Targets) == 0 {
				return field("targets")
			}
		default:
			return fmt.Errorf("steps[%d].type: unknown step type %q", i, s.Type)
		}
		if seen[s.Key()] {
			return fmt.Errorf("steps[%d]: duplicate step %q", i, s.Key())
		}
		if s.After != "" && !seen[s.After] {
			return fmt.Errorf("steps[%d].after: no earlier step %q", i, s.After)
		}
		seen[s.Key()] = true
	}
	return nil
}
