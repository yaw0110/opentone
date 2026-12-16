package version

import (
	"encoding/json"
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
