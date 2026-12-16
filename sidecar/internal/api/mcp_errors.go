package api

import (
	"encoding/json"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// B3: what tools/call says when a tool fails.
//
// The result stays what it was — `content: [{type: "text", text: "message，hint"}]`
// plus `isError: true` — so every client that only reads the text keeps working
// (WorkBuddy among them). Next to it goes the same failure as structured JSON
// under `_meta["opentone.io/error"]`, shaped like /api/tools/call's
// `{ok: false, error: {code, message, hint, fix?}}`:
//
//	{"isError": true,
//	 "content": [{"type": "text", "text": "缺少参数 song_refs，参数名要与工具说明一致，例如 song_refs"}],
//	 "_meta": {"opentone.io/error": {"ok": false, "error": {
//	    "code": "invalid_args", "message": "缺少参数 song_refs",
//	    "hint": "参数名要与工具说明一致，例如 song_refs",
//	    "fix": {"action": "missing_param", "param": "song_refs", ...}}}}}
//
// Why _meta and not structuredContent: outputSchema says what a *successful*
// result looks like, and servers MUST provide structured results that conform
// to it. An error has a different shape, so putting it in structuredContent
// would put it outside the schema the client just validated against. _meta is
// the spec's place for side information on any result (the 2026-07-28 revision
// pushes identity and versioning into _meta too), and a client ignores what it
// does not know. Clients that look for the code find it there; all others still
// read isError and the text.
const mcpErrorMetaKey = "opentone.io/error"

// mcpToolError is the JSON-RPC result of a failed tools/call. The error shape is
// the same for every tool, so it is documented once (docs/TOOLS.md「错误码」and
// docs/wiki/agent/mcp-cli.md) rather than repeated in every outputSchema.
func mcpToolError(id json.RawMessage, terr *tools.ToolError) []byte {
	if terr == nil {
		terr = tools.New(tools.CodeInternal, "操作没有完成", "请稍后重试")
	}
	// The text is byte-identical to what it was before B3.
	b, _ := rpcResult(id, map[string]any{
		"content": []map[string]any{{"type": "text", "text": terr.Text()}},
		"isError": true,
		"_meta": map[string]any{
			mcpErrorMetaKey: map[string]any{
				"ok":    false,
				"error": terr,
			},
		},
	})
	return b
}

// mcpErrorOf reads the structured error back out of a result (tests, and the
// bridge if it ever needs the code). It returns nil when there is none.
func mcpErrorOf(result map[string]any) *tools.ToolError {
	meta, _ := result["_meta"].(map[string]any)
	inner, _ := meta[mcpErrorMetaKey].(map[string]any)
	raw, err := json.Marshal(inner["error"])
	if err != nil {
		return nil
	}
	var terr tools.ToolError
	if json.Unmarshal(raw, &terr) != nil || terr.Code == "" {
		return nil
	}
	return &terr
}
