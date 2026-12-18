package main

import "strings"

// serverURL returns an endpoint suitable for a connector cache or hook report.
// names are independently reported connection and tool names.
func serverURL(raw string, names ...string) string {
	u := parseServerURL(strings.TrimSpace(raw))
	if u == nil {
		return ""
	}
	// Do not return or cache a partial route. Validate only complete endpoints.
	path := u.EscapedPath()
	origin := serverOrigin(u)
	if len(origin)+len(path) > maxServerURL {
		return ""
	}
	segments := strings.Split(path, "/")
	labels := strings.Split(u.Hostname(), ".")
	for i := 1; i < len(segments); i++ {
		if segments[i] == "" && i == len(segments)-1 {
			continue
		}
		if sensitivePathSegment(segments[i]) || !identifyingSegment(segments[i], names, labels) {
			return ""
		}
	}
	return origin + path
}

func identifyingSegment(segment string, names, hostLabels []string) bool {
	const identifierChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	if segment == "" || strings.Trim(segment, identifierChars) != "" {
		return false
	}
	switch segment {
	case "api", "mcp", "sse", "rpc", "tools", "messages", "connect", "stream", "v1", "v2", "anthropic":
		return true
	}
	for _, name := range names {
		if strings.EqualFold(segment, name) {
			return true
		}
	}
	for _, label := range hostLabels {
		if strings.EqualFold(segment, label) {
			return true
		}
	}
	return false
}
