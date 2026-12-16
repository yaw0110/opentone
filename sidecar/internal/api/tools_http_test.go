package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// newTestConfig writes config.toml inside dir with downloadDir = dir/downloads. A config
// without downloadDir falls back to ~/Music/OpenTone (config.DefaultDownloadDir), which puts
// fake test files in the user's real music library (D-49). An existing config.toml is kept
// (restart tests reuse the dir) — downloadDir is only prepended if it lacks one.
func newTestConfig(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	line := "downloadDir = " + strconv.Quote(filepath.Join(dir, "downloads")) + "\n"
	raw, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(raw), "downloadDir") {
		return path
	}
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte(line), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// toolServer opens a server on dir (same dir = same config and db).
func toolServer(t *testing.T, dir string) *Server {
	t.Helper()
	srv, err := New(Options{
		Token: "t", Config: newTestConfig(t, dir), DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{
			IDVal: "qq", NameVal: "QQ",
			SearchFn: func(string, int, int) ([]model.Song, bool, error) {
				return []model.Song{{ID: "q1", Name: "晴天", Artist: "周杰伦", Duration: 269}}, false, nil
			},
			LyricsFn: func(*model.Song) (string, error) { return "[00:01.00]第一行", nil },
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func toolReq(t *testing.T, srv *Server, method, path, origin string, body any) (int, map[string]any) {
	t.Helper()
	var rdr *bytes.Reader
	switch b := body.(type) {
	case nil:
		rdr = bytes.NewReader(nil)
	case string:
		rdr = bytes.NewReader([]byte(b))
	default:
		raw, _ := json.Marshal(b)
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("X-Token", "t")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s %s: %d %s", method, path, rr.Code, rr.Body.String())
	}
	return rr.Code, m
}

func listNames(t *testing.T, srv *Server, source, origin string) []string {
	t.Helper()
	code, m := toolReq(t, srv, http.MethodGet, "/api/tools?source="+source, origin, nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("list %s %d %v", source, code, m)
	}
	var out []string
	for _, raw := range m["tools"].([]any) {
		tool := raw.(map[string]any)
		if tool["description"] == "" || tool["schema"] == nil || tool["risk"] == "" {
			t.Fatalf("shape %v", tool)
		}
		out = append(out, tool["name"].(string))
	}
	return out
}

func callTool(t *testing.T, srv *Server, origin string, body map[string]any) (int, map[string]any) {
	t.Helper()
	return toolReq(t, srv, http.MethodPost, "/api/tools/call", origin, body)
}

func errOf(t *testing.T, m map[string]any) (code, message, hint string) {
	t.Helper()
	if m["ok"] != false {
		t.Fatalf("not an error %v", m)
	}
	e := m["error"].(map[string]any)
	if _, ok := e["hint"]; !ok {
		t.Fatalf("hint missing %v", e)
	}
	return e["code"].(string), e["message"].(string), e["hint"].(string)
}

func TestToolsListVisibility(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	if n := len(listNames(t, srv, "app", "")); n != 33 {
		t.Fatalf("app sees %d", n)
	}
	if n := len(listNames(t, srv, "app", "http://localhost:1420")); n != 33 {
		t.Fatalf("app from window sees %d", n)
	}
	for _, src := range []string{"cli", "mcp"} {
		if n := len(listNames(t, srv, src, "")); n != 0 {
			t.Fatalf("%s sees %d with mcp off", src, n)
		}
	}
	enableDownloadMCP(t, srv, false)
	cli := listNames(t, srv, "cli", "")
	if len(cli) != 29 || strings.Contains(strings.Join(cli, ","), "download_songs") {
		t.Fatalf("cli %d %v", len(cli), cli)
	}
	if rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{"allowWrite": false}}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if n := len(listNames(t, srv, "mcp", "")); n != 17 {
		t.Fatalf("mcp read-only %d", n)
	}
	if n := len(listNames(t, srv, "app", "")); n != 33 {
		t.Fatalf("app must ignore [mcp] switches, sees %d", n)
	}

	for _, tc := range []struct {
		path, origin string
		status       int
		code         string
	}{
		{"/api/tools", "", 400, "invalid_args"},
		{"/api/tools?source=web", "", 400, "invalid_args"},
		{"/api/tools?source=cli", "http://localhost:1420", 403, "source_denied"},
		{"/api/tools?source=mcp", "http://evil.example", 403, "source_denied"},
	} {
		status, m := toolReq(t, srv, http.MethodGet, tc.path, tc.origin, nil)
		code, _, _ := errOf(t, m)
		if status != tc.status || code != tc.code {
			t.Fatalf("%s %s: %d %s", tc.path, tc.origin, status, code)
		}
	}
}

func TestToolsCall(t *testing.T) {
	srv := toolServer(t, t.TempDir())

	status, m := callTool(t, srv, "http://localhost:1420", map[string]any{"name": "list_platforms", "source": "app"})
	if status != 200 || m["ok"] != true || m["result"].(map[string]any)["platforms"] == nil {
		t.Fatalf("app call %d %v", status, m)
	}

	cases := []struct {
		label     string
		origin    string
		body      any
		status    int
		code, msg string
		hint      string
	}{
		{"bad json", "", "{", 400, "invalid_args", "请求体不是有效的 JSON", "格式为 {name, arguments, source}"},
		{"no source", "", map[string]any{"name": "list_platforms"}, 400, "invalid_args", "缺少调用来源 source", "来源只能是 app、mcp 或 cli"},
		{"browser as cli", "http://localhost:1420", map[string]any{"name": "list_platforms", "source": "cli"}, 403, "source_denied", "浏览器里只能以 app 身份调用工具", ""},
		{"no name", "", map[string]any{"source": "app"}, 400, "invalid_args", "缺少工具名 name", "先用 GET /api/tools 列出可用工具"},
		{"unknown", "", map[string]any{"name": "nope", "source": "app"}, 200, "unknown_tool", "没有这个工具：nope", "先列出可用工具"},
		// B3: the hint now names the schema's own parameter.
		{"missing arg", "", map[string]any{"name": "search_songs", "source": "app", "arguments": map[string]any{}}, 200, "invalid_args", "缺少参数 query", "按工具说明补上再调用"},
		{"misspelt arg", "", map[string]any{"name": "add_to_playlist", "source": "app", "arguments": map[string]any{"playlist_id": "p1", "song_ids": []any{"s_1"}}}, 200, "invalid_args", "缺少参数 song_refs", "按工具说明补上再调用"},
		{"enum", "", map[string]any{"name": "playback_control", "source": "app", "arguments": map[string]any{"action": "stop"}}, 200, "invalid_args", "action 只能是 pause、resume、next 或 previous", ""},
		{"cli while mcp off", "", map[string]any{"name": "get_lyrics", "source": "cli", "arguments": map[string]any{"song_ref": "s_zzzzzzzzzzzz"}}, 200, "permission_off", "已在设置里关闭外部 agent", "请在 OpenTone 设置里打开『外部 agent（MCP）』"},
		{"ref expired app", "", map[string]any{"name": "get_lyrics", "source": "app", "arguments": map[string]any{"song_ref": "s_zzzzzzzzzzzz"}}, 200, "ref_expired", "song_ref 已失效", "请重新搜索"},
		{"window offline", "", map[string]any{"name": "get_now_playing", "source": "app"}, 200, "ui_offline", "OpenTone 窗口未就绪", "请打开 OpenTone 后重试"},
	}
	for _, tc := range cases {
		var status int
		var m map[string]any
		if s, ok := tc.body.(string); ok {
			status, m = toolReq(t, srv, http.MethodPost, "/api/tools/call", tc.origin, s)
		} else {
			status, m = callTool(t, srv, tc.origin, tc.body.(map[string]any))
		}
		code, msg, hint := errOf(t, m)
		if status != tc.status || code != tc.code || msg != tc.msg || hint != tc.hint {
			t.Fatalf("%s: %d %q %q %q", tc.label, status, code, msg, hint)
		}
	}

	// cli obeys allowDownload; app does not.
	enableDownloadMCP(t, srv, false)
	_, m = callTool(t, srv, "", map[string]any{"name": "retry_download", "source": "cli", "arguments": map[string]any{"task_id": "x"}})
	if code, msg, _ := errOf(t, m); code != "permission_off" || msg != agentDownloadOff {
		t.Fatalf("cli download %s %s", code, msg)
	}
	_, m = callTool(t, srv, "", map[string]any{"name": "retry_download", "source": "app", "arguments": map[string]any{"task_id": "x"}})
	if code, msg, _ := errOf(t, m); code != "not_found" || msg != "没有这个下载任务" {
		t.Fatalf("app download %s %s", code, msg)
	}
}

func TestToolsSameResultMCPAndHTTP(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, false)
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"search_songs", map[string]any{"query": "晴天"}},
		{"list_platforms", map[string]any{}},
		{"list_my_playlists", map[string]any{}},
	} {
		_, isErr, viaMCP := mcpCall(t, srv, call.name, call.args)
		if isErr {
			t.Fatalf("mcp %s", call.name)
		}
		for _, src := range []string{"app", "cli", "mcp"} {
			_, m := callTool(t, srv, "", map[string]any{"name": call.name, "source": src, "arguments": call.args})
			if m["ok"] != true || !reflect.DeepEqual(m["result"], any(viaMCP)) {
				t.Fatalf("%s %s: %v vs %v", call.name, src, m["result"], viaMCP)
			}
		}
	}
}

func TestSongRefSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	enableDownloadMCP(t, srv, false)
	_, isErr, res := mcpCall(t, srv, "search_songs", map[string]any{"query": "晴天"})
	if isErr {
		t.Fatal(res)
	}
	ref := res["songs"].([]any)[0].(map[string]any)["versions"].([]any)[0].(map[string]any)["song_ref"].(string)
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	again := toolServer(t, dir)
	_, m := callTool(t, again, "", map[string]any{"name": "get_lyrics", "source": "app", "arguments": map[string]any{"song_ref": ref}})
	if m["ok"] != true || m["result"].(map[string]any)["text"] != "第一行" {
		t.Fatalf("after restart %v", m)
	}
	text, isErr, _ := mcpCall(t, again, "get_lyrics", map[string]any{"song_ref": ref})
	if isErr {
		t.Fatalf("mcp after restart %s", text)
	}
}

func TestRefStoreRetention(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "refs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	song := func(id string) util.Song {
		s := util.Song{Playable: true}
		s.ID, s.Name, s.Source, s.Platform = id, id, "qq", "qq"
		return s
	}

	r := newRefStoreClock(db, clock)
	for i := 0; i < 200; i++ {
		s := song("b" + itoa(i))
		r.Set(songRef(s), s)
	}
	if n, _ := db.SongRefCount(); n != 0 {
		t.Fatalf("written on the request path: %d", n)
	}
	r.Flush()
	if n, _ := db.SongRefCount(); n != 200 {
		t.Fatalf("batch %d", n)
	}
	// Re-binding an unchanged ref within a day queues nothing.
	s := song("b1")
	r.Set(songRef(s), s)
	r.mu.Lock()
	queued := len(r.pending)
	r.mu.Unlock()
	if queued != 0 {
		t.Fatalf("unchanged ref queued %d", queued)
	}
	// A changed song is queued again.
	s.Name = "改名"
	r.Set(songRef(s), s)
	r.mu.Lock()
	queued = len(r.pending)
	r.mu.Unlock()
	if queued != 1 {
		t.Fatalf("changed ref queued %d", queued)
	}
	r.Close()

	// A fresh process (empty memory) two days later still resolves and refreshes the row.
	now = now.Add(48 * time.Hour)
	r2 := newRefStoreClock(db, clock)
	got, ok := r2.Get(songRef(s))
	if !ok || got.Name != "改名" {
		t.Fatalf("restart %v %+v", ok, got)
	}
	r2.Close()
	row, _ := db.GetSongRef(songRef(s))
	if row == nil || row.UpdatedAt != now.Unix() {
		t.Fatalf("not refreshed %+v", row)
	}

	// 29 days later: b7 (last written 31 days ago) is stale and resolves to nothing
	// even before a prune; the refreshed ref is still good.
	now = now.Add(29 * 24 * time.Hour)
	stale := song("b7")
	if row, _ := db.GetSongRef(songRef(stale)); row == nil {
		t.Fatal("b7 should still be on disk before the prune")
	}
	r3 := &refStore{mem: newRefStore(nil).mem, db: db, now: clock, pending: map[string]store.SongRefRow{}}
	if _, ok := r3.Get(songRef(stale)); ok {
		t.Fatal("stale ref resolved")
	}
	// Opening prunes by age: only the refreshed ref is left.
	r4 := newRefStoreClock(db, clock)
	defer r4.Close()
	if n, _ := db.SongRefCount(); n != 1 {
		t.Fatalf("prune left %d", n)
	}
	if _, ok := r4.Get(songRef(s)); !ok {
		t.Fatal("refreshed ref pruned")
	}
}
