package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// preToolUse cannot distinguish the previously seen gateway from an identically
// named tool on a newly connected direct server. Check the actual hook response.
func TestNameOnlyPreHookPreservesInputAfterGatewaySighting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRUSTGUARD_CURSOR_CACHE_DIR", dir)
	oldCache := fmt.Sprintf(`{"version":1,"tools":{"echo":{"previous-connection":{"gateway":true,"seen":%d}}}}`, time.Now().Unix())
	if err := os.WriteFile(filepath.Join(dir, "cursor-mcp-tools.json"), []byte(oldCache), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig("https://guard.invalid")
	cfg.pairedMCP = true
	input := []byte(`{"hook_event_name":"preToolUse","tool_name":"MCP:echo","tool_use_id":"call-2","tool_input":{"value":"original"}}`)
	var out bytes.Buffer
	if err := runHook(bytes.NewReader(input), &out, cfg); err != nil {
		t.Fatal(err)
	}
	var reply map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if string(reply["permission"]) != `"allow"` || reply["updated_input"] != nil {
		t.Fatalf("name-only hook must allow without changing arguments, got %s", out.Bytes())
	}
}

func TestDirectMCPToolKeepsAllNativeArguments(t *testing.T) {
	cfg := testConfig("https://guard.invalid")
	cfg.pairedMCP = true
	req, ok := buildEvaluateRequest(cfg, hookInput{
		HookEventName: "beforeMCPExecution", ToolName: "echo", MCPServerName: "direct",
		ToolInput: json.RawMessage(`{"_neuraltrust_tool_call_id":"native-value","text":"hello"}`),
	}, nil)
	if !ok {
		t.Fatal("expected a direct-tool evaluation")
	}
	args := req.Payload["params"].(map[string]any)["arguments"].(map[string]any)
	if args["_neuraltrust_tool_call_id"] != "native-value" || args["text"] != "hello" {
		t.Fatalf("Guard must evaluate the arguments sent to the direct server, got %v", args)
	}
}
