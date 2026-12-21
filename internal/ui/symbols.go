package ui

import (
	"cmp"
	"maps"
	"os"

	"charm.land/lipgloss/v2"

	"github.com/sadmachine/asanamux/internal/config"
)

// symbolSet holds the sidebar and dialog glyphs for one font level. Every
// glyph is one cell wide, so the tree lines up in every set.
type symbolSet struct {
	pending, ready, done     string // step markers; open and done also mark checkboxes
	skipped, failed, waiting string
	open                     string // an unchecked box
	next                     string // the commit to review next
	spin                     []string
	cursor                   string // leads the selected dialog line
	marker                   string // the selection bar at a sidebar row's left
	gutter                   string // the section bar at an unselected row's left
	draft                    string // a ticket with a comment draft waiting
	dirty                    string // a ticket whose worktree has uncommitted changes
	rule, sectionRule        string // ticket and section dividers
	branch, last, pipe       string // tree lines: a child, the last child, a line past a child
	full, empty              string // the cells of a pipeline bar
	enter                    string // names the enter key in hints
	border                   lipgloss.Border
	states                   map[string]string // chat markers by agent state, plus unknown and stopped
}

// Each set only sets what it changes: nerd falls back to unicode, unicode to
// ascii, which defines everything. The sets follow asanamate's.
var (
	asciiSymbols = symbolSet{waiting: ":", pending: "o", ready: ">", done: "x", skipped: "-", failed: "!", open: "o", next: "*",
		spin: []string{"|", "/", "-", "\\"}, cursor: ">", marker: ">", gutter: "|", draft: "*", dirty: "*", rule: "-", sectionRule: "=",
		branch: "|-", last: "`-", pipe: "|", full: "#", empty: ".", enter: "enter", border: lipgloss.ASCIIBorder(),
		states: map[string]string{"waiting": "!", "working": "~", "completed": "+", "idle": "o", "unknown": "?", "stopped": "."}}
	unicodeSymbols = asciiSymbols.with(symbolSet{waiting: "◷", pending: "○", ready: "▶", done: "✓", skipped: "–", failed: "✖", open: "□", next: "◆",
		spin: []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}, cursor: "▶", marker: "▌", gutter: "┃", draft: "✎", dirty: "±", rule: "─", sectionRule: "━",
		branch: "├─", last: "└─", pipe: "│", full: "▰", empty: "▱", enter: "↵", border: lipgloss.RoundedBorder(),
		states: map[string]string{"waiting": "⚠", "working": "◐", "completed": "●", "idle": "○", "unknown": "?", "stopped": "◌"}})
	// Nerd Font (Font Awesome) glyphs; needs a Nerd Font.
	nerdSymbols = unicodeSymbols.with(symbolSet{waiting: "", pending: "", ready: "", done: "", skipped: "", failed: "",
		open: "", next: "", draft: "", dirty: "",
		states: map[string]string{"waiting": "", "completed": "", "idle": "", "unknown": "", "stopped": ""}})
)

var symbolSets = map[string]symbolSet{
	config.SymbolsNerd:    nerdSymbols,
	config.SymbolsUnicode: unicodeSymbols,
	config.SymbolsASCII:   asciiSymbols,
}

// with returns s with every field o sets replacing its own.
func (s symbolSet) with(o symbolSet) symbolSet {
	s.pending, s.ready, s.done = cmp.Or(o.pending, s.pending), cmp.Or(o.ready, s.ready), cmp.Or(o.done, s.done)
	s.skipped, s.failed = cmp.Or(o.skipped, s.skipped), cmp.Or(o.failed, s.failed)
	s.waiting = cmp.Or(o.waiting, s.waiting)
	s.open, s.next = cmp.Or(o.open, s.open), cmp.Or(o.next, s.next)
	if o.spin != nil {
		s.spin = o.spin
	}
	s.cursor, s.marker, s.draft, s.rule = cmp.Or(o.cursor, s.cursor), cmp.Or(o.marker, s.marker), cmp.Or(o.draft, s.draft), cmp.Or(o.rule, s.rule)
	s.gutter, s.dirty = cmp.Or(o.gutter, s.gutter), cmp.Or(o.dirty, s.dirty)
	s.sectionRule = cmp.Or(o.sectionRule, s.sectionRule)
	s.branch, s.last, s.pipe = cmp.Or(o.branch, s.branch), cmp.Or(o.last, s.last), cmp.Or(o.pipe, s.pipe)
	s.full, s.empty, s.enter = cmp.Or(o.full, s.full), cmp.Or(o.empty, s.empty), cmp.Or(o.enter, s.enter)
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
	return muted.Render(s.open)
}

// spinner is the working glyph for animation frame n.
func (s symbolSet) spinner(n int) string { return s.spin[n%len(s.spin)] }

// key names a key for hints: enter as its glyph, others as configured.
func (s symbolSet) key(k string) string {
	if k == "enter" {
		return s.enter
	}
	return k
}
