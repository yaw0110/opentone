package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func enableMCP(t *testing.T, h http.Handler, token string) {
	t.Helper()
	rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"mcp": map[string]any{"enabled": true}})
	if rr.Code != 200 {
		t.Fatalf("enable %d %s", rr.Code, rr.Body.String())
	}
	var cfg struct {
		MCP struct {
			Enabled       bool `json:"enabled"`
			AllowWrite    bool `json:"allowWrite"`
			AllowDownload bool `json:"allowDownload"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.MCP.Enabled || !cfg.MCP.AllowWrite || cfg.MCP.AllowDownload {
		t.Fatalf("mcp flags %+v", cfg.MCP)
	}
}

func postMCP(t *testing.T, h http.Handler, token string, body any, origin string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func rpc(method string, id any, params any) map[string]any {
	m := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != nil {
		m["id"] = id
	}
	if params != nil {
		m["params"] = params
	}
	return m
}

func asMap(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatalf("json %s: %v", rr.Body.String(), err)
	}
	return m
}

func TestMCPProtocol(t *testing.T) {
	reg := provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})
	srv, token, _ := newTestServer(t, reg)
	h := srv.Handler()

	off := postMCP(t, h, token, rpc("initialize", 1, map[string]any{"protocolVersion": "2025-11-25"}), "")
	if off.Code != 403 {
		t.Fatalf("disabled %d %s", off.Code, off.Body.String())
	}
	if !strings.Contains(off.Body.String(), `"mcp_disabled"`) {
		t.Fatalf("body %s", off.Body.String())
	}

	enableMCP(t, h, token)

	// B4: the five cases the handshake must get right (WorkBuddy sends 2025-11-25).
	for _, tc := range []struct{ asked, want string }{
		{"2025-03-26", "2025-03-26"},
		{"2025-06-18", "2025-06-18"},
		{"2025-11-25", "2025-11-25"},
		{"2026-07-28", "2026-07-28"},
		{"1999-01-01", "2026-07-28"},
	} {
		rr := postMCP(t, h, token, rpc("initialize", 1, map[string]any{
			"protocolVersion": tc.asked,
			"clientInfo":      map[string]string{"name": "Claude Code", "version": "2.1.0"},
		}), "")
		if rr.Code != 200 {
			t.Fatalf("%s %d %s", tc.asked, rr.Code, rr.Body.String())
		}
		result := asMap(t, rr)["result"].(map[string]any)
		if result["protocolVersion"] != tc.want {
			t.Fatalf("asked %s got %v", tc.asked, result["protocolVersion"])
		}
		caps := result["capabilities"].(map[string]any)["tools"].(map[string]any)
		if caps["listChanged"] != false {
			t.Fatalf("listChanged %v", caps["listChanged"])
		}
		info := result["serverInfo"].(map[string]any)
		if info["name"] != "opentone" || info["version"] == "" {
			t.Fatalf("serverInfo %v", info)
		}
	}

	note := postMCP(t, h, token, rpc("notifications/initialized", nil, nil), "")
	if note.Code != 202 || note.Body.Len() != 0 {
		t.Fatalf("notification %d %q", note.Code, note.Body.String())
	}

	origin := postMCP(t, h, token, rpc("ping", 1, nil), "http://evil.example")
	if origin.Code != 403 {
		t.Fatalf("origin %d %s", origin.Code, origin.Body.String())
	}
	if origin.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("cors leaked %q", origin.Header().Get("Access-Control-Allow-Origin"))
	}
	opt := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	opt.Header.Set("Origin", "http://localhost:1420")
	opt.Header.Set("X-Token", token)
	optRR := httptest.NewRecorder()
	h.ServeHTTP(optRR, opt)
	if optRR.Code != 403 || optRR.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight %d origin %q", optRR.Code, optRR.Header().Get("Access-Control-Allow-Origin"))
	}

	batch := postMCP(t, h, token, []any{rpc("ping", 1, nil)}, "")
	if batch.Code != 200 || !strings.Contains(batch.Body.String(), "-32600") {
		t.Fatalf("batch %d %s", batch.Code, batch.Body.String())
	}

	list := asMap(t, postMCP(t, h, token, rpc("tools/list", 2, nil), ""))
	tools := list["result"].(map[string]any)["tools"].([]any)
	write := map[string]bool{
		"create_playlist": true, "add_to_playlist": true, "remove_from_playlist": true,
		"reorder_playlist": true, "rename_playlist": true, "delete_playlist": true,
		"play": true, "playback_control": true, "get_now_playing": true,
		"install_plugin": true, "set_plugin_enabled": true, "uninstall_plugin": true,
	}
	if len(tools) != 17+len(write) {
		t.Fatalf("tools %d", len(tools))
	}
	seen := map[string]bool{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		name := tool["name"].(string)
		seen[name] = true
		schema, ok := tool["inputSchema"].(map[string]any)
		if !ok || schema["type"] != "object" {
			t.Fatalf("schema %v", name)
		}
		ann := tool["annotations"].(map[string]any)
		if _, ok := ann["openWorldHint"].(bool); !ok {
			t.Fatalf("openWorld %v", name)
		}
		wantRead := !write[name] || name == "get_now_playing"
		if ann["readOnlyHint"] != wantRead {
			t.Fatalf("readOnly %s %v", name, ann)
		}
		if write[name] && name != "get_now_playing" {
			wantDes := name == "remove_from_playlist" || name == "delete_playlist" || name == "uninstall_plugin"
			if ann["destructiveHint"] != wantDes {
				t.Fatalf("destructive %s %v", name, ann)
			}
		}
	}
	for name := range write {
		if !seen[name] {
			t.Fatalf("missing %s", name)
		}
	}

	st := doReq(t, h, "GET", "/api/mcp/status", token, nil)
	if st.Code != 200 {
		t.Fatal(st.Body.String())
	}
	var status struct {
		Enabled    bool     `json:"enabled"`
		Running    bool     `json:"running"`
		Command    string   `json:"command"`
		Args       []string `json:"args"`
		LastClient *struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"lastClient"`
	}
	if err := json.Unmarshal(st.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Enabled || !status.Running || status.Command == "" || status.LastClient == nil || status.LastClient.Name != "Claude Code" {
		t.Fatalf("status %+v", status)
	}
	if len(status.Args) < 3 || status.Args[0] != "mcp" || status.Args[1] != "--config" {
		t.Fatalf("args %v", status.Args)
	}
}

func TestMCPSearchRulesLyricsAndRef(t *testing.T) {
	var kugou atomic.Int32
	netease := &provider.Fake{
		IDVal: "netease", NameVal: "网易云",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "n1", Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269},
			}, false, nil
		},
		LyricsFn: func(*model.Song) (string, error) {
			return "[00:01.00]第一行\n[00:05.50]第二行\n[ti:晴天]\n", nil
		},
	}
	qq := &provider.Fake{
		IDVal: "qq", NameVal: "QQ音乐",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "q1", Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269},
				{ID: "q2", Name: "晴天DJ版", Artist: "某人", Duration: 200},
				{ID: "q3", Name: "七里香", Artist: "周杰伦", Duration: 300},
			}, false, nil
		},
	}
	kugouP := &provider.Fake{
		IDVal: "kugou", NameVal: "酷狗",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			kugou.Add(1)
			return []model.Song{{ID: "k1", Name: "晴天", Artist: "周杰伦", Duration: 269}}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(netease, qq, kugouP))
	h := srv.Handler()
	enableMCP(t, h, token)
	rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms": []string{"netease", "qq"}, "platformOrder": []string{"netease", "qq", "kugou"},
	})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if rr = doReq(t, h, "POST", "/api/blacklist/keywords", token, map[string]any{"keyword": "dj"}); rr.Code != 200 {
		t.Fatalf("keyword %d %s", rr.Code, rr.Body.String())
	}

	call := func() map[string]any {
		t.Helper()
		body := asMap(t, postMCP(t, h, token, rpc("tools/call", 1, map[string]any{
			"name": "search_songs", "arguments": map[string]any{"query": "晴天", "limit": 10},
		}), ""))
		result := body["result"].(map[string]any)
		if result["isError"] == true {
			t.Fatalf("search error %v", result)
		}
		return result["structuredContent"].(map[string]any)
	}
	first := call()
	second := call()
	songs := first["songs"].([]any)
	if len(songs) < 1 {
		t.Fatalf("groups %v", first)
	}
	top := songs[0].(map[string]any)
	if top["name"] != "晴天" {
		t.Fatalf("top %v", top["name"])
	}
	versions := top["versions"].([]any)
	if len(versions) != 2 {
		t.Fatalf("versions %d (hidden DJ should be gone) %v", len(versions), versions)
	}
	if versions[0].(map[string]any)["platform"] != "netease" {
		t.Fatalf("priority %v", versions)
	}
	if _, ok := versions[0].(map[string]any)["name"]; ok {
		t.Fatalf("same fields leaked %v", versions[0])
	}
	if _, ok := top["versions_total"]; ok {
		t.Fatalf("versions_total on an uncut group %v", top["versions_total"])
	}
	if _, ok := top["note"]; ok {
		t.Fatalf("note on a short group %v", top["note"])
	}
	ref := versions[0].(map[string]any)["song_ref"].(string)
	ref2 := second["songs"].([]any)[0].(map[string]any)["versions"].([]any)[0].(map[string]any)["song_ref"].(string)
	if ref != ref2 || !strings.HasPrefix(ref, "s_") || len(ref) != 14 {
		t.Fatalf("ref %q %q", ref, ref2)
	}
	other := ""
	for _, raw := range songs {
		g := raw.(map[string]any)
		if g["name"] == "七里香" {
			other = g["versions"].([]any)[0].(map[string]any)["song_ref"].(string)
		}
		if strings.Contains(g["name"].(string), "DJ") {
			t.Fatalf("blacklist leaked %v", g["name"])
		}
	}
	if other == "" || other == ref {
		t.Fatalf("second ref %q", other)
	}
	if kugou.Load() != 0 {
		t.Fatalf("disabled platform searched %d", kugou.Load())
	}

	ly := asMap(t, postMCP(t, h, token, rpc("tools/call", 2, map[string]any{
		"name": "get_lyrics", "arguments": map[string]any{"song_ref": ref},
	}), ""))
	lyRes := ly["result"].(map[string]any)
	if lyRes["isError"] == true {
		t.Fatal(lyRes)
	}
	text := lyRes["structuredContent"].(map[string]any)["text"].(string)
	if text != "第一行\n第二行" || strings.Contains(text, "[") {
		t.Fatalf("lyrics %q", text)
	}
	plain := lyRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(plain, "第一行") || strings.Contains(plain, "[00:") {
		t.Fatalf("content %s", plain)
	}

	miss := asMap(t, postMCP(t, h, token, rpc("tools/call", 3, map[string]any{
		"name": "get_lyrics", "arguments": map[string]any{"song_ref": "s_zzzzzzzzzzzz"},
	}), ""))
	missRes := miss["result"].(map[string]any)
	if missRes["isError"] != true || !strings.Contains(missRes["content"].([]any)[0].(map[string]any)["text"].(string), "song_ref 已失效") {
		t.Fatalf("miss %v", missRes)
	}

	badPlat := asMap(t, postMCP(t, h, token, rpc("tools/call", 4, map[string]any{
		"name": "search_playlists", "arguments": map[string]any{"query": "摇滚", "platform": "netease"},
	}), ""))
	if badPlat["result"].(map[string]any)["isError"] != true {
		t.Fatalf("playlist cap %v", badPlat["result"])
	}
}

func TestMCPSearchVersionFieldsAndCap(t *testing.T) {
	unplayable := map[string]string{"playable": "false"}
	plain := func(id string, duration int, extra map[string]string) model.Song {
		return model.Song{ID: id, Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: duration, Extra: extra}
	}
	netease := &provider.Fake{
		IDVal: "netease", NameVal: "网易云",
		SearchFn: func(q string, _, _ int) ([]model.Song, bool, error) {
			if q == "短" {
				return []model.Song{
					{ID: "u0", Name: "晴天", Artist: "周杰伦", Album: "", Duration: 80, Extra: unplayable},
					plain("p0", 269, nil),
					plain("u1", 100, unplayable),
					{ID: "dj", Name: "晴天 (DJ版)", Artist: "周杰伦", Album: "混音", Duration: 200},
				}, false, nil
			}
			songs := []model.Song{plain("u", 269, unplayable)}
			for i := 0; i < 7; i++ {
				songs = append(songs, plain("p"+string(rune('0'+i)), 269+i, nil))
			}
			return songs, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(netease))
	h := srv.Handler()
	enableMCP(t, h, token)

	list := asMap(t, postMCP(t, h, token, rpc("tools/list", 1, nil), ""))
	var desc string
	for _, raw := range list["result"].(map[string]any)["tools"].([]any) {
		tool := raw.(map[string]any)
		if tool["name"] == "search_songs" {
			desc = tool["description"].(string)
		}
	}
	if !strings.Contains(desc, "versions 已按 OpenTone 的排序给出，第一个最推荐") {
		t.Fatalf("description %q", desc)
	}

	call := func(query string) map[string]any {
		t.Helper()
		body := asMap(t, postMCP(t, h, token, rpc("tools/call", 2, map[string]any{
			"name": "search_songs", "arguments": map[string]any{"query": query, "limit": 10},
		}), ""))
		result := body["result"].(map[string]any)
		if result["isError"] == true {
			t.Fatalf("search %v", result)
		}
		songs := result["structuredContent"].(map[string]any)["songs"].([]any)
		if len(songs) != 1 {
			t.Fatalf("groups %d", len(songs))
		}
		return songs[0].(map[string]any)
	}

	// D1: the model gets at most 3 versions; playable only as false; empty and
	// group-equal fields left out; versions_total only when versions were cut.
	short := call("短")
	if short["name"] != "晴天" || short["album"] != "叶惠美" || short["duration"].(float64) != 269 {
		t.Fatalf("head %v", short)
	}
	if short["versions_total"].(float64) != 4 {
		t.Fatalf("versions_total %v", short["versions_total"])
	}
	if _, ok := short["note"]; ok {
		t.Fatalf("note %v", short["note"])
	}
	sv := short["versions"].([]any)
	if len(sv) != 3 {
		t.Fatalf("len %d", len(sv))
	}
	first := sv[0].(map[string]any)
	if first["platform"] != "netease" || first["song_ref"] == nil {
		t.Fatalf("first %v", first)
	}
	for _, key := range []string{"name", "artist", "album", "duration", "playable", "vip"} {
		if _, ok := first[key]; ok {
			t.Fatalf("%s leaked %v", key, first)
		}
	}
	dj := sv[1].(map[string]any)
	if dj["name"] != "晴天 (DJ版)" || dj["album"] != "混音" || dj["duration"].(float64) != 200 {
		t.Fatalf("dj %v", dj)
	}
	for _, key := range []string{"artist", "playable"} {
		if _, ok := dj[key]; ok {
			t.Fatalf("%s leaked %v", key, dj)
		}
	}
	blank := sv[2].(map[string]any)
	if blank["playable"] != false || blank["duration"].(float64) != 80 {
		t.Fatalf("unplayable %v", blank)
	}
	for _, key := range []string{"name", "album"} {
		if _, ok := blank[key]; ok {
			t.Fatalf("%s leaked (same or empty) %v", key, blank)
		}
	}

	long := call("晴天")
	if long["versions_total"].(float64) != 8 {
		t.Fatalf("versions_total %v", long["versions_total"])
	}
	lv := long["versions"].([]any)
	if len(lv) != 3 {
		t.Fatalf("cap %d", len(lv))
	}
	if _, ok := long["note"]; ok {
		t.Fatalf("group note %v", long["note"])
	}
	for i, raw := range lv {
		v := raw.(map[string]any)
		if _, ok := v["playable"]; ok {
			t.Fatalf("unplayable in the first 3: %v", v)
		}
		if i == 0 {
			if _, ok := v["duration"]; ok {
				t.Fatalf("head duration leaked %v", v)
			}
			continue
		}
		if v["duration"].(float64) != float64(269+i) {
			t.Fatalf("rank order %d %v", i, v)
		}
	}
}

func TestMCPRuntimeFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	body := "downloadDir = " + strconvQuote(filepath.Join(dir, "dl")) + "\n[mcp]\nenabled = true\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := api.New(api.Options{
		Token: "test-token", Config: cfgPath, DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	url, err := srv.ListenAndServe(0)
	if err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "mcp-runtime.json")
	assertRuntime(t, rt, url)
	if rr := doReq(t, srv.Handler(), "PUT", "/api/config", "test-token", map[string]any{"mcp": map[string]any{"enabled": false}}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if _, err := os.Stat(rt); !os.IsNotExist(err) {
		t.Fatalf("file remains after switch off: %v", err)
	}
	if rr := doReq(t, srv.Handler(), "PUT", "/api/config", "test-token", map[string]any{"mcp": map[string]any{"enabled": true}}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	assertRuntime(t, rt, url)
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rt); !os.IsNotExist(err) {
		t.Fatalf("file remains after shutdown: %v", err)
	}
}

func TestMCPEmbeddedWritesNothing(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	body := "downloadDir = " + strconvQuote(filepath.Join(dir, "downloads")) + "\n[mcp]\nenabled = true\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	config.SetRootDir(root)
	srv, err := api.New(api.Options{
		Token: "test-token", Config: cfgPath, DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"}),
	})
	config.SetRootDir("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	if _, err := srv.ListenAndServe(0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mcp-runtime.json")); !os.IsNotExist(err) {
		t.Fatalf("embedded wrote runtime file: %v", err)
	}
	rr := postMCP(t, srv.Handler(), "test-token", rpc("initialize", 1, map[string]any{"protocolVersion": "2025-11-25"}), "")
	if rr.Code != 403 || !strings.Contains(rr.Body.String(), "mcp_disabled") {
		t.Fatalf("embedded mcp %d %s", rr.Code, rr.Body.String())
	}
}

func assertRuntime(t *testing.T, path, url string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	var rt struct {
		URL   string `json:"url"`
		Token string `json:"token"`
		PID   int    `json:"pid"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &rt); err != nil {
		t.Fatal(err)
	}
	if rt.URL != url || rt.PID != os.Getpid() || rt.Token == "" {
		t.Fatalf("runtime url/pid mismatch (url ok=%v pid ok=%v token set=%v)", rt.URL == url, rt.PID == os.Getpid(), rt.Token != "")
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
