package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// W2 · MCP Apps. A session whose client declared the UI extension in initialize (the stdio
// bridge marks it with the X-OpenTone-MCP-UI header on every /mcp POST) gets the song-list card
// resource, _meta.ui.resourceUri on the card's tools and present_songs' card result instead of
// the OpenTone window card. Every other session keeps the pre-MCP-Apps behaviour byte for byte.

// mcpRPCHeader posts one JSON-RPC request to /mcp with the given per-session UI capability
// header value ("" = no header). The stdio bridge sets it to "1" only for a session whose
// initialize declared the MCP Apps UI extension.
func mcpRPCHeader(t *testing.T, srv *Server, uiHeader, method string, params any) map[string]any {
	t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		body["params"] = params
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
	req.Header.Set("X-Token", "t")
	req.Header.Set("Content-Type", "application/json")
	if uiHeader != "" {
		req.Header.Set(mcpUIHeader, uiHeader)
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("%s: %d %s", method, rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v (%s)", method, err, rr.Body.String())
	}
	return out
}

// mcpRPCUI is one request from a UI session (ui) or a plain one (no header).
func mcpRPCUI(t *testing.T, srv *Server, ui bool, method string, params any) map[string]any {
	t.Helper()
	header := ""
	if ui {
		header = "1"
	}
	return mcpRPCHeader(t, srv, header, method, params)
}

// mcpRPC is a request from a session without the UI header: the safe default (no UI).
func mcpRPC(t *testing.T, srv *Server, method string, params any) map[string]any {
	t.Helper()
	return mcpRPCUI(t, srv, false, method, params)
}

func mcpInitAs(t *testing.T, srv *Server, ui bool) map[string]any {
	t.Helper()
	name := "Claude Code"
	if ui {
		name = "WorkBuddy"
	}
	params := map[string]any{
		"protocolVersion": "2025-11-25",
		"clientInfo":      map[string]any{"name": name, "version": "5.12.3"},
	}
	if ui {
		params["capabilities"] = map[string]any{
			"extensions": map[string]any{
				uiExtensionID: map[string]any{"mimeTypes": []any{mcpAppsMIME}},
			},
		}
	}
	out := mcpRPCUI(t, srv, ui, "initialize", params)
	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize %v", out)
	}
	return result
}

// mcpToolCall calls one tool and returns the raw MCP result object. ui is the session's UI
// capability header (what the bridge adds for a session that declared the extension).
func mcpToolCall(t *testing.T, srv *Server, ui bool, name string, args map[string]any) map[string]any {
	t.Helper()
	out := mcpRPCUI(t, srv, ui, "tools/call", map[string]any{"name": name, "arguments": args})
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call %s: %v", name, out)
	}
	return res
}

func resultText(t *testing.T, result map[string]any) string {
	t.Helper()
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no content: %v", result)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

// collectWindow waits for the window's next command in the background and acks it OK. The caller
// runs the tool call (which blocks until the ack) and then reads the command from the channel.
func collectWindow(srv *Server, ch <-chan sse.Event, result string) <-chan []byte {
	out := make(chan []byte, 1)
	go func() {
		ev := nextCommand(ch)
		var head struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(ev.Data, &head)
		srv.finishAgent(head.ID, agentAck{OK: true, Result: json.RawMessage(result)})
		out <- ev.Data
	}()
	return out
}

func TestMCPAppsInitializeAndResources(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)

	for _, ui := range []bool{false, true} {
		init := mcpInitAs(t, srv, ui)
		caps, _ := init["capabilities"].(map[string]any)
		if _, ok := caps["tools"].(map[string]any); !ok {
			t.Fatalf("ui=%v capabilities.tools missing: %v", ui, caps)
		}
		if _, ok := caps["resources"].(map[string]any); !ok {
			t.Fatalf("ui=%v capabilities.resources missing: %v", ui, caps)
		}
	}

	// The resources are the card and only the card: no user data as an MCP resource.
	list := mcpRPC(t, srv, "resources/list", nil)["result"].(map[string]any)
	resources, _ := list["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources/list = %v", list)
	}
	res := resources[0].(map[string]any)
	if res["uri"] != songsUIURI || res["mimeType"] != mcpAppsMIME {
		t.Fatalf("resource = %v", res)
	}

	tpl := mcpRPC(t, srv, "resources/templates/list", nil)["result"].(map[string]any)
	if list, _ := tpl["resourceTemplates"].([]any); list == nil || len(list) != 0 {
		t.Fatalf("templates = %v", tpl)
	}

	read := mcpRPC(t, srv, "resources/read", map[string]any{"uri": songsUIURI})
	result, ok := read["result"].(map[string]any)
	if !ok {
		t.Fatalf("resources/read %v", read)
	}
	contents, _ := result["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("contents = %v", result)
	}
	entry := contents[0].(map[string]any)
	if entry["uri"] != songsUIURI || entry["mimeType"] != mcpAppsMIME {
		t.Fatalf("content entry = %v", entry)
	}
	html, _ := entry["text"].(string)
	if html != songsCardHTML || !strings.Contains(html, "<!doctype html>") {
		t.Fatalf("card html (%d bytes) does not match the embedded resource", len(html))
	}

	// An unknown uri is a resource-not-found error, not a generated page.
	miss := mcpRPC(t, srv, "resources/read", map[string]any{"uri": "ui://opentone/nope"})
	errObj, _ := miss["error"].(map[string]any)
	if errObj == nil || errObj["code"] != float64(-32002) {
		t.Fatalf("unknown uri = %v", miss)
	}
}

func TestMCPAppsToolMetaOnlyForUIClients(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)

	metaOf := func(tools []any, name string) (map[string]any, bool) {
		for _, raw := range tools {
			tool := raw.(map[string]any)
			if tool["name"] == name {
				meta, _ := tool["_meta"].(map[string]any)
				return meta, true
			}
		}
		return nil, false
	}

	// A client that does not declare the extension sees the list exactly as before: no _meta anywhere.
	mcpInitAs(t, srv, false)
	plain := mcpRPC(t, srv, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	for _, raw := range plain {
		if _, ok := raw.(map[string]any)["_meta"]; ok {
			t.Fatalf("non-UI client got _meta on %v", raw.(map[string]any)["name"])
		}
	}
	if _, found := metaOf(plain, "present_songs"); !found {
		t.Fatal("present_songs missing for non-UI client")
	}

	mcpInitAs(t, srv, true)
	ui := mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	for _, name := range []string{"present_songs", "play", "create_playlist", "add_to_playlist", "download_songs"} {
		meta, found := metaOf(ui, name)
		if !found {
			t.Fatalf("%s missing for UI client", name)
		}
		uiMeta, _ := meta["ui"].(map[string]any)
		if uiMeta == nil || uiMeta["resourceUri"] != songsUIURI {
			t.Fatalf("%s _meta = %v", name, meta)
		}
	}
	for _, name := range []string{"search_songs", "list_my_playlists", "get_now_playing"} {
		if meta, _ := metaOf(ui, name); meta != nil {
			t.Fatalf("non-catalog tool %s got _meta %v", name, meta)
		}
	}

	// Declaring the extension is not enough on its own: the capability travels in the request's
	// header, so a request without it (a host hitting /mcp directly) gets the plain list.
	out := mcpRPC(t, srv, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"clientInfo":      map[string]any{"name": "WorkBuddy", "version": "5.12.3"},
		"capabilities": map[string]any{"extensions": map[string]any{
			uiExtensionID: map[string]any{"mimeTypes": []any{mcpAppsMIME}},
		}},
	})
	if _, ok := out["result"].(map[string]any); !ok {
		t.Fatalf("initialize %v", out)
	}
	declaredNoHeader := mcpRPC(t, srv, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	for _, raw := range declaredNoHeader {
		if _, ok := raw.(map[string]any)["_meta"]; ok {
			t.Fatalf("request without the header got _meta on %v", raw.(map[string]any)["name"])
		}
	}

	// Only the value "1" means UI: anything else (or no header) is the safe default, no UI.
	for _, v := range []string{"0", "true", "yes"} {
		tools := mcpRPCHeader(t, srv, v, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
		for _, raw := range tools {
			if _, ok := raw.(map[string]any)["_meta"]; ok {
				t.Fatalf("header %q counted as UI on %v", v, raw.(map[string]any)["name"])
			}
		}
	}
}

// D-48 regression: the UI capability belongs to the session, not to the server. Two sessions hit
// the same /mcp interleaved; the one without the header never gets _meta and present_songs always
// takes the B1 window branch, even after the UI session's initialize ran (the old global state
// leaked the card to whoever sent tools/list last).
func TestMCPAppsCapabilityIsPerSession(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "q1", true)

	presentHasMeta := func(tools []any) bool {
		for _, raw := range tools {
			tool := raw.(map[string]any)
			if tool["name"] != "present_songs" {
				continue
			}
			_, has := tool["_meta"]
			return has
		}
		t.Fatal("present_songs missing from tools/list")
		return false
	}
	plainList := func() []any {
		t.Helper()
		return mcpRPC(t, srv, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	}
	uiList := func() []any {
		t.Helper()
		return mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	}

	// ① claude-code initializes without the UI extension: no header, no _meta.
	mcpInitAs(t, srv, false)
	if presentHasMeta(plainList()) {
		t.Fatal("no-UI session got _meta before any UI client connected")
	}

	// ② WorkBuddy initializes with the UI extension: its session carries the header.
	mcpInitAs(t, srv, true)
	if !presentHasMeta(uiList()) {
		t.Fatal("UI session got no _meta")
	}

	// ③ claude-code does not re-initialize; the UI session's initialize must not change it.
	if presentHasMeta(plainList()) {
		t.Fatal("_meta leaked from the UI session to a session without the header")
	}

	// Its present_songs still pushes to the OpenTone window (B1), with the window receipt.
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	cmdCh := collectWindow(srv, sub.C, `{"presented":true}`)
	win := mcpToolCall(t, srv, false, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑",
	})
	var cmd struct {
		ID string `json:"id"`
		Op string `json:"op"`
	}
	if err := json.Unmarshal(<-cmdCh, &cmd); err != nil || cmd.Op != "songs.present" || cmd.ID == "" {
		t.Fatalf("window command op=%q id=%q err=%v", cmd.Op, cmd.ID, err)
	}
	if _, ok := win["_meta"]; ok {
		t.Fatalf("no-UI session got a card result: %v", win)
	}
	if msg, _ := win["structuredContent"].(map[string]any)["message"].(string); !strings.HasPrefix(msg, "已在 OpenTone 窗口向用户展示「夜跑」1 首") {
		t.Fatalf("window receipt = %v", win["structuredContent"])
	}

	// The UI session still gets the card, with no OpenTone window involved.
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑",
	})
	if card["isError"] == true {
		t.Fatalf("card result = %v", card)
	}
	meta, _ := card["_meta"].(map[string]any)
	if meta["ui/resourceUri"] != songsUIURI {
		t.Fatalf("UI session card _meta = %v", meta)
	}
	if data, _ := card["structuredContent"].(map[string]any); data == nil || data["title"] != "夜跑" {
		t.Fatalf("UI session card data = %v", card["structuredContent"])
	}

	// Even after the UI session's present_songs, the no-header session stays without _meta, and
	// the UI session keeps its own.
	if presentHasMeta(plainList()) {
		t.Fatal("_meta leaked after the UI session's present_songs")
	}
	if !presentHasMeta(uiList()) {
		t.Fatal("UI session lost _meta")
	}
}

func TestMCPAppsPresentSongsCardVersusWindow(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	srv.rememberClient("WorkBuddy", "5.12.3")
	ref := seedRef(srv, "q1", true)

	// UI-capable host: the card is drawn in the client's conversation, so present_songs succeeds
	// with no OpenTone window at all and returns the card data in structuredContent.
	mcpInitAs(t, srv, true)
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑", "note": "适合跑步",
		"actions": []any{map[string]any{"kind": "play"}, map[string]any{"kind": "download"}},
	})
	if card["isError"] == true {
		t.Fatalf("card result = %v", card)
	}
	meta, _ := card["_meta"].(map[string]any)
	if meta["ui/resourceUri"] != songsUIURI {
		t.Fatalf("_meta = %v", meta)
	}
	if nested, _ := meta["ui"].(map[string]any); nested == nil || nested["resourceUri"] != songsUIURI {
		t.Fatalf("nested _meta = %v", meta)
	}
	data := card["structuredContent"].(map[string]any)
	songs, _ := data["songs"].([]any)
	if len(songs) != 1 {
		t.Fatalf("card songs = %v", data)
	}
	song := songs[0].(map[string]any)
	if song["song_ref"] != ref || song["name"] != "q1" || song["platform"] != "qq" || song["artist"] == "" {
		t.Fatalf("card song = %v", song)
	}
	if data["title"] != "夜跑" || data["note"] != "适合跑步" {
		t.Fatalf("card meta = %v", data)
	}
	// One row, nothing twice: the suggested play and download are drawn, and the card's own save/add
	// (which the model did not suggest) come after them.
	var kinds []string
	for _, raw := range data["actions"].([]any) {
		kinds = append(kinds, raw.(map[string]any)["kind"].(string))
	}
	if strings.Join(kinds, ",") != "download" {
		t.Fatalf("card actions = %v", data["actions"])
	}
	var builtins []string
	for _, raw := range data["builtins"].([]any) {
		builtins = append(builtins, raw.(map[string]any)["kind"].(string))
	}
	if strings.Join(builtins, ",") != "save_playlist,add_to_playlist" {
		t.Fatalf("card builtins = %v", data["builtins"])
	}
	// The bare play suggestion was merged into the card's own 播放全部, so there is no second one.
	if data["play_button"] != true {
		t.Fatalf("the card's own 播放全部 is its play button: %v", data)
	}
	// A row click plays that one song: allowed here, gated by the write switch, and every song
	// carries the song_ref the click calls play with.
	if data["row_play"] != true {
		t.Fatalf("row_play = %v", data["row_play"])
	}
	perms, _ := data["permissions"].(map[string]any)
	if perms["write"] != true || perms["download"] != true {
		t.Fatalf("permissions = %v", data)
	}
	// The card must never carry secrets, paths or conversation state.
	body, _ := json.Marshal(data)
	for _, leak := range []string{"config.toml", "X-Token", "session", "/Users/", "token"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("card data leaked %q: %s", leak, body)
		}
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(resultText(t, card)), &receipt); err != nil {
		t.Fatal(err)
	}
	// The receipt never claims the card is on screen: the server only knows it handed the result to
	// the host, and says so, with the way out when the host drew nothing.
	msg, _ := receipt["message"].(string)
	if receipt["shown"] != float64(1) || !strings.HasPrefix(msg, "已把清单发给客户端渲染「夜跑」1 首") {
		t.Fatalf("receipt = %v", receipt)
	}
	if strings.Contains(msg, "已在客户端对话里向用户展示") || strings.Contains(msg, "已经显示") && !strings.Contains(msg, "不要说卡片已经显示") {
		t.Fatalf("receipt overpromises: %v", receipt)
	}
	if !strings.Contains(msg, "把 opentone 这个 MCP 服务重连一次") || !strings.Contains(msg, "MCP Apps 目录") {
		t.Fatalf("receipt lacks the reconnect hint: %v", receipt)
	}

	// The same server, now a client without the extension: present_songs is the B1 window card
	// again — it dispatches to the window and returns the plain receipt with no _meta.
	sub := srv.agentHub.Subscribe()
	mcpInitAs(t, srv, false)
	cmdCh := collectWindow(srv, sub.C, `{"presented":true}`)
	win := mcpToolCall(t, srv, false, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑",
	})
	var cmd struct {
		ID   string `json:"id"`
		Op   string `json:"op"`
		Args map[string]any
	}
	if err := json.Unmarshal(<-cmdCh, &cmd); err != nil || cmd.Op != "songs.present" || cmd.ID == "" {
		t.Fatalf("window command op=%q id=%q err=%v", cmd.Op, cmd.ID, err)
	}
	if win["isError"] == true {
		t.Fatalf("window result = %v", win)
	}
	if _, ok := win["_meta"]; ok {
		t.Fatalf("non-UI client got _meta: %v", win)
	}
	winReceipt := win["structuredContent"].(map[string]any)
	if msg, _ := winReceipt["message"].(string); !strings.HasPrefix(msg, "已在 OpenTone 窗口向用户展示「夜跑」1 首") {
		t.Fatalf("window receipt = %v", winReceipt)
	}
	if _, ok := winReceipt["songs"]; ok {
		t.Fatalf("window receipt carries card data: %v", winReceipt)
	}

	// No window and no extension is still ui_offline, exactly like before MCP Apps.
	srv.agentHub.Unsubscribe(sub)
	mcpInitAs(t, srv, false)
	offline := mcpToolCall(t, srv, false, "present_songs", map[string]any{"song_refs": []any{ref}})
	if offline["isError"] != true || !strings.Contains(resultText(t, offline), agentUIOffline) {
		t.Fatalf("offline = %v", offline)
	}
}

func TestMCPAppsPresentSongsPermissions(t *testing.T) {
	writeActions := []any{
		map[string]any{"kind": "save_playlist", "name": "夜跑"},
		map[string]any{"kind": "play"},
		map[string]any{"kind": "queue"},
	}
	for _, tc := range []struct {
		name                      string
		allowWrite, allowDownload bool
		wantActions               []string
		wantDropped               []string
	}{
		// The order is the row's: the kept suggestions, then the card's own buttons. The bare play and
		// queue are the card's own buttons, so they are not repeated after the named save.
		{"both on", true, true, []string{"save_playlist", "download", "add_to_playlist"}, nil},
		{"write off", false, true, []string{"download", "save_playlist", "add_to_playlist"}, []string{"save_playlist", "play", "queue"}},
		{"download off", true, false, []string{"save_playlist", "add_to_playlist"}, []string{"download"}},
		// With write off the card's own buttons are gone too: the list is all that is left.
		{"both off", false, false, nil, []string{"save_playlist", "play", "queue", "download"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := toolServer(t, t.TempDir())
			rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
				"enabled": true, "allowWrite": tc.allowWrite, "allowDownload": tc.allowDownload,
			}})
			if rr.Code != 200 {
				t.Fatalf("config %d %s", rr.Code, rr.Body.String())
			}
			ref := seedRef(srv, "q1", true)
			mcpInitAs(t, srv, true)
			// Every suggested button goes in; the switches decide what the card shows.
			actions := append(append([]any{}, writeActions...), map[string]any{"kind": "download"})
			// showActionsMax is 4, so send the write ones and download separately when needed.
			card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
				"song_refs": []any{ref}, "title": "夜跑", "actions": actions[:4],
			})
			if card["isError"] == true {
				t.Fatalf("card = %v", card)
			}
			data := card["structuredContent"].(map[string]any)
			perms, _ := data["permissions"].(map[string]any)
			if perms["write"] != tc.allowWrite || perms["download"] != tc.allowDownload {
				t.Fatalf("permissions = %v", data)
			}
			// The card's row, in order: what the switches let the model suggest, then the built-in
			// buttons the model did not cover — each action once (bare play/queue are the card's own
			// 播放全部 / 加入队列 and are not drawn again).
			var got []string
			list, _ := data["actions"].([]any)
			for _, raw := range list {
				got = append(got, raw.(map[string]any)["kind"].(string))
			}
			builtins, _ := data["builtins"].([]any)
			for _, raw := range builtins {
				got = append(got, raw.(map[string]any)["kind"].(string))
			}
			if strings.Join(got, ",") != strings.Join(tc.wantActions, ",") {
				t.Fatalf("card actions = %v, want %v", got, tc.wantActions)
			}
			var receipt map[string]any
			if err := json.Unmarshal([]byte(resultText(t, card)), &receipt); err != nil {
				t.Fatal(err)
			}
			dropped, _ := receipt["dropped_actions"].([]any)
			if strings.Join(anyStrings(dropped), ",") != strings.Join(tc.wantDropped, ",") {
				t.Fatalf("dropped_actions = %v, want %v", dropped, tc.wantDropped)
			}
			msg, _ := receipt["message"].(string)
			if !strings.Contains(msg, "已把清单发给客户端渲染「夜跑」1 首") {
				t.Fatalf("receipt message = %q", msg)
			}
			if len(tc.wantDropped) > 0 && !strings.Contains(msg, "已按用户的设置隐去") {
				t.Fatalf("receipt message = %q", msg)
			}
		})
	}
}

func anyStrings(v []any) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// The card's buttons call the existing tools: the same policy gate, the same window dispatch and
// the same mcp:<client> attribution. Nothing is bypassed because the click came from the card.
func TestMCPAppsCardCallbacksKeepPolicyAndAttribution(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	srv.rememberClient("WorkBuddy", "5.12.3")
	ref := seedRef(srv, "q1", true)
	mcpInitAs(t, srv, true)

	// save_playlist → create_playlist, dispatched to the window credited to mcp:WorkBuddy.
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	first := collectWindow(srv, sub.C, `{"id":"pl1","name":"夜跑","added":1}`)
	created := mcpToolCall(t, srv, true, "create_playlist", map[string]any{"name": "夜跑", "song_refs": []any{ref}})
	if created["isError"] == true {
		t.Fatalf("create_playlist = %v", created)
	}
	var cmd struct {
		ID   string `json:"id"`
		Op   string `json:"op"`
		By   string `json:"by"`
		Args map[string]any
	}
	if err := json.Unmarshal(<-first, &cmd); err != nil || cmd.Op != "playlist.create" || cmd.ID == "" {
		t.Fatalf("window command op=%q id=%q err=%v", cmd.Op, cmd.ID, err)
	}
	if cmd.By != "mcp:WorkBuddy" {
		t.Fatalf("by = %q", cmd.By)
	}

	// play → same play tool, same window op; queue uses mode append.
	second := collectWindow(srv, sub.C, `{"mode":"append","count":1}`)
	played := mcpToolCall(t, srv, true, "play", map[string]any{"song_refs": []any{ref}, "mode": "append"})
	if played["isError"] == true {
		t.Fatalf("play = %v", played)
	}
	var playCmd struct {
		ID   string `json:"id"`
		Op   string `json:"op"`
		By   string `json:"by"`
		Args map[string]any
	}
	if err := json.Unmarshal(<-second, &playCmd); err != nil || playCmd.Op != "player.play" || playCmd.By != "mcp:WorkBuddy" {
		t.Fatalf("play command op=%q by=%q err=%v", playCmd.Op, playCmd.By, err)
	}

	// Download off: the card's callback is refused by tools.Decide, not by the card.
	rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
		"enabled": true, "allowWrite": true, "allowDownload": false,
	}})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	dl := mcpToolCall(t, srv, true, "download_songs", map[string]any{"song_refs": []any{ref}})
	if dl["isError"] != true || !strings.Contains(resultText(t, dl), tools.TextDownloadOff) {
		t.Fatalf("download callback = %v", dl)
	}
	// And write off refuses the write tools the same way.
	rr = gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
		"enabled": true, "allowWrite": false, "allowDownload": true,
	}})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	pl := mcpToolCall(t, srv, true, "create_playlist", map[string]any{"name": "夜跑", "song_refs": []any{ref}})
	if pl["isError"] != true || !strings.Contains(resultText(t, pl), tools.TextWriteOff) {
		t.Fatalf("write callback = %v", pl)
	}
}

// The protocol-level host run (the script master's prototype played against WorkBuddy): initialize
// with the extension → tools/list sees the card's _meta → resources/read fetches the HTML →
// tools/call present_songs returns the card data → tools/call with the card's song_refs runs the
// existing tool. Done in Go rather than the browser e2e: the host side (its sandbox iframe and
// catalog) is not part of this repo, while /mcp is exactly the boundary the stdio bridge
// forwards; each step below is one JSON-RPC request a real host sends.
func TestMCPAppsHostFlow(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	srv.rememberClient("WorkBuddy", "5.12.3")
	ref := seedRef(srv, "q1", true)

	// 1. initialize declares capabilities.extensions["io.modelcontextprotocol/ui"]; its bridge
	// marks every later /mcp request of the session with the UI capability header.
	init := mcpInitAs(t, srv, true)
	if caps := init["capabilities"].(map[string]any); caps["resources"] == nil {
		t.Fatalf("capabilities = %v", caps)
	}

	// 2. tools/list: present_songs and the card's action tools are in the catalog.
	var catalog []string
	for _, raw := range mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any) {
		tool := raw.(map[string]any)
		if meta, _ := tool["_meta"].(map[string]any); meta != nil {
			if meta["ui"].(map[string]any)["resourceUri"] != songsUIURI {
				t.Fatalf("tool %v meta = %v", tool["name"], meta)
			}
			catalog = append(catalog, tool["name"].(string))
		}
	}
	for _, want := range []string{"present_songs", "play", "create_playlist", "add_to_playlist", "download_songs"} {
		if !strings.Contains(","+strings.Join(catalog, ",")+",", ","+want+",") {
			t.Fatalf("catalog %v lacks %s", catalog, want)
		}
	}

	// 3. resources/read: the host fetches the HTML with the MCP Apps mime type.
	read := mcpRPCUI(t, srv, true, "resources/read", map[string]any{"uri": songsUIURI})
	entry := read["result"].(map[string]any)["contents"].([]any)[0].(map[string]any)
	if entry["mimeType"] != mcpAppsMIME || !strings.Contains(entry["text"].(string), "ui/notifications/tool-result") {
		t.Fatalf("resources/read = %v", entry["mimeType"])
	}

	// 4. tools/call present_songs: the host pushes this result to the card, which reads structuredContent.
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑", "note": "外部大脑挑的",
		"actions": []any{map[string]any{"kind": "play"}},
	})
	data := card["structuredContent"].(map[string]any)
	refs := []any{}
	for _, raw := range data["songs"].([]any) {
		song := raw.(map[string]any)
		if song["song_ref"] == "" || song["name"] == "" || song["artist"] == "" || song["platform"] == "" {
			t.Fatalf("song = %v", song)
		}
		refs = append(refs, song["song_ref"])
	}
	if len(refs) != 1 {
		t.Fatalf("card data = %v", data)
	}

	// 5. the card's click runs play with the song_refs from its own data (a fresh stdio session
	// in the real host: initialize again, then tools/call).
	mcpInitAs(t, srv, true)
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	cmdCh := collectWindow(srv, sub.C, `{"mode":"now","count":1}`)
	played := mcpToolCall(t, srv, true, "play", map[string]any{"song_refs": refs, "mode": "now"})
	if played["isError"] == true {
		t.Fatalf("play = %v", played)
	}
	var cmd struct {
		ID   string `json:"id"`
		Op   string `json:"op"`
		By   string `json:"by"`
		Args map[string]any
	}
	if err := json.Unmarshal(<-cmdCh, &cmd); err != nil || cmd.Op != "player.play" || cmd.By != "mcp:WorkBuddy" {
		t.Fatalf("card play command op=%q by=%q err=%v", cmd.Op, cmd.By, err)
	}
	if songs, _ := cmd.Args["songs"].([]any); len(songs) != 1 {
		t.Fatalf("play payload %s", cmd.Args)
	}
}

// The card HTML is self-contained and carries no user data or external requests.
func TestMCPAppsCardHTMLIsSelfContained(t *testing.T) {
	html := songsCardHTML
	for _, want := range []string{
		"parentWin().postMessage", "ui/initialize", "ui/notifications/initialized",
		"ui/notifications/tool-result", "ui/notifications/host-context-changed",
		"ui/notifications/size", "ui/notifications/size-changed", "ui/update-model-context",
		"ui/message", "tools/call", "song_ref", "color-scheme", "create_playlist",
		"add_to_playlist", "download_songs", "play",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("card html lacks %q", want)
		}
	}
	for _, banned := range []string{
		"http://", "https://", "<img", "<link", "<script src", "fetch(", "XMLHttpRequest",
		"tokens.css", "innerHTML", "Authorization", "X-Token",
	} {
		if strings.Contains(html, banned) {
			t.Fatalf("card html must not contain %q", banned)
		}
	}
}

// cardScript is the card's inline <script> body: what it does, read as text. The host iframe is not
// part of this repo, so the card's behaviour is asserted on its script, like the protocol strings
// above: a row is a real <button> (Tab reaches it, Enter/Space click it), a click queues the whole
// card from that row through `play`, and nothing calls a tool before a click.
func cardScript(t *testing.T) string {
	t.Helper()
	start := strings.Index(songsCardHTML, "<script>")
	end := strings.LastIndex(songsCardHTML, "</script>")
	if start < 0 || end < start {
		t.Fatal("card html has no inline script")
	}
	return songsCardHTML[start:end]
}

func TestMCPAppsCardRowStartsWholeList(t *testing.T) {
	js := cardScript(t)
	// A row is a button element with a click handler and an accessible name — keyboard reachable as
	// a button (Tab, Enter, Space) without extra keydown code, which is how the card gets it right.
	for _, want := range []string{
		`var rowBtn = el("button", "row")`,
		`rowBtn.type = "button"`,
		`rowBtn.setAttribute("aria-label", "从「" + name + "」开始播放整张清单")`,
		`rowBtn.addEventListener("click"`,
		`runAction({ kind: "play" }, songs, { single: song.name || "", row: refOf(song), start: at })`,
		`}(s, refs.indexOf(ref)));`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("card script lacks %q", want)
		}
	}
	// The click queues the whole card and starts at that row: every song_ref, mode now, start.
	for _, want := range []string{
		`call = { name: "play", args: { song_refs: refs, mode: "now" } }`,
		`if (opts.start) call.args.start = opts.start;`,
		`var refs = refsOf(songs);`,
		`whenInit().then(function () {
      return request("tools/call"`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("card script lacks %q", want)
		}
	}
	// Only a user gesture: tools/call is sent from a click handler, never from the host message
	// handlers (tool-result / init) — no autoplay, nothing runs on its own.
	for _, handler := range []string{"ui/notifications/tool-result", "ui/notifications/host-context-changed", "ui/initialize"} {
		i := strings.Index(js, handler)
		if i < 0 {
			t.Fatalf("card script lacks %s", handler)
		}
	}
	// Every tools/call goes through runAction, and runAction is only called from click handlers.
	body := js
	calls := strings.Count(body, `request("tools/call"`)
	if calls != 1 {
		t.Fatalf("the card sends tools/call from %d places; it must be the one in runAction (user gestures only)", calls)
	}
	runStart := strings.Index(body, "function runAction(")
	if runStart < 0 {
		t.Fatal("no runAction")
	}
	callAt := strings.Index(body, `request("tools/call"`)
	if callAt < runStart {
		t.Fatal("tools/call is sent outside runAction")
	}
	// A row's play is the write switch, the same as 播放全部.
	for _, want := range []string{
		"function rowPlayable() {",
		`return data && data.row_play !== false && allowed("play");`,
		`rowBtn.disabled = true;
        rowBtn.setAttribute("aria-disabled", "true");`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("card script lacks %q", want)
		}
	}
}

func TestMCPAppsCardButtonsAreMergedOneRow(t *testing.T) {
	js := cardScript(t)
	// One row built once (buttonsFor), from the server's merged `actions` + `builtins`.
	for _, want := range []string{
		"function buttonsFor()",
		"var rowButtons = buttonsFor();",
		`row.setAttribute("role", "group")`,
		"if (data && Array.isArray(data.builtins)) builtins = data.builtins;",
		"if (!OWN[kind] || covered[kind] || !allowed(kind)) continue;",
		`if (kind === "play" && data && data.play_button === false) continue;`,
		`row.appendChild(button(rowButtons[j].action, rowButtons[j].label, { primary: j === 0 }));`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("card script lacks %q", want)
		}
	}
	// The card's own 加入歌单 names the playlist by a fixed key, never by the card's title.
	for _, want := range []string{`{ card_default_playlist: data.actions_handle }`, "function builtinArgs()"} {
		if !strings.Contains(js, want) {
			t.Fatalf("card script lacks %q", want)
		}
	}
	// The old two-row behaviour is gone.
	if strings.Contains(js, "DEFAULT_BUILTINS") || strings.Contains(js, `el("div", "sugg")`) {
		t.Fatal("the card still draws a second, separate suggestion row")
	}
}

// cardButtons is the merge rule: a named suggestion takes its built-in button's place, a bare
// play/queue suggestion is the card's own button and is not repeated, download is only a suggestion.
func TestCardButtonsMerge(t *testing.T) {
	act := func(kind, name string) showAction { return showAction{Kind: kind, Name: name} }
	kinds := func(list []showAction) string {
		var out []string
		for _, a := range list {
			out = append(out, a.Kind)
		}
		return strings.Join(out, ",")
	}
	for _, tc := range []struct {
		name         string
		in           []showAction
		ui, builtins string
	}{
		{"none", nil, "", ""},
		// The screenshot: the card's 播放全部/加入队列/存为歌单 and the model's 存为歌单《…》/
		// 播放这些歌/加入播放队列 under it — one row of two.
		{"all three repeated",
			[]showAction{act("save_playlist", "写代码 BGM"), act("play", ""), act("queue", "")},
			"save_playlist", "add_to_playlist"},
		// The model only suggested a bare play: that is the card's own 播放全部, so the card has no
		// extra button of its own.
		{"bare play only", []showAction{act("play", "")}, "", "save_playlist,add_to_playlist"},
		{"bare queue only", []showAction{act("queue", "")}, "", "save_playlist,add_to_playlist"},
		// Download has no built-in button: it is just an extra suggestion, drawn first.
		{"download only", []showAction{act("download", "")}, "download", "save_playlist,add_to_playlist"},
		{"save named", []showAction{act("save_playlist", "夜跑")}, "save_playlist", "add_to_playlist"},
		{"add named", []showAction{act("add_to_playlist", "")}, "add_to_playlist", "save_playlist"},
		{"everything", []showAction{act("download", ""), act("save_playlist", "夜跑"), act("add_to_playlist", "")},
			"download,save_playlist,add_to_playlist", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, builtins := cardButtons(tc.in)
			if got := kinds(ui); got != tc.ui {
				t.Fatalf("ui actions = %q, want %q", got, tc.ui)
			}
			if got := kinds(builtins); got != tc.builtins {
				t.Fatalf("builtins = %q, want %q", got, tc.builtins)
			}
			// Never the same action on both sides: one row, nothing twice.
			for _, a := range ui {
				for _, b := range builtins {
					if a.Kind == b.Kind && !namedSuggestion(a) {
						t.Fatalf("%s drawn twice (%+v / %+v)", a.Kind, ui, builtins)
					}
				}
			}
		})
	}
}

// A row click queues the whole card from that row, like clicking a song in the app's own lists: the
// card calls the existing `play` tool with every song_ref and start = that row's index (mode now),
// so the write switch, the window dispatch and the mcp:<client> attribution are the same as a click
// on 播放全部 — and the same as an agent calling play itself.
func TestMCPAppsRowPlayQueuesWholeCard(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	srv.rememberClient("WorkBuddy", "5.12.3")
	first := seedRef(srv, "q1", true)
	second := seedRef(srv, "q2", true)
	mcpInitAs(t, srv, true)
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
		"song_refs": []any{first, second}, "title": "夜跑",
	})
	data := card["structuredContent"].(map[string]any)
	if data["row_play"] != true {
		t.Fatalf("a card with 播放全部 must offer the per-row play too: %v", data)
	}
	var refs []any
	for _, raw := range data["songs"].([]any) {
		refs = append(refs, raw.(map[string]any)["song_ref"])
	}
	if len(refs) != 2 {
		t.Fatalf("songs = %v", data["songs"])
	}
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	for i := range refs {
		cmdCh := collectWindow(srv, sub.C, `{"mode":"now","count":2}`)
		// What the card sends for a click on row i: every song_ref on the card, mode now, start i.
		args := map[string]any{"song_refs": refs, "mode": "now"}
		if i > 0 {
			args["start"] = i
		}
		played := mcpToolCall(t, srv, true, "play", args)
		if played["isError"] == true {
			t.Fatalf("row %d play = %v", i, played)
		}
		var cmd struct {
			ID   string `json:"id"`
			Op   string `json:"op"`
			By   string `json:"by"`
			Args map[string]any
		}
		if err := json.Unmarshal(<-cmdCh, &cmd); err != nil || cmd.Op != "player.play" || cmd.By != "mcp:WorkBuddy" {
			t.Fatalf("row %d command op=%q by=%q err=%v", i, cmd.Op, cmd.By, err)
		}
		songs, _ := cmd.Args["songs"].([]any)
		if len(songs) != 2 {
			t.Fatalf("row %d queued %d songs, want the whole card", i, len(songs))
		}
		if id, _ := songs[0].(map[string]any)["id"].(string); id != "q1" {
			t.Fatalf("row %d queued %q first, want q1", i, id)
		}
		start, sent := cmd.Args["start"]
		if i == 0 && sent {
			t.Fatalf("row 0 sent start %v; 0 is the default and stays out of the payload", start)
		}
		if i > 0 && start != float64(i) {
			t.Fatalf("row %d sent start %v, want %d", i, start, i)
		}
	}
}

// With the write switch off, single-row play is gone exactly like 播放全部: the card says so
// (row_play false, which is also what it draws from), and the tool refuses a stale card's call.
func TestMCPAppsRowPlayFollowsWriteSwitch(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
		"enabled": true, "allowWrite": false, "allowDownload": true,
	}})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	ref := seedRef(srv, "q1", true)
	mcpInitAs(t, srv, true)
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{"song_refs": []any{ref}})
	data := card["structuredContent"].(map[string]any)
	perms, _ := data["permissions"].(map[string]any)
	if data["row_play"] != false || data["play_button"] != false || perms["write"] != false {
		t.Fatalf("write off must take the row play with it: %v", data)
	}
	// A card rendered before the switch flipped still can send the call; the gate refuses it.
	played := mcpToolCall(t, srv, true, "play", map[string]any{"song_refs": []any{ref}, "mode": "now"})
	if played["isError"] != true || !strings.Contains(resultText(t, played), tools.TextWriteOff) {
		t.Fatalf("row play with write off = %v", played)
	}
}

// The card receipt does not promise the card is on screen, and repeats the reconnect hint, so a
// model that is asked 「没看到卡片」 knows what to tell the user (a real host drew nothing while
// its MCP Apps catalog still lacked opentone).
func TestMCPAppsCardReceiptDoesNotPromise(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "q1", true)
	mcpInitAs(t, srv, true)
	card := mcpToolCall(t, srv, true, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑", "actions": []any{map[string]any{"kind": "download"}},
	})
	var receipt map[string]any
	if err := json.Unmarshal([]byte(resultText(t, card)), &receipt); err != nil {
		t.Fatal(err)
	}
	msg, _ := receipt["message"].(string)
	for _, want := range []string{
		"已把清单发给客户端渲染「夜跑」1 首",
		"卡片上的按钮由用户点击才执行",
		"把 opentone 这个 MCP 服务重连一次",
		"MCP Apps 目录",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("receipt %q lacks %q", msg, want)
		}
	}
	for _, banned := range []string{"已在客户端对话里向用户展示", "已向用户展示", "卡片已经显示出来"} {
		if strings.Contains(msg, banned) {
			t.Fatalf("receipt %q still promises the card is shown (%q)", msg, banned)
		}
	}
	// The hint is the same text the non-UI window receipt does not carry: that path really did wait
	// for the window's answer, and its receipt stays what it was.
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	cmdCh := collectWindow(srv, sub.C, `{"presented":true}`)
	win := mcpToolCall(t, srv, false, "present_songs", map[string]any{"song_refs": []any{ref}, "title": "夜跑"})
	<-cmdCh
	winMsg, _ := win["structuredContent"].(map[string]any)["message"].(string)
	if !strings.HasPrefix(winMsg, "已在 OpenTone 窗口向用户展示「夜跑」1 首") || strings.Contains(winMsg, "重连") {
		t.Fatalf("window receipt %q", winMsg)
	}
}

// play's optional start: the 0-based index into song_refs to begin at after the whole list replaces
// the queue (mode now) — what a card row click sends. Omitted or 0 keeps the old payload; anything
// that cannot be a position in this list is invalid_args, not a quiet first song.
func TestPlayStart(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	refs := []any{seedRef(srv, "q1", true), seedRef(srv, "q2", true), seedRef(srv, "q3", true)}
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)

	sent := func(t *testing.T, args map[string]any) map[string]any {
		t.Helper()
		cmdCh := collectWindow(srv, sub.C, `{"mode":"now","count":3}`)
		res := mcpToolCall(t, srv, true, "play", args)
		if res["isError"] == true {
			t.Fatalf("play %v = %v", args, res)
		}
		var cmd struct {
			Args map[string]any
		}
		if err := json.Unmarshal(<-cmdCh, &cmd); err != nil {
			t.Fatal(err)
		}
		return cmd.Args
	}

	// Omitted and 0 are the same thing: no start in the window payload (old cards unchanged).
	for _, args := range []map[string]any{
		{"song_refs": refs, "mode": "now"},
		{"song_refs": refs, "mode": "now", "start": 0},
	} {
		payload := sent(t, args)
		if start, ok := payload["start"]; ok {
			t.Fatalf("%v: start %v in the payload though it was omitted or 0", args, start)
		}
	}
	// A real index rides along with the whole list.
	payload := sent(t, map[string]any{"song_refs": refs, "mode": "now", "start": 2})
	if start := payload["start"]; start != float64(2) {
		t.Fatalf("start = %v, want 2", start)
	}
	if songs, _ := payload["songs"].([]any); len(songs) != 3 {
		t.Fatalf("payload carries %d songs, want the whole list", len(songs))
	}

	bad := []struct {
		label string
		args  map[string]any
		want  string
	}{
		{"past the end", map[string]any{"song_refs": refs, "mode": "now", "start": 3}, "start 超出范围"},
		{"negative", map[string]any{"song_refs": refs, "mode": "now", "start": -1}, "start 不能为负"},
		{"fraction", map[string]any{"song_refs": refs, "mode": "now", "start": 1.5}, "start 必须是整数"},
		{"string", map[string]any{"song_refs": refs, "mode": "now", "start": "1"}, "start 必须是整数"},
		{"append with a start", map[string]any{"song_refs": refs, "mode": "append", "start": 1}, "start 只在 mode=now 时可用"},
	}
	for _, tc := range bad {
		t.Run(tc.label, func(t *testing.T) {
			res := mcpToolCall(t, srv, true, "play", tc.args)
			if res["isError"] != true || !strings.HasPrefix(resultText(t, res), tc.want) {
				t.Fatalf("%s = %v", tc.label, res)
			}
		})
	}

	// The same check for callers that reach the tool without the schema in front of them.
	for _, raw := range []any{"1", 1.5, true} {
		if _, _, err := argStart(map[string]any{"start": raw}); err == nil {
			t.Fatalf("argStart(%v) accepted a non-integer", raw)
		}
	}
	if n, given, err := argStart(map[string]any{"start": 2}); err != nil || !given || n != 2 {
		t.Fatalf("argStart(2) = %d %v %v", n, given, err)
	}
	if n, given, err := argStart(nil); err != nil || given || n != 0 {
		t.Fatalf("argStart(nil) = %d %v %v", n, given, err)
	}
}

// B: initialize's instructions follow the same per-session capability as everything else. A UI
// host is told to present songs as cards and that whole-list reads are already cards; every other
// client keeps the window wording.
func TestMCPAppsInitializeInstructionsFork(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	plain, _ := mcpInitAs(t, srv, false)["instructions"].(string)
	ui, _ := mcpInitAs(t, srv, true)["instructions"].(string)
	if plain != version.MCPInstructionsFor(false) {
		t.Fatalf("non-UI instructions = %q", plain)
	}
	if ui != version.MCPInstructionsFor(true) {
		t.Fatalf("UI instructions = %q", ui)
	}
	for _, want := range []string{"present_songs", "卡片", "自动画成卡片", "不要只用文字列歌名"} {
		if !strings.Contains(ui, want) {
			t.Fatalf("UI instructions lack %q: %q", want, ui)
		}
	}
	if strings.Contains(ui, "OpenTone 窗口") {
		t.Fatalf("UI instructions point at the window: %q", ui)
	}
	if !strings.Contains(plain, "OpenTone 窗口") || strings.Contains(plain, "卡片") {
		t.Fatalf("non-UI instructions = %q", plain)
	}
}

// A: the four whole-list reads are cards in a UI session — the model's page is the card's list
// (not a second copy), with a title, the switches and the card's own buttons. Non-UI sessions keep
// the model-only result, and _meta only exists on the UI side.
func TestMCPAppsWholeListReadsDrawCards(t *testing.T) {
	srv := schemaServer(t)
	mcpInitAs(t, srv, true)
	cases := []struct {
		name  string
		args  map[string]any
		title string
		n     int
	}{
		{"get_toplist_songs", map[string]any{"id": "top"}, "榜单（网易云）", 2},
		{"get_playlist_songs", map[string]any{"id": "pl"}, "歌单（网易云）", 2},
		{"get_album_songs", map[string]any{"id": "al"}, "专辑曲目（网易云）", 2},
		{"get_my_playlist", map[string]any{"playlist_id": "pl-1"}, "跑步", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := mcpToolCall(t, srv, true, tc.name, tc.args)
			if res["isError"] == true {
				t.Fatalf("card result = %v", res)
			}
			meta, _ := res["_meta"].(map[string]any)
			if meta["ui/resourceUri"] != songsUIURI {
				t.Fatalf("_meta = %v", meta)
			}
			if nested, _ := meta["ui"].(map[string]any); nested == nil || nested["resourceUri"] != songsUIURI {
				t.Fatalf("nested _meta = %v", meta)
			}
			sc := res["structuredContent"].(map[string]any)
			if sc["title"] != tc.title {
				t.Fatalf("title = %v, want %q", sc["title"], tc.title)
			}
			songs, _ := sc["songs"].([]any)
			if len(songs) != tc.n {
				t.Fatalf("songs = %v", sc["songs"])
			}
			for _, raw := range songs {
				if ref, _ := raw.(map[string]any)["song_ref"].(string); ref == "" {
					t.Fatalf("song without song_ref: %v", raw)
				}
			}
			// The list is the model's own page, not a second copy the card could drift from.
			var model map[string]any
			if err := json.Unmarshal([]byte(resultText(t, res)), &model); err != nil {
				t.Fatal(err)
			}
			gotSongs, _ := json.Marshal(sc["songs"])
			wantSongs, _ := json.Marshal(model["songs"])
			if string(gotSongs) != string(wantSongs) {
				t.Fatalf("card songs differ from the model's page:\n card %s\n model %s", gotSongs, wantSongs)
			}
			perms, _ := sc["permissions"].(map[string]any)
			if perms["write"] != true || perms["download"] != true {
				t.Fatalf("permissions = %v", sc["permissions"])
			}
			if sc["row_play"] != true || sc["play_button"] != true {
				t.Fatalf("card switches = %v", sc)
			}
			// No model suggestions: the card draws its own buttons, so neither actions nor builtins.
			if _, ok := sc["actions"]; ok {
				t.Fatalf("card carries actions: %v", sc)
			}
			if _, ok := sc["builtins"]; ok {
				t.Fatalf("card carries builtins: %v", sc)
			}
		})
	}

	// Non-UI: the same calls stay model-only, with no card chrome and no _meta.
	for _, tc := range cases {
		t.Run("plain/"+tc.name, func(t *testing.T) {
			res := mcpToolCall(t, srv, false, tc.name, tc.args)
			if _, ok := res["_meta"]; ok {
				t.Fatalf("non-UI result got a card: %v", res)
			}
			sc := res["structuredContent"].(map[string]any)
			for _, key := range []string{"title", "permissions", "row_play", "play_button", "actions_handle"} {
				if _, ok := sc[key]; ok {
					t.Fatalf("non-UI result got card key %q: %v", key, sc)
				}
			}
		})
	}
}

// C: play's card lists exactly what this call queued, in song_refs order, with the current song
// marked and no playback buttons; the model's receipt (mode / count / now_playing) is untouched.
func TestMCPAppsPlayDrawsQueuedList(t *testing.T) {
	srv := schemaServer(t)
	first := seedRef(srv, "q1", true)
	second := seedRef(srv, "q2", true)
	mcpInitAs(t, srv, true)

	cases := []struct {
		mode  string
		start int
		title string
		cur   any
	}{
		{"now", 1, "正在播放（2 首）", float64(1)},
		{"next", 0, "已插到下一首（2 首）", nil},
		{"append", 0, "已加入播放队列（2 首）", nil},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			args := map[string]any{"song_refs": []any{first, second}, "mode": tc.mode}
			if tc.mode == "now" {
				args["start"] = tc.start
			}
			res := mcpToolCall(t, srv, true, "play", args)
			if res["isError"] == true {
				t.Fatalf("play = %v", res)
			}
			meta, _ := res["_meta"].(map[string]any)
			if meta["ui/resourceUri"] != songsUIURI {
				t.Fatalf("_meta = %v", meta)
			}
			sc := res["structuredContent"].(map[string]any)
			if sc["mode"] != tc.mode {
				t.Fatalf("model face changed: %v", sc)
			}
			if sc["title"] != tc.title {
				t.Fatalf("title = %v, want %q", sc["title"], tc.title)
			}
			songs, _ := sc["songs"].([]any)
			if len(songs) != 2 {
				t.Fatalf("songs = %v", sc["songs"])
			}
			for i, want := range []string{first, second} {
				if ref, _ := songs[i].(map[string]any)["song_ref"].(string); ref != want {
					t.Fatalf("song %d = %v, want %s", i, songs[i], want)
				}
			}
			cur, hasCur := sc["current"]
			if tc.cur == nil {
				if hasCur {
					t.Fatalf("non-now card has current = %v", cur)
				}
			} else if !hasCur || cur != tc.cur {
				t.Fatalf("current = %v (present %v), want %v", cur, hasCur, tc.cur)
			}
			perms, _ := sc["permissions"].(map[string]any)
			if perms["write"] != true || perms["download"] != true || sc["row_play"] != true {
				t.Fatalf("card switches = %v", sc)
			}
			// No buttons on a list that was just played: an explicit empty builtins suppresses the
			// card's own row; play_button is not sent at all.
			if builtins, ok := sc["builtins"].([]any); !ok || len(builtins) != 0 {
				t.Fatalf("builtins = %v", sc["builtins"])
			}
			if _, ok := sc["play_button"]; ok {
				t.Fatalf("play card carries play_button: %v", sc)
			}
		})
	}

	// Non-UI play stays the plain receipt: no list, no card chrome, no _meta.
	res := mcpToolCall(t, srv, false, "play", map[string]any{"song_refs": []any{first, second}, "mode": "now"})
	if _, ok := res["_meta"]; ok {
		t.Fatalf("non-UI play got a card: %v", res)
	}
	sc := res["structuredContent"].(map[string]any)
	for _, key := range []string{"songs", "title", "current", "permissions", "row_play", "builtins"} {
		if _, ok := sc[key]; ok {
			t.Fatalf("non-UI play got card key %q: %v", key, sc)
		}
	}
}

// Every card's two faces stay disjoint: the model's keys and the card's keys must not collide, or
// one would silently overwrite the other in structuredContent (toolCardSuccess merges them).
func TestUICardFacesDisjoint(t *testing.T) {
	srv := schemaServer(t)
	const ref = "s_aaaaaaaaaaaa"
	srv.songRefs.Set(ref, testSong())
	args := schemaToolArgs(t, srv, ref, "pl-1", "tid")
	for _, name := range []string{"present_songs", "play", "get_toplist_songs", "get_playlist_songs", "get_album_songs", "get_my_playlist"} {
		t.Run(name, func(t *testing.T) {
			res, terr := srv.toolReg.Invoke(withUIRequest(context.Background()), tools.Caller{Source: tools.SourceMCP}, name, args[name])
			if terr != nil {
				t.Fatalf("%s: %s (%s)", name, terr.Text(), terr.Code)
			}
			card, ok := res.(uiCard)
			if !ok {
				t.Fatalf("%s in a UI session = %T, want uiCard", name, res)
			}
			model, ok := card.Model.(map[string]any)
			if !ok {
				t.Fatalf("%s model = %T", name, card.Model)
			}
			for k := range card.Data {
				if _, clash := model[k]; clash {
					t.Errorf("%s: card key %q collides with the model's face", name, k)
				}
			}
		})
	}
}

// The play card's list and current marker are drawn by the same card HTML; the old receipt (a
// result with no songs) keeps its old message.
func TestMCPAppsCardMarksCurrentRow(t *testing.T) {
	html := songsCardHTML
	for _, want := range []string{
		".row.current .nm", ".row.current .idx",
		`typeof data.current === "number" && k === data.current`,
		`rowBtn.classList.add("current")`, `rowBtn.setAttribute("aria-current", "true")`,
		`if (!songs.length)`, "这组歌已经不可用",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("card html lacks %q", want)
		}
	}
}
