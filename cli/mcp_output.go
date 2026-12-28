package main

import (
	"encoding/json"
	"reflect"
	"strings"
)

const withheldResult = "The tool ran, but TrustGuard withheld its result."

func isMCPTool(name string) bool {
	return strings.HasPrefix(name, "MCP:") || strings.HasPrefix(name, "mcp__")
}

// withheldMCPOutput is the result the model reads in place of one that was refused.
func withheldMCPOutput(reason string) map[string]any {
	return map[string]any{"content": textContent(reason + ". " + withheldResult)}
}

// maskedMCPOutput is the MCP result with TrustGuard's masks applied. ok is false when
// that text cannot stand in for the whole result, so the caller withholds it: the result
// was clipped, or the answer holds no masked copy.
func maskedMCPOutput(cfg Config, in hookInput, sent, transformed map[string]any) (map[string]any, bool) {
	if len(in.ToolOutput) > cfg.MaxContentBytes {
		return nil, false
	}
	original, ok := readResult(sent)
	if !ok {
		return nil, false
	}
	masked, ok := readResult(transformed)
	if !ok || sameJSON(original, masked) {
		return nil, false
	}
	blocks, _ := masked["content"].([]any)
	// mcpResult adds a block of its own after the tool's blocks.
	var tool map[string]any
	if decodeNumbers([]byte(in.ToolOutput), &tool) == nil {
		if own, ok := tool["content"].([]any); ok && len(blocks) > len(own) {
			blocks = blocks[:len(own)]
		}
	}
	if len(blocks) == 0 {
		return nil, false
	}
	masked["content"] = blocks
	// An unchanged structuredContent is not known to be masked.
	if sameJSON(original["structuredContent"], masked["structuredContent"]) {
		delete(masked, "structuredContent")
	}
	return masked, true
}

// sameJSON compares two JSON values with numbers as float64, so a number that was
// written again in another form is not taken for a mask.
func sameJSON(a, b any) bool {
	var values [2]any
	for i, value := range []any{a, b} {
		raw, err := json.Marshal(value)
		if err != nil || json.Unmarshal(raw, &values[i]) != nil {
			return false
		}
	}
	return reflect.DeepEqual(values[0], values[1])
}

// readResult decodes the result of an evaluate payload, whether it is the result itself
// or a text block that holds it.
func readResult(payload map[string]any) (map[string]any, bool) {
	raw, err := json.Marshal(payload["result"])
	if err != nil {
		return nil, false
	}
	var result map[string]any
	if decodeNumbers(raw, &result) != nil || result == nil {
		return nil, false
	}
	if inner, ok := embeddedResult(result); ok {
		return inner, true
	}
	return result, true
}

// embeddedResult reads the result TrustGuard returns as it was sent for an MCP:<tool>
// call: one text block holding the JSON of the CallToolResult.
func embeddedResult(result map[string]any) (map[string]any, bool) {
	blocks, _ := result["content"].([]any)
	if len(blocks) != 1 {
		return nil, false
	}
	block, _ := blocks[0].(map[string]any)
	text, _ := block["text"].(string)
	var inner map[string]any
	if decodeNumbers([]byte(text), &inner) != nil {
		return nil, false
	}
	_, ok := inner["content"].([]any)
	return inner, ok
}
