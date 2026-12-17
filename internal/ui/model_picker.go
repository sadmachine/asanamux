package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

type modelPicker struct {
	choices []string // Empty string leaves model selection to the CLI.
	index   int
}

func newModelPicker(provider, last string) *modelPicker {
	choices := []string{""}
	switch provider {
	case "claude":
		choices = append(choices, "sonnet", "opus", "haiku", "fable")
	case "codex":
		choices = append(choices, codexModels()...)
	default:
		return nil
	}
	return &modelPicker{choices: choices, index: max(0, slices.Index(choices, last))}
}

// Read once per dialog so opening the picker never starts a provider process.
func codexModels() []string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(dir, ".codex")
	}
	var cache struct {
		Models []struct{ Slug, Visibility string }
	}
	var models []string
	data, err := os.ReadFile(filepath.Join(home, "models_cache.json"))
	if err == nil && json.Unmarshal(data, &cache) == nil {
		for _, m := range cache.Models {
			if m.Visibility == "list" && m.Slug != "" {
				models = append(models, m.Slug)
			}
		}
	}
	if len(models) == 0 {
		return []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol"}
	}
	return models
}
