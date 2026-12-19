// Package version is the app version the MCP handshake reports.
// Release builds must bump App together with app/package.json,
// app/src-tauri/tauri.conf.json and app/src-tauri/Cargo.toml.
package version

import (
	"encoding/json"
	"strings"
)

const App = "1.3.1"

// MCP Apps (SEP-1865) UI extension: the initialize capability a host declares to render our
// song-list card, and the per-session header the stdio bridge adds to /mcp after reading it.
const (
	UIExtensionID = "io.modelcontextprotocol/ui"
	UIAppMIMEType = "text/html;profile=mcp-app"
	// UIHeader carries "1" on every /mcp POST of a session whose initialize declared the UI
	// extension, and is absent otherwise. The bridge process is one MCP session, so the header is
	// that session's answer; /mcp never keeps capability state on the server.
	UIHeader = "X-OpenTone-MCP-UI"
)

// DeclaresUI reports whether initialize's capabilities.extensions declares the MCP Apps UI
// extension with our mime type. A host declaring other extensions (or none) is not a UI host.
func DeclaresUI(params json.RawMessage) bool {
	var p struct {
		Capabilities struct {
			Extensions map[string]struct {
				MimeTypes []string `json:"mimeTypes"`
			} `json:"extensions"`
		} `json:"capabilities"`
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil {
		return false
	}
	ext, ok := p.Capabilities.Extensions[UIExtensionID]
	if !ok {
		return false
	}
	for _, m := range ext.MimeTypes {
		if strings.EqualFold(strings.TrimSpace(m), UIAppMIMEType) {
			return true
		}
	}
	return false
}

// MCPInstructions is the initialize hint: search first, then use song_ref.
const MCPInstructions = "先用 search_songs 搜索，拿到每首歌的 song_ref，再调用其它工具。不要编造 song_ref。"

// MCP protocol revisions this server speaks, oldest first. Latest is the one
// the server answers with when the client's version is not among them.
//
// 2026-07-28 is the current revision; only the handshake is matched, none of
// its new features (stateless requests, server/discover, resultType …) are
// implemented — see docs/wiki/agent/mcp-cli.md. The three older revisions are
// what today's clients (WorkBuddy among them) still send.
var supported = []string{"2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"}

// Latest is the newest revision this server speaks.
func Latest() string { return supported[len(supported)-1] }

// Negotiate picks the protocol version. A requested version we implement is echoed;
// anything else gets the newest one this server speaks.
func Negotiate(client string) string {
	for _, v := range supported {
		if client == v {
			return client
		}
	}
	return Latest()
}

// InitializeResult is the MCP initialize result (stdio fallback and /mcp share it).
func InitializeResult(clientProtocol string) map[string]any {
	return map[string]any{
		"protocolVersion": Negotiate(clientProtocol),
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"listChanged": false, "subscribe": false},
		},
		"serverInfo": map[string]any{
			"name":    "opentone",
			"version": App,
		},
		"instructions": MCPInstructions,
	}
}
