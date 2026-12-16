package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// MCP Apps (SEP-1865): the sidecar serves one UI resource — the song-list card present_songs
// draws in a host that supports the UI extension — and the tools of its catalog. Only sessions
// whose client declared the extension in initialize get the card: everyone else keeps the
// tools-only behaviour (present_songs still pushes the card to the OpenTone window).
//
// The capability is per session, not server-wide: the stdio bridge (one process per client
// session) parses initialize itself and marks every /mcp POST of that session with UIHeader.
// /mcp reads the header on each request. No header means no UI — the safe default — and no
// guess from the last initialize or the client's self-reported name.
const (
	songsUIURI    = "ui://opentone/songs"
	mcpAppsMIME   = version.UIAppMIMEType
	uiExtensionID = version.UIExtensionID
	mcpUIHeader   = version.UIHeader
)

// songsCardHTML is the self-contained card (inline CSS/JS, no external requests): it runs in the
// host's sandboxed iframe with no globals and talks to the host only through parent.postMessage.
// It carries no user data — the host pushes the present_songs result into it.
//
//go:embed mcp_apps_songs.html
var songsCardHTML string

// uiCatalogTools are the tools the card may call. A host only forwards a card's tools/call to
// tools listed with this resource's _meta.ui.resourceUri, so every action the card triggers
// (present_songs itself, play, save/add to a playlist, download) carries it. They are the
// existing tools: the card is just another trigger, with the same risk, tools.Decide switches
// and mcp:<client> attribution.
var uiCatalogTools = map[string]bool{
	"present_songs":   true,
	"play":            true,
	"create_playlist": true,
	"add_to_playlist": true,
	"download_songs":  true,
}

// uiCard is a tool result with two faces for a UI-capable host: Model is what the model reads
// (content text) and Data is the card's structuredContent. mcpCall turns it into the MCP result
// carrying the resource uri in _meta.
type uiCard struct {
	Model any
	Data  map[string]any
}

// mcpUIRequest reports whether this /mcp request belongs to a session whose client declared the
// MCP Apps UI extension. The stdio bridge adds the header only for such a session; a missing
// header (or any value other than "1") is the safe default: no UI, present_songs pushes the card
// to the OpenTone window. The header is added by our bridge, not a browser input, and it only
// picks the presentation (card vs window) — it never relaxes a permission.
func mcpUIRequest(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get(mcpUIHeader)) == "1"
}

type uiClientKey struct{}

// withUIRequest marks ctx as a request from a UI-capable MCP session (only handleMCP sets it).
func withUIRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, uiClientKey{}, true)
}

func uiClientFrom(ctx context.Context) bool {
	v, _ := ctx.Value(uiClientKey{}).(bool)
	return v
}

// uiResourceList is resources/list: only the card. User data is never exposed as a resource —
// it belongs to the tools, where tools.Decide bounds it by source and the [mcp] switches.
func uiResourceList() []map[string]any {
	return []map[string]any{{
		"uri":         songsUIURI,
		"name":        "歌曲清单卡",
		"description": "OpenTone 的歌曲清单卡（present_songs 用它把清单画在客户端对话里）",
		"mimeType":    mcpAppsMIME,
	}}
}

// mcpResourceRead answers resources/read. Unknown uris are a JSON-RPC resource-not-found error.
func (s *Server) mcpResourceRead(params, id json.RawMessage) []byte {
	var p struct {
		URI string `json:"uri"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return rpcErrRaw(id, -32602, "invalid params")
	}
	if strings.TrimSpace(p.URI) != songsUIURI {
		return rpcErrRaw(id, -32002, "resource not found: "+strings.TrimSpace(p.URI))
	}
	b, _ := rpcResult(id, map[string]any{
		"contents": []map[string]any{{
			"uri":      songsUIURI,
			"mimeType": mcpAppsMIME,
			"text":     songsCardHTML,
		}},
	})
	return b
}

// uiToolMeta is the _meta a UI-capable host reads to put a tool in the card's catalog.
func uiToolMeta() map[string]any {
	return map[string]any{"ui": map[string]any{"resourceUri": songsUIURI}}
}

// uiResultMeta goes on the card's tool result: the spec's flat _meta["ui/resourceUri"] and the
// nested _meta.ui.resourceUri the prototype read; send both.
func uiResultMeta() map[string]any {
	return map[string]any{
		"ui":             map[string]any{"resourceUri": songsUIURI},
		"ui/resourceUri": songsUIURI,
	}
}
