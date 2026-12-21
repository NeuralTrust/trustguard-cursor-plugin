package main

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// sensitivePathSegment follows TrustSensor's path rules for the escaped segment.
func sensitivePathSegment(segment string) bool {
	if strings.ContainsAny(segment, "=;@%") {
		return true
	}
	digits, letter, token := 0, false, len(segment) >= 20
	for _, c := range segment {
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			letter = true
		case c != '_' && c != '-':
			token = false
		}
	}
	return digits >= 8 || (len(segment) >= 12 && letter && digits > 0) || token
}

// parseServerURL accepts remote addresses whose authority can be separated from credentials.
func parseServerURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	// Discard ordinary emails in queries and fragments. A misplaced @
	// after an apparent user:password or in the path is ambiguous.
	// Even a default port can look like a numeric password without a
	// separating slash. Withhold pathless addresses in that case.
	if u.User == nil && strings.Contains(raw, "@") &&
		(strings.Contains(u.EscapedPath(), "@") || (u.Port() != "" && (u.Path == "" || !defaultHTTPPort(u)))) {
		return nil
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss":
		return u
	default:
		return nil
	}
}

const (
	maxServerURL    = 500 // bytes
	redactedSegment = "<redacted>"
)

// Only replace a complete catalog variable with a matchable marker.
// Withhold the address if redaction would erase a path boundary or
// turn an invalid identifier into a valid catalog route.
var catalogVariable = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^-*[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)
})

// The entire route is a public literal on these catalog hosts.
var chargebeeHost = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?[.]mcp[.](?:au[.]|eu[.])?chargebee[.]com$`)
})

func publicChargebeeOrigin(u *url.URL) bool {
	if !chargebeeHost().MatchString(strings.ToLower(u.Hostname())) {
		return false
	}
	return defaultHTTPPort(u)
}

func defaultHTTPPort(u *url.URL) bool {
	port := u.Port()
	return (u.Scheme == "https" && (port == "" || port == "443")) || (u.Scheme == "http" && (port == "" || port == "80"))
}

func serverOrigin(u *url.URL) string {
	return (&url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}).String()
}

// placementURL builds the URL sent to TrustGuard for a configured endpoint.
// Drop userinfo, query and fragment. Only a complete variable may be replaced
// with <redacted>. Return an empty string when the route must be withheld.
func placementURL(raw string) string {
	u := parseServerURL(raw)
	if u == nil {
		return ""
	}
	origin := serverOrigin(u)
	if len(origin) > maxServerURL {
		return ""
	}
	path := u.EscapedPath()
	if path == "" {
		return origin
	}
	if path == "/knowledge_base_agent" && publicChargebeeOrigin(u) {
		return origin + path
	}
	// Classify each complete segment before writing its prefix. Never split
	// the whole path into a slice just to return a short projection.
	var out strings.Builder
	out.Grow(min(maxServerURL, len(origin)+len(path)))
	out.WriteString(origin)
	for segment := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		if out.Len() == maxServerURL {
			break
		}
		if sensitivePathSegment(segment) {
			if len(segment) > 256 || strings.Contains(segment, "..") || !catalogVariable().MatchString(segment) {
				return ""
			}
			segment = redactedSegment
		}
		out.WriteByte('/')
		out.WriteString(segment[:min(len(segment), maxServerURL-out.Len())])
	}
	return out.String()
}

// stampPlacementURL preserves name-only placement when the caller has no
// usable address. If redaction alone hides a configured route, send a
// remote signal so a tool name cannot identify a different server.
func stampPlacementURL(tool map[string]any, endpoint string) {
	if endpoint == "" {
		return
	}
	if address := placementURL(endpoint); address != "" {
		tool["server_url"] = address
	} else {
		tool["server_transport"] = "remote"
	}
}
