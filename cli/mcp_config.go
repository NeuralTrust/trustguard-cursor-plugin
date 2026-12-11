package main

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxMCPConfigRoots = 8
	maxMCPConfigBytes = 1 << 20
	configLookupTime  = 25 * time.Millisecond
)

// cursorServerURL verifies a hook URL against the same connection in Cursor's
// user and workspace configuration. The hook remains the source of the URL.
func cursorServerURL(raw, name, tool string, roots []string) string {
	minimized := serverURL(raw, name, tool)
	if minimized == raw || name == "" || len(roots) > maxMCPConfigRoots || strings.Contains(raw, "${") {
		return minimized
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return minimized
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss":
	default:
		return minimized
	}

	ctx, cancel := context.WithTimeout(context.Background(), configLookupTime)
	defer cancel()
	matched := make(chan bool, 1)
	go func() { matched <- configuredCursorURL(ctx, roots, name, raw) }()
	select {
	case ok := <-matched:
		if ok && ctx.Err() == nil {
			return raw
		}
	case <-ctx.Done():
	}
	return minimized
}

func configuredCursorURL(ctx context.Context, roots []string, name, raw string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	found := false
	seen := make(map[string]bool)
	for _, root := range append([]string{home}, roots...) {
		if !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) || strings.HasPrefix(root, "//") || ctx.Err() != nil {
			return false
		}
		path := filepath.Join(root, ".cursor", "mcp.json")
		if seen[path] {
			continue
		}
		seen[path] = true
		configured, exists, err := cursorConfigURL(path, name)
		if err != nil {
			return false
		}
		if exists {
			if configured != raw {
				return false
			}
			found = true
		}
	}
	return found
}

func cursorConfigURL(path, name string) (string, bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxMCPConfigBytes {
		return "", false, os.ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		return "", false, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, maxMCPConfigBytes+1))
	if err != nil || len(data) > maxMCPConfigBytes {
		return "", false, os.ErrInvalid
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(data, &config); err != nil {
		return "", false, err
	}
	if config["mcpServers"] == nil {
		return "", false, nil
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(config["mcpServers"], &servers); err != nil {
		return "", false, err
	}
	if servers[name] == nil {
		return "", false, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(servers[name], &fields); err != nil {
		return "", false, err
	}
	if fields["url"] == nil || fields["command"] != nil {
		return "", true, nil
	}
	if disabled := fields["disabled"]; disabled != nil {
		var off bool
		if err := json.Unmarshal(disabled, &off); err != nil || off {
			return "", true, nil
		}
	}
	var literal string
	if err := json.Unmarshal(fields["url"], &literal); err != nil {
		return "", true, err
	}
	return literal, true, nil
}
