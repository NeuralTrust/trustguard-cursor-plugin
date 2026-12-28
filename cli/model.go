package main

import (
	"regexp"
	"strings"
)

var modelVendors = []struct {
	provider string
	name     *regexp.Regexp
}{
	{"anthropic", regexp.MustCompile(`(?i)^claude-`)},
	{"openai", regexp.MustCompile(`(?i)^(gpt-|chatgpt-|codex-|o[0-9])`)},
	{"google", regexp.MustCompile(`(?i)^gemini-`)},
	{"xai", regexp.MustCompile(`(?i)^grok-`)},
}

// stampModel names the model as a Control's Model scope compares it: provider/name.
// model_id is preferred because model can carry the effort ("grok-4.7-high-fast").
// Cursor does not report the provider, so it is set only for names of a known vendor.
func stampModel(attrs map[string]any, in hookInput) {
	name := modelText(in.ModelID)
	if name == "" {
		name = modelText(in.Model)
	}
	if name == "" {
		return
	}
	model := map[string]any{"name": name}
	if !strings.Contains(name, "/") {
		for _, vendor := range modelVendors {
			if vendor.name.MatchString(name) {
				model["provider"] = vendor.provider
				break
			}
		}
	}
	attrs["model"] = model
}

func modelText(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}
