package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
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
	if acts, _ := data["actions"].([]any); len(acts) != 2 {
		t.Fatalf("card actions = %v", data)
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
	msg, _ := receipt["message"].(string)
	if receipt["shown"] != float64(1) || !strings.HasPrefix(msg, "已在客户端对话里向用户展示「夜跑」1 首") {
		t.Fatalf("receipt = %v", receipt)
	}
	if !strings.Contains(msg, "用户点击前不会执行") || receipt["suggested_actions"] != float64(2) {
		t.Fatalf("receipt = %v", receipt)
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
		{"both on", true, true, []string{"save_playlist", "play", "queue", "download"}, nil},
		{"write off", false, true, []string{"download"}, []string{"save_playlist", "play", "queue"}},
		{"download off", true, false, []string{"save_playlist", "play", "queue"}, []string{"download"}},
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
			var got []string
			list, _ := data["actions"].([]any)
			for _, raw := range list {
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
			if !strings.Contains(msg, "已在客户端对话里向用户展示「夜跑」1 首") {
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
