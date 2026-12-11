package ui

import (
	"cmp"
	"maps"
	"os"

	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
)

// symbolSet holds the sidebar and dialog glyphs for one font level.
type symbolSet struct {
	open, running, done string // step markers; open and done also mark commits and checkboxes
	skipped, failed     string
	expanded, collapsed string // ticket fold arrows
	cursor              string // leads the selected dialog line
	draft               string // leads the draft badge
	rule                string // fills group header lines
	border              lipgloss.Border
	states              map[string]string // chat markers by agent state, plus unknown and stopped
}

// Each set only sets what it changes: nerd falls back to unicode, unicode to
// ascii, which defines everything. The sets follow asanamate's.
var (
	asciiSymbols = symbolSet{open: "[ ]", running: "[~]", done: "[x]", skipped: "[-]", failed: "[!]",
		expanded: "-", collapsed: "+", cursor: ">", draft: "*", rule: "-", border: lipgloss.ASCIIBorder(),
		states: map[string]string{"waiting": "(!)", "working": "(~)", "completed": "(+)", "idle": "(-)", "unknown": "(?)", "stopped": "(.)"}}
	unicodeSymbols = asciiSymbols.with(symbolSet{open: "□", running: "◐", done: "✓", skipped: "–", failed: "✖",
		expanded: "▾", collapsed: "▸", cursor: "▶", draft: "✎", rule: "─", border: lipgloss.RoundedBorder(),
		states: map[string]string{"waiting": "⚠", "working": "◐", "completed": "●", "idle": "○", "unknown": "?", "stopped": "◌"}})
	// Nerd Font (Font Awesome) glyphs; needs a Nerd Font.
	nerdSymbols = unicodeSymbols.with(symbolSet{open: "", running: "", done: "", skipped: "", failed: "\U000f05d6",
		expanded: "", collapsed: "", draft: "",
		states: map[string]string{"waiting": "", "working": "", "completed": "", "idle": "", "unknown": "", "stopped": ""}})
)

var symbolSets = map[string]symbolSet{
	config.SymbolsNerd:    nerdSymbols,
	config.SymbolsUnicode: unicodeSymbols,
	config.SymbolsASCII:   asciiSymbols,
}

// with returns s with every field o sets replacing its own.
func (s symbolSet) with(o symbolSet) symbolSet {
	s.open, s.running, s.done = cmp.Or(o.open, s.open), cmp.Or(o.running, s.running), cmp.Or(o.done, s.done)
	s.skipped, s.failed = cmp.Or(o.skipped, s.skipped), cmp.Or(o.failed, s.failed)
	s.expanded, s.collapsed = cmp.Or(o.expanded, s.expanded), cmp.Or(o.collapsed, s.collapsed)
	s.cursor, s.draft, s.rule = cmp.Or(o.cursor, s.cursor), cmp.Or(o.draft, s.draft), cmp.Or(o.rule, s.rule)
	s.border = cmp.Or(o.border, s.border)
	s.states = maps.Clone(s.states)
	maps.Copy(s.states, o.states)
	return s
}

// newSymbols returns the named set, or unicode for an unknown name.
func newSymbols(set string) symbolSet {
	if s, ok := symbolSets[set]; ok {
		return s
	}
	return unicodeSymbols
}

// configSymbols picks the set the config and locale ask for.
func configSymbols(c config.Config) symbolSet { return newSymbols(c.SymbolSet(os.Getenv)) }

// check draws a checkbox.
func (s symbolSet) check(on bool) string {
	if on {
		return okStyle.Render(s.done)
	}
	return s.open
}
