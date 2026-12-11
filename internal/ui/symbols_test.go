package ui

import (
	"testing"

	"github.com/sadmachine/asanamate/packages/asanamux/internal/config"
)

func TestSymbolSetsFallBack(t *testing.T) {
	nerd, uni, ascii := symbolSets[config.SymbolsNerd], symbolSets[config.SymbolsUnicode], symbolSets[config.SymbolsASCII]
	if nerd.open == uni.open || uni.open == ascii.open {
		t.Fatal("open marker not set per level")
	}
	if nerd.rule != uni.rule || uni.rule == ascii.rule {
		t.Fatalf("rule: nerd %q unicode %q ascii %q", nerd.rule, uni.rule, ascii.rule)
	}
	for _, s := range []symbolSet{nerd, uni, ascii} {
		for _, st := range []string{"working", "waiting", "idle", "completed", "unknown", "stopped"} {
			if s.states[st] == "" {
				t.Fatalf("no symbol for %s in %+v", st, s)
			}
		}
	}
	if newSymbols("bogus").open != uni.open {
		t.Fatal("unknown set does not fall back to unicode")
	}
}
