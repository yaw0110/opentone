package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	prov "github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestShowSongsOnlyForApp(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	has := func(names []string) bool { return strings.Contains(","+strings.Join(names, ",")+",", ",show_songs,") }
	if !has(listNames(t, srv, "app", "")) {
		t.Fatal("app must list show_songs")
	}
	for _, src := range []string{"mcp", "cli"} {
		names := listNames(t, srv, src, "")
		if has(names) || len(names) != 31 {
			t.Fatalf("%s sees %d %v", src, len(names), names)
		}
	}
	for _, line := range s2(srv.mcpToolList(false)) {
		if line == "show_songs" {
			t.Fatal("tools/list shows show_songs")
		}
	}
	ref := seedRef(srv, "q7", true)
	// cli: the tool does not exist
	_, m := callTool(t, srv, "", map[string]any{"name": "show_songs", "source": "cli", "arguments": map[string]any{"song_refs": []string{ref}}})
	if code, msg, _ := errOf(t, m); code != tools.CodeUnknownTool || msg != "没有这个工具：show_songs" {
		t.Fatalf("cli %s %s", code, msg)
	}
	// mcp: JSON-RPC unknown tool, like any other missing name
	rr := gateDo(t, srv, http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "show_songs", "arguments": map[string]any{"song_refs": []string{ref}}},
	})
	if !strings.Contains(rr.Body.String(), "-32602") || !strings.Contains(rr.Body.String(), "unknown tool: show_songs") {
		t.Fatalf("mcp %s", rr.Body.String())
	}
	if _, ok := srv.toolReg.LookupFor(tools.SourceMCP, "show_songs"); ok {
		t.Fatal("LookupFor mcp")
	}
}

func s2(list []map[string]any) []string {
	var out []string
	for _, m := range list {
		out = append(out, fmt.Sprint(m["name"]))
	}
	return out
}

func TestShowSongsArgs(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	app := tools.Caller{Source: tools.SourceApp}
	ref := seedRef(srv, "q1", true)
	call := func(args map[string]any) (any, *tools.ToolError) {
		return srv.toolReg.Invoke(context.Background(), app, "show_songs", args)
	}
	many := make([]any, 51)
	for i := range many {
		many[i] = seedRef(srv, fmt.Sprintf("m%d", i), true)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		code string
	}{
		{"missing", map[string]any{}, tools.CodeInvalidArgs},
		{"empty", map[string]any{"song_refs": []any{}}, tools.CodeInvalidArgs},
		{"not strings", map[string]any{"song_refs": []any{1}}, tools.CodeInvalidArgs},
		{"blank", map[string]any{"song_refs": []any{" "}}, tools.CodeInvalidArgs},
		{"too many", map[string]any{"song_refs": many}, tools.CodeTooMany},
		{"expired", map[string]any{"song_refs": []any{ref, "s_aaaaaaaaaaaa"}}, tools.CodeRefExpired},
	} {
		if _, terr := call(tc.args); terr == nil || terr.Code != tc.code {
			t.Fatalf("%s: %v", tc.name, terr)
		}
	}
	// 50 is fine; duplicates collapse; title and note are tidied
	res, terr := call(map[string]any{"song_refs": append(many[:50:50], many[0]), "title": "  适合  写代码 ", "note": "安静一点"})
	if terr != nil {
		t.Fatal(terr)
	}
	// No suggestions: the receipt is the one it always was (the card's own buttons are the card's
	// business, not something the model suggested).
	model := tools.ForModel(res).(map[string]any)
	if model["shown"] != 50 || model["message"] != "已向用户展示「适合 写代码」50 首" || model["suggested_actions"] != nil {
		t.Fatalf("model %v", model)
	}
	ui := tools.ForUI(res).(showSongsUI)
	if len(ui.Songs) != 50 || len(ui.Refs) != 50 || ui.Title != "适合 写代码" || ui.Note != "安静一点" || ui.Songs[0].ID != "m0" {
		t.Fatalf("ui %+v", ui.Title)
	}
	if ui.Actions != nil || len(ui.Builtins) != 0 {
		t.Fatalf("no suggestions, no builtins: %+v / %+v", ui.Actions, ui.Builtins)
	}
	res, _ = call(map[string]any{"song_refs": []any{ref}})
	if m := tools.ForModel(res).(map[string]any); m["message"] != "已向用户展示 1 首" {
		t.Fatalf("untitled %v", m)
	}
}

// The model gets the receipt; the stream and the stored session get whole songs,
// so the card is still there when the conversation is reopened.
func TestAgentShowSongsReceiptAndUI(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{
		modelCalls("search_songs", fixed(`{"query":"晴天"}`)),
		modelCalls("show_songs", func(req provider.Request) string {
			return `{"song_refs":["` + lastRef(req) + `"],"title":"给你的晴天","note":"原唱录音室版"}`
		}),
		say("挑了原唱。"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "推荐一首晴天", nil)
	if got := types(evs); got != "tool_call,tool_result,tool_call,tool_result,text,done" {
		t.Fatalf("events %s", got)
	}
	res := find(evs, "tool_result")[1]
	ui := res["result"].(map[string]any)
	songs := ui["songs"].([]any)
	if res["ok"] != true || ui["title"] != "给你的晴天" || ui["note"] != "原唱录音室版" || len(songs) != 1 {
		t.Fatalf("ui %v", res)
	}
	if s := songs[0].(map[string]any); s["id"] != "q1" || s["name"] != "晴天" || s["source"] != "qq" {
		t.Fatalf("song %v", s)
	}
	reqs := e.model.requests()
	txt := lastToolText(reqs[2])
	// The model suggested no buttons, so the receipt does not pretend it did.
	if txt != `{"message":"已向用户展示「给你的晴天」1 首","shown":1}` {
		t.Fatalf("model saw %q", txt)
	}
	msgs := messages(t, e.session(t, sid))
	stored := msgs[4]
	if stored["name"] != "show_songs" || stored["ok"] != true {
		t.Fatalf("stored %v", stored)
	}
	sui := stored["result"].(map[string]any)
	if sui["title"] != "给你的晴天" || len(sui["songs"].([]any)) != 1 || sui["songs"].([]any)[0].(map[string]any)["id"] != "q1" {
		t.Fatalf("stored ui %v", sui)
	}
	// the next turn's history carries the receipt, not the songs
	e.model.steps = []step{say("好")}
	e.send(t, sid, "谢谢", nil)
	reqs = e.model.requests()
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == "tool" && strings.Contains(m.Text(), "已向用户展示") && strings.Contains(m.Text(), `"songs"`) {
			t.Fatalf("history leaks songs: %s", m.Text())
		}
	}
}

func TestAgentShowSongsExpiredRef(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.model.steps = []step{
		modelCalls("show_songs", fixed(`{"song_refs":["s_aaaaaaaaaaaa"]}`)),
		say("抱歉"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "推荐", nil)
	res := find(evs, "tool_result")[0]
	if res["ok"] != false || res["error"].(map[string]any)["code"] != tools.CodeRefExpired {
		t.Fatalf("%v", res)
	}
}

// Covers reach the interface, never the model or an external caller.
func TestListToolsCoversOnlyForUI(t *testing.T) {
	dir := t.TempDir()
	srv, err := New(Options{
		Token: "t", Config: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data"),
		Registry: prov.NewRegistry(&prov.Fake{
			IDVal: "qq", NameVal: "QQ",
			ToplistsFn: func() ([]model.TopList, error) {
				return []model.TopList{{ID: "26", Name: "热歌榜", Cover: "https://img.example/26.jpg", TrackCount: 300}}, nil
			},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceApp}, "list_toplists", nil)
	if terr != nil {
		t.Fatal(terr)
	}
	ui, _ := json.Marshal(tools.ForUI(res))
	mod, _ := json.Marshal(tools.ForModel(res))
	if !strings.Contains(string(ui), `"cover":"https://img.example/26.jpg"`) || strings.Contains(string(mod), "cover") {
		t.Fatalf("ui %s model %s", ui, mod)
	}
	if string(mod) != `{"name":"QQ","platform":"qq","toplists":[{"id":"26","name":"热歌榜","trackCount":300,"updateFrequency":""}]}` {
		t.Fatalf("model shape changed: %s", mod)
	}
	enableDownloadMCP(t, srv, true)
	text, isErr, structured := mcpCall(t, srv, "list_toplists", map[string]any{})
	if isErr || strings.Contains(text, "cover") || structured["toplists"] == nil {
		t.Fatalf("mcp %v %s", isErr, text)
	}
	_, m := callTool(t, srv, "", map[string]any{"name": "list_toplists", "source": "cli"})
	if raw, _ := json.Marshal(m); strings.Contains(string(raw), "cover") || m["ok"] != true {
		t.Fatalf("cli %s", raw)
	}
}
