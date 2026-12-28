package main

import (
	"reflect"
	"testing"
)

func TestModelIsNamedAsControlsCompareIt(t *testing.T) {
	for name, tc := range map[string]struct {
		event map[string]any
		want  any
	}{
		"model_id over the name with effort": {map[string]any{"model": "grok-4.7-high-fast", "model_id": "grok-4.7"}, map[string]any{"name": "grok-4.7", "provider": "xai"}},
		"model alone":                        {map[string]any{"model": "claude-opus-5-6"}, map[string]any{"name": "claude-opus-5-6", "provider": "anthropic"}},
		"blank model_id":                     {map[string]any{"model": "gpt-6.2", "model_id": " "}, map[string]any{"name": "gpt-6.2", "provider": "openai"}},
		"reasoning":                          {map[string]any{"model": "o4-mini"}, map[string]any{"name": "o4-mini", "provider": "openai"}},
		"gemini":                             {map[string]any{"model": "Gemini-2.5-pro"}, map[string]any{"name": "Gemini-2.5-pro", "provider": "google"}},
		"vendor in the name":                 {map[string]any{"model": "openai/gpt-6.2"}, map[string]any{"name": "openai/gpt-6.2"}},
		"unknown vendor":                     {map[string]any{"model": "composer-2.5"}, map[string]any{"name": "composer-2.5"}},
		"not text":                           {map[string]any{"model": map[string]any{"id": "x"}, "model_id": 7}, nil},
		"none":                               {map[string]any{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
			for _, event := range []map[string]any{
				{"hook_event_name": "beforeSubmitPrompt", "prompt": "hi"},
				{"hook_event_name": "preToolUse", "tool_name": "Shell", "tool_input": map[string]any{"command": "ls"}},
				{"hook_event_name": "beforeMCPExecution", "tool_name": "echo", "tool_input": "{}"},
				{"hook_event_name": "beforeReadFile", "content": "hi"},
				{"hook_event_name": "postToolUse", "tool_name": "Shell", "tool_output": "ok"},
			} {
				for key, value := range tc.event {
					event[key] = value
				}
				invokeHook(t, testConfig(srv.URL), event)
				if got := (*captured)["attributes"].(map[string]any)["model"]; !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("%s: model = %v, want %v", event["hook_event_name"], got, tc.want)
				}
			}
		})
	}
}
