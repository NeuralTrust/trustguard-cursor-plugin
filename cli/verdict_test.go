package main

func shellPreToolUse() map[string]any {
	return map[string]any{
		"hook_event_name": "preToolUse",
		"tool_name":       "Shell",
		"tool_input":      map[string]any{"command": "false"},
		"conversation_id": "conv-1",
	}
}
