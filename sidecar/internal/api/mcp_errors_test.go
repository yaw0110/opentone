package api_test

// B3: a failed tools/call reports the failure twice — the text it always had
// (isError + one Chinese line) and the same failure as structured JSON in
// _meta["opentone.io/error"], with the stable code and the hint to act on.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

// mcpResult posts one JSON-RPC call and returns the result object.
func mcpResult(t *testing.T, h http.Handler, token string, body map[string]any) map[string]any {
	t.Helper()
	rr := postMCP(t, h, token, body, "")
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %s", rr.Body.String())
	}
	return result
}

// mcpError reads _meta["opentone.io/error"] out of a result.
func mcpError(t *testing.T, result map[string]any) (code, message, hint string, fix map[string]any) {
	t.Helper()
	meta, ok := result["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("no _meta in %v", result)
	}
	st, ok := meta["opentone.io/error"].(map[string]any)
	if !ok {
		t.Fatalf(`no opentone.io/error in _meta %v`, meta)
	}
	if st["ok"] != false {
		t.Fatalf("ok %v", st["ok"])
	}
	e, ok := st["error"].(map[string]any)
	if !ok {
		t.Fatalf("error %v", st)
	}
	code, _ = e["code"].(string)
	message, _ = e["message"].(string)
	hint, _ = e["hint"].(string)
	fix, _ = e["fix"].(map[string]any)
	return
}

func TestMCPToolErrorShape(t *testing.T) {
	reg := provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})
	srv, token, _ := newTestServer(t, reg)
	h := srv.Handler()
	enableMCP(t, h, token)
	// retry_download is in the download tier: allow it, so the case reaches the tool.
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"mcp": map[string]any{"allowDownload": true}}); rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}

	cases := []struct {
		label, tool string
		args        map[string]any
		code, msg   string
	}{
		// The call master made: song_ids instead of song_refs.
		{"misspelt song_refs", "add_to_playlist", map[string]any{"playlist_id": "p1", "song_ids": []any{"s_1"}}, "invalid_args", "缺少参数 song_refs"},
		{"missing query", "search_songs", map[string]any{}, "invalid_args", "缺少参数 query"},
		{"bad enum", "play", map[string]any{"song_refs": []any{"s_1"}, "mode": "later"}, "invalid_args", "mode 只能是 now、next 或 append"},
		{"stale ref", "get_lyrics", map[string]any{"song_ref": "s_zzzzzzzzzzzz"}, "ref_expired", "song_ref 已失效"},
		{"no window", "get_now_playing", map[string]any{}, "ui_offline", "OpenTone 窗口未就绪"},
		{"no such playlist", "get_my_playlist", map[string]any{"playlist_id": "nope"}, "not_found", "没有这个歌单"},
		{"no such task", "retry_download", map[string]any{"task_id": "1"}, "not_found", "没有这个下载任务"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			result := mcpResult(t, h, token, rpc("tools/call", 7, map[string]any{"name": tc.tool, "arguments": tc.args}))
			// 1. The old shape is untouched: isError plus the one text line.
			if result["isError"] != true {
				t.Fatalf("isError %v", result["isError"])
			}
			content, _ := result["content"].([]any)
			if len(content) != 1 {
				t.Fatalf("content %v", result["content"])
			}
			text := content[0].(map[string]any)["text"].(string)
			if !strings.HasPrefix(text, tc.msg) {
				t.Fatalf("text %q, want it to start with %q", text, tc.msg)
			}
			// 2. And there is structured content next to it.
			code, message, hint, fix := mcpError(t, result)
			if code != tc.code || message != tc.msg {
				t.Fatalf("code=%q message=%q hint=%q", code, message, hint)
			}
			// The text is exactly "message，hint": the two halves agree.
			switch {
			case text != message && hint == "":
				t.Fatalf("hint empty but text %q is not %q", text, message)
			case text != message && text != message+"，"+hint:
				t.Fatalf("text %q is not %q + %q", text, message, hint)
			}
			switch tc.code {
			case "invalid_args":
				if fix == nil || fix["action"] == nil {
					t.Fatalf("no fix for %s: %v", tc.code, result["_meta"])
				}
			case "ref_expired":
				if fix != nil {
					t.Fatalf("unexpected fix %v", fix)
				}
			}
		})
	}

	// The misspelt call names the schema's parameter, in text and in the fix.
	result := mcpResult(t, h, token, rpc("tools/call", 8, map[string]any{
		"name": "add_to_playlist", "arguments": map[string]any{"playlist_id": "p1", "song_ids": []any{"s_1"}},
	}))
	code, _, hint, fix := mcpError(t, result)
	if code != "invalid_args" || hint == "" || fix["action"] != "missing_param" || fix["param"] != "song_refs" {
		t.Fatalf("code=%q hint=%q fix=%v", code, hint, fix)
	}

	// Success keeps its shape: content text + structuredContent, no error meta.
	ok := mcpResult(t, h, token, rpc("tools/call", 9, map[string]any{"name": "list_platforms"}))
	if ok["isError"] == true || ok["structuredContent"] == nil {
		t.Fatalf("success %v", ok)
	}
	if _, has := ok["_meta"]; has {
		t.Fatalf("success carries _meta %v", ok["_meta"])
	}

	// An unknown tool is still a protocol error (-32602) and also carries the code.
	rr := postMCP(t, h, token, rpc("tools/call", 10, map[string]any{"name": "no_such_tool"}), "")
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	rpcErr, _ := body["error"].(map[string]any)
	if rpcErr == nil || rpcErr["code"] != float64(-32602) {
		t.Fatalf("unknown tool %s", rr.Body.String())
	}
	data, _ := rpcErr["data"].(map[string]any)
	st, _ := data["opentone.io/error"].(map[string]any)
	e, _ := st["error"].(map[string]any)
	if e["code"] != "unknown_tool" {
		t.Fatalf("unknown tool code %v", e)
	}
}
