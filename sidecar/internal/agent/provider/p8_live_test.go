package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestP8LiveThinkingReplay is the H1e experiment behind P8: does a thinking model refuse a
// tool-call history whose assistant message comes back without its reasoning_content?
// It talks to a real model, so it only runs with OT_P8_LIVE=1 (OT_KEY holds the key,
// OT_BASE and OT_MODEL the endpoint); the key is never printed.
func TestP8LiveThinkingReplay(t *testing.T) {
	if os.Getenv("OT_P8_LIVE") != "1" {
		t.Skip("live experiment: set OT_P8_LIVE=1, OT_KEY, OT_BASE, OT_MODEL")
	}
	key, base, model := os.Getenv("OT_KEY"), strings.TrimRight(os.Getenv("OT_BASE"), "/"), os.Getenv("OT_MODEL")
	if key == "" || base == "" || model == "" {
		t.Fatal("OT_KEY, OT_BASE, OT_MODEL are required")
	}
	redact := func(s string) string { return strings.ReplaceAll(s, key, "***") }
	post := func(body map[string]any) (int, map[string]any, string) {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", base+"/chat/completions", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("request: %s", redact(err.Error()))
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out, redact(string(b))
	}
	tools := []map[string]any{{"type": "function", "function": map[string]any{
		"name": "search_songs", "description": "按关键词搜索歌曲，返回歌曲列表",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{"keyword": map[string]any{"type": "string"}}, "required": []string{"keyword"}},
	}}}
	user := map[string]any{"role": "user", "content": "帮我搜一下周杰伦的《晴天》，必须调用 search_songs 工具。"}
	for _, mode := range []string{"default", "thinking-enabled", "thinking-disabled"} {
		extra := map[string]any{}
		switch mode {
		case "thinking-enabled":
			extra["thinking"] = map[string]any{"type": "enabled"}
		case "thinking-disabled":
			extra["thinking"] = map[string]any{"type": "disabled"}
		}
		first := map[string]any{"model": model, "messages": []any{user}, "tools": tools, "stream": false}
		for k, v := range extra {
			first[k] = v
		}
		code, out, raw := post(first)
		t.Logf("[%s] step1 status=%d", mode, code)
		if code != 200 {
			t.Logf("[%s] step1 body: %.400s", mode, raw)
			continue
		}
		msg := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
		calls, _ := msg["tool_calls"].([]any)
		reasoning, _ := msg["reasoning_content"].(string)
		t.Logf("[%s] step1 tool_calls=%d reasoning_content_len=%d", mode, len(calls), len(reasoning))
		if len(calls) == 0 {
			continue
		}
		call := calls[0].(map[string]any)
		for _, replay := range []bool{false, true} {
			am := map[string]any{"role": "assistant", "content": nil, "tool_calls": calls}
			if replay {
				if reasoning == "" {
					continue
				}
				am["reasoning_content"] = reasoning
			}
			second := map[string]any{"model": model, "tools": tools, "stream": false, "messages": []any{
				user, am,
				map[string]any{"role": "tool", "tool_call_id": call["id"], "content": `{"songs":[{"name":"晴天","artist":"周杰伦","song_ref":"s_abcdefghijkl"}]}`},
			}}
			for k, v := range extra {
				second[k] = v
			}
			code2, _, raw2 := post(second)
			t.Logf("[%s] step2 replayReasoning=%v status=%d body=%.300s", mode, replay, code2, raw2)
		}
	}
}

// TestP8LiveMultiRoundThroughClient replays a two-round tool history, with no reasoning_content
// anywhere, through the real streaming Client (the path the app uses) against a model that
// thinks by default.
func TestP8LiveMultiRoundThroughClient(t *testing.T) {
	if os.Getenv("OT_P8_LIVE") != "1" {
		t.Skip("live experiment: set OT_P8_LIVE=1, OT_KEY, OT_BASE, OT_MODEL")
	}
	c := &Client{BaseURL: os.Getenv("OT_BASE"), APIKey: os.Getenv("OT_KEY"), Model: os.Getenv("OT_MODEL")}
	params := map[string]any{"type": "object", "properties": map[string]any{"keyword": map[string]any{"type": "string"}}, "required": []string{"keyword"}}
	defs := []ToolDef{{Name: "search_songs", Description: "按关键词搜索歌曲", Parameters: params},
		{Name: "add_to_playlist", Description: "把歌加入歌单", Parameters: map[string]any{"type": "object", "properties": map[string]any{"song_ref": map[string]any{"type": "string"}}, "required": []string{"song_ref"}}}}
	call := func(id, name, args string) ToolCall {
		return ToolCall{ID: id, Type: "function", Function: FunctionCall{Name: name, Arguments: args}}
	}
	msgs := []Message{
		{Role: "user", Content: Str("先搜《晴天》，再把搜到的第一首加入歌单，用工具完成。")},
		{Role: "assistant", ToolCalls: []ToolCall{call("call_1", "search_songs", `{"keyword":"晴天"}`)}},
		{Role: "tool", ToolCallID: "call_1", Content: Str(`{"songs":[{"name":"晴天","song_ref":"s_abcdefghijkl"}]}`)},
		{Role: "assistant", ToolCalls: []ToolCall{call("call_2", "add_to_playlist", `{"song_ref":"s_abcdefghijkl"}`)}},
		{Role: "tool", ToolCallID: "call_2", Content: Str(`{"ok":true}`)},
	}
	res, err := c.Chat(t.Context(), Request{Messages: msgs, Tools: defs}, nil)
	if err != nil {
		t.Logf("multi-round without reasoning_content: ERROR %v", err)
		t.FailNow()
	}
	t.Logf("multi-round without reasoning_content: ok, finish=%s, text=%.80q", res.FinishReason, res.Content)
}
