package main

import (
	"strings"
	"testing"
)

func TestPlacementURLRedactsPathSegments(t *testing.T) {
	const base = "https://fixture.invalid"
	for _, tc := range []struct{ path, want string }{
		{"", ""},
		{"/v1/streamable-http/mcp/", "/v1/streamable-http/mcp/"},
		{"/v1/abcdefghijklmnopqrs/mcp", "/v1/abcdefghijklmnopqrs/mcp"},
		{"/v1/abcdefghijklmnopqrst/mcp", "/v1/<redacted>/mcp"},
		{"/ABC_DEF-ghi_jkl-mnop/mcp", "/<redacted>/mcp"},
		{"/abc123def45", "/abc123def45"},
		{"/abc123def456", "/<redacted>"},
		{"/1234567", "/1234567"},
		{"/1-2-3-4-5-6-7/mcp", "/1-2-3-4-5-6-7/mcp"},
		{"/12-34-56-78", "/<redacted>"},
		{"/abc123/mcp", "/abc123/mcp"},
	} {
		if got := placementURL(base + tc.path); got != base+tc.want {
			t.Errorf("path %q yielded %q, want %q", tc.path, got, base+tc.want)
		}
	}
}

func TestPlacementURLRemovesCredentialsAndAmbiguousAddresses(t *testing.T) {
	const input = "https://user:sample@fixture.invalid:8443/v1/abc123def456/mcp?token=sample#fragment"
	const want = "https://fixture.invalid:8443/v1/<redacted>/mcp"
	if got := placementURL(input); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, raw := range []string{
		"https://user:1234/remaining@fixture.invalid/mcp",
		"https://user:pw@fixture.invalid/u/alice@example.invalid/mcp",
		"https://user@fixture.invalid/u/alice@example.invalid/mcp",
	} {
		if got := placementURL(raw); got != "" {
			t.Errorf("placementURL(%q) = %q, want empty", raw, got)
		}
	}
}

func TestServerURLDoesNotExemptMatchingNamesFromRedaction(t *testing.T) {
	for _, name := range []string{"abc123def456", "12345678", "abcdefghijklmnopqrst"} {
		if got := serverURL("https://fixture.invalid/"+name+"/mcp", name); got != "" {
			t.Fatalf("matching name %q returned %q, want empty", name, got)
		}
	}
}

func TestServerURLNormalizesHostAndLimitsSanitizedLength(t *testing.T) {
	boundary := "https://" + strings.Repeat("a", maxServerURL-len("https://"))
	if got := placementURL(boundary); got != boundary {
		t.Fatalf("got %q, want %q", got, boundary)
	}
	if got := placementURL(boundary + "a"); got != "" {
		t.Fatalf("overlong origin returned %q, want empty", got)
	}

	const origin = "https://MCP.Example:8443"
	const normalized = "https://mcp.example:8443"
	route := strings.Repeat("/mcp", 119) // Exactly 500 characters with the origin.
	for _, suffix := range []string{"", "/", "/mcp"} {
		raw := origin + route + suffix + "?token=sample"
		want := normalized + route
		if got := placementURL(raw); got != want {
			t.Errorf("configured suffix %q got %q, want %q", suffix, got, want)
		}
		if suffix != "" {
			want = "" // Never cache a partial identifier.
		}
		if got := serverURL(raw); got != want {
			t.Errorf("strict suffix %q got %q, want %q", suffix, got, want)
		}
	}
	raw := origin + "/abcdefghijklmnopqrst/CaseSensitive" + route
	want := normalized + "/<redacted>/CaseSensitive" + route
	if got := placementURL(raw); got != want[:500] {
		t.Fatalf("got %q, want %q", got, want[:500])
	}
	if got := serverURL(origin + route + "/12345678"); got != "" {
		t.Fatalf("overlong unverified path returned %q, want empty", got)
	}
}

func TestServerURLSchemes(t *testing.T) {
	for _, scheme := range []string{"http", "https", "ws", "wss", "ftp", "file"} {
		raw := scheme + "://fixture.invalid/mcp"
		want := raw
		if scheme == "ftp" || scheme == "file" {
			want = ""
		}
		if placementURL(raw) != want || serverURL(raw) != want {
			t.Errorf("unexpected projection for %s", scheme)
		}
	}
}

func TestChargebeePublicRoute(t *testing.T) {
	for _, region := range []string{"", "eu.", "au."} {
		const route = "/knowledge_base_agent"
		host := "team.mcp." + region + "chargebee.com"
		want := "https://" + host + route
		if got := placementURL("https://" + strings.ToUpper(host) + route + "?token=sample"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	for _, base := range []string{"https://unrelated.example", "https://team.mcp.chargebee.com.example", "https://team.mcp.chargebee.com/other", "https://team.mcp.chargebee.com:8080", "https://mcp.chargebee.com"} {
		if got, want := placementURL(base+"/knowledge_base_agent"), base+"/<redacted>"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestCatalogPathProjection(t *testing.T) {
	// Dotted API versions and long public route names must survive redaction.
	for _, route := range []string{
		"https://acme.apps.dynatrace.com/platform-reserved/mcp-gateway/v0.1/servers/dynatrace-mcp/mcp",
		"https://acme.cloud.databricks.com/api/2.0/mcp/tools",
		"https://mcp.zoom.us/mcp/revenue_accelerator/streamable",
		"https://mcp.dev.azure.com/contoso",
	} {
		if got := placementURL(route); got != route {
			t.Errorf("got %q, want %q", got, route)
		}
	}

	// Only the identifier changes, leaving the server route recognizable.
	for _, tc := range []struct{ raw, want string }{
		{"https://mcp.dev.azure.com/contoso-engineering-emea", "https://mcp.dev.azure.com/<redacted>"},
		{
			"https://agent365.svc.cloud.microsoft/agents/tenants/00000000-0000-0000-0000-000000000001/servers/mcp_MailTools",
			"https://agent365.svc.cloud.microsoft/agents/tenants/<redacted>/servers/mcp_MailTools",
		},
	} {
		if got := placementURL(tc.raw); got != tc.want {
			t.Errorf("placementURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestServerURLCredentialsAndPorts(t *testing.T) {
	const query = "?email=a@b.invalid"
	const root = "https://mcp.stripe.com"
	const gmail = "https://gmailmcp.googleapis.com/mcp/v1"
	for _, tc := range []struct{ raw, want string }{
		{gmail + query, gmail},
		{gmail + "#a@b.invalid", gmail},
		{"https://gmailmcp.googleapis.com:443/mcp/v1" + query, "https://gmailmcp.googleapis.com:443/mcp/v1"},
		{"http://gmailmcp.googleapis.com:80/mcp/v1" + query, "http://gmailmcp.googleapis.com:80/mcp/v1"},
		{root + query, root},
		{root + ":443" + query, ""},
		{root + ":443/" + query, root + ":443/"},
		{"https://user:8443/mcp?login=a@b.invalid", ""},
		{"https://user:1234?rest@fixture.invalid/mcp", ""},
		{"https://user:#pw@fixture.invalid/mcp", ""},
		{"https://user:?pw=x@fixture.invalid/mcp", ""},
		{"https://fixture.invalid/u/j%40a.io/mcp", ""},
	} {
		if got := placementURL(tc.raw); got != tc.want {
			t.Errorf("placementURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if got := serverURL(tc.raw); got != tc.want {
			t.Errorf("serverURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestInvalidCatalogSegmentsNeverBecomeMarkers(t *testing.T) {
	const base = "https://mcp.dev.azure.com/"
	for _, segment := range []string{"team%2Fproject", "%3Credacted%3E", "mcp;param", "name=abc", "token12345678..abc", "token12345678-", strings.Repeat("x", 257)} {
		if placementURL(base+segment) != "" {
			t.Errorf("retained invalid segment %q", segment)
		}
	}
	if got, want := placementURL(base+strings.Repeat("x", 256)), base+"<redacted>"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestServerURLOriginLimit(t *testing.T) {
	raw := "https://" + strings.Repeat("x", 500) + "/mcp"
	if configured, strict := placementURL(raw), serverURL(raw); configured != "" || strict != "" {
		t.Fatalf("got %q and %q, want both empty", configured, strict)
	}
	const route = "https://docs.example.invalid/docs/"
	if got := serverURL(route); got != route {
		t.Fatalf("got %q, want %q", got, route)
	}
}

func TestStampPlacementURL(t *testing.T) {
	for _, tc := range []struct{ endpoint, address, transport string }{
		{"", "", ""},
		{"https://fixture.invalid/mcp", "https://fixture.invalid/mcp", ""},
		{"https://fixture.invalid/mcp%2Fprivate", "", "remote"},
	} {
		tool := map[string]any{"server": "demo"}
		stampPlacementURL(tool, tc.endpoint)
		addr, hasAddr := tool["server_url"]
		transport, hasTransport := tool["server_transport"]
		if tool["server"] != "demo" || hasAddr != (tc.address != "") || (hasAddr && addr != tc.address) ||
			hasTransport != (tc.transport != "") || (hasTransport && transport != tc.transport) {
			t.Errorf("got %v, want demo with address %q, transport %q", tool, tc.address, tc.transport)
		}
	}
}

func FuzzServerURLProjection(f *testing.F) {
	for _, raw := range []string{"https://fixture.invalid/mcp?sample=1", "https://fixture.invalid/12345678", "https://fixture.invalid/u/a%40b.io"} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if got := placementURL(raw); len(got) > maxServerURL {
			t.Errorf("projection is %d bytes, limit %d", len(got), maxServerURL)
		}
		if strict := serverURL(raw, "demo"); strict != "" && placementURL(strict) != strict {
			t.Errorf("strict URL %q changed to %q", strict, placementURL(strict))
		}
	})
}
