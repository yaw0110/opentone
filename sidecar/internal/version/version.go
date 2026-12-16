// Package version is the app version the MCP handshake reports.
// Release builds must bump App together with app/package.json,
// app/src-tauri/tauri.conf.json and app/src-tauri/Cargo.toml.
package version

const App = "1.0.1"

// MCPInstructions is the initialize hint: search first, then use song_ref.
const MCPInstructions = "先用 search_songs 搜索，拿到每首歌的 song_ref，再调用其它工具。不要编造 song_ref。"

// Negotiate picks the protocol version. A requested version we implement is echoed;
// anything else gets the newest one this server speaks.
func Negotiate(client string) string {
	switch client {
	case "2025-03-26", "2025-06-18", "2025-11-25":
		return client
	default:
		return "2025-11-25"
	}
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
