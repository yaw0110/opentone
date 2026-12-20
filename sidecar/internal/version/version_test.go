package version

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeclaresUI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params string
		want   bool
	}{
		{"empty", "", false},
		{"no capabilities", `{"protocolVersion":"2025-11-25"}`, false},
		{"other extension", `{"capabilities":{"extensions":{"io.modelcontextprotocol/other":{"mimeTypes":["text/html;profile=mcp-app"]}}}}`, false},
		{"wrong mime", `{"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/plain"]}}}}`, false},
		{"no mime types", `{"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{}}}}`, false},
		{"declared", `{"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}}}`, true},
		{"mime case and spaces", `{"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":[" Text/HTML;Profile=MCP-App "]}}}}`, true},
		{"second mime", `{"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/plain","text/html;profile=mcp-app"]}}}}`, true},
		{"malformed", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var params json.RawMessage
			if tc.params != "" {
				params = json.RawMessage(tc.params)
			}
			if got := DeclaresUI(params); got != tc.want {
				t.Fatalf("DeclaresUI(%s) = %v, want %v", tc.params, got, tc.want)
			}
		})
	}
}

// The five cases the handshake has to get right: every revision we speak is
// echoed, anything else falls back to the newest one.
func TestNegotiateMatrix(t *testing.T) {
	for _, tc := range []struct {
		client string
		want   string
	}{
		{"2025-03-26", "2025-03-26"},
		{"2025-06-18", "2025-06-18"},
		{"2025-11-25", "2025-11-25"}, // what WorkBuddy sends: must not change
		{"2026-07-28", "2026-07-28"},
		// Unknown: an older revision we no longer speak, a newer one, junk, empty.
		{"2024-11-05", "2026-07-28"},
		{"2027-01-01", "2026-07-28"},
		{"1.0", "2026-07-28"},
		{"", "2026-07-28"},
	} {
		if got := Negotiate(tc.client); got != tc.want {
			t.Errorf("Negotiate(%q) = %q, want %q", tc.client, got, tc.want)
		}
	}
	if Latest() != "2026-07-28" {
		t.Fatalf("Latest() = %q", Latest())
	}
}

func TestInitializeResultEchoes(t *testing.T) {
	res := InitializeResult("2025-11-25", false)
	if res["protocolVersion"] != "2025-11-25" {
		t.Fatalf("protocolVersion %v", res["protocolVersion"])
	}
	if info, ok := res["serverInfo"].(map[string]any); !ok || info["name"] != "opentone" || info["version"] != App {
		t.Fatalf("serverInfo %v", res["serverInfo"])
	}
	caps, ok := res["capabilities"].(map[string]any)["tools"].(map[string]any)
	if !ok || caps["listChanged"] != false {
		t.Fatalf("capabilities %v", res["capabilities"])
	}
	if res["instructions"] != MCPInstructionsFor(false) {
		t.Fatalf("instructions %v", res["instructions"])
	}
	if MCPInstructionsFor(false) == MCPInstructionsFor(true) {
		t.Fatal("the UI and window hints are the same")
	}
	if !strings.Contains(MCPInstructionsFor(true), "present_songs") || !strings.Contains(MCPInstructionsFor(true), "卡片") {
		t.Fatalf("UI hint lacks the card wording: %q", MCPInstructionsFor(true))
	}
	if !strings.Contains(MCPInstructionsFor(false), "OpenTone 窗口") {
		t.Fatalf("window hint lacks the window wording: %q", MCPInstructionsFor(false))
	}
}
