package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// testPlugin plays from audioBase (a loopback fake upstream) with a Cookie the user typed in.
func testPlugin(version, audioBase string) string {
	return `// ==OpenTonePlugin==
// @id          demo
// @name        测试音源
// @version     ` + version + `
// @api         1
// @author      tests
// @description 只有假数据
// ==/OpenTonePlugin==
module.exports = {
  stream: { ext: "mp3", headers: { Referer: "https://demo.example/" } },
  settings: [{ key: "cookie", label: "Cookie", type: "password" }],
  async search(q) {
    return { songs: [{ id: "s1", name: q + "（插件）", artist: "假歌手", duration: 180, extra: { token: "t-1" } }], hasMore: false };
  },
  async url(song) {
    return { url: "` + audioBase + `/" + song.id + ".mp3?k=" + song.extra.token, headers: { Cookie: ot.settings.get("cookie") } };
  },
  async lyrics() { return "[00:01.00]假歌词"; },
};`
}

type pluginEnv struct {
	srv     *Server
	dir     string
	mu      sync.Mutex
	gotHdrs []http.Header
	audio   *httptest.Server
}

func newPluginEnv(t *testing.T) *pluginEnv {
	t.Helper()
	e := &pluginEnv{dir: t.TempDir()}
	e.audio = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		h := r.Header.Clone()
		h.Set("X-Req-URL", r.URL.String())
		e.gotHdrs = append(e.gotHdrs, h)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "audio/mpeg")
		if strings.HasPrefix(r.URL.Path, "/big") { // passes the download size check
			body := make([]byte, 66*1024)
			copy(body, "ID3\x03\x00\x00")
			w.Write(body)
			return
		}
		w.Write([]byte("ID3fake-mp3"))
	}))
	t.Cleanup(e.audio.Close)
	var err error
	e.srv, err = New(Options{Token: "t", Config: newTestConfig(t, e.dir), DataDir: filepath.Join(e.dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.srv.Shutdown(context.Background()) })
	return e
}

func (e *pluginEnv) do(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("X-Token", "t")
	rr := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rr, req)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func TestPluginHTTPFlow(t *testing.T) {
	e := newPluginEnv(t)
	// The user had picked platforms by hand: a new plugin must be added to the list (装好默认启用).
	f := e.srv.cfg.Get()
	f.Platforms = []string{"netease"}
	if err := e.srv.cfg.Put(f); err != nil {
		t.Fatal(err)
	}
	if code, m := e.do(t, "GET", "/api/plugins", nil); code != 200 || len(m["plugins"].([]any)) != 0 {
		t.Fatalf("list %d %v", code, m)
	}
	if code, m := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": "module.exports = {}"}); code != 400 || m["error"] != "invalid_plugin" || m["message"] == "" {
		t.Fatalf("bad plugin %d %v", code, m)
	}
	if code, _ := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": "x", "url": "https://a.example/x.js"}); code != 400 {
		t.Fatal("text + url accepted")
	}
	code, pv := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": testPlugin("1.0.0", e.audio.URL), "origin": "file"})
	if code != 200 || pv["kind"] != "install" || pv["id"] != "demo" || pv["stageId"] == "" {
		t.Fatalf("inspect %d %v", code, pv)
	}
	if _, ok := e.srv.providers.Get("demo"); ok {
		t.Fatal("registered before install")
	}
	code, info := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": pv["stageId"]})
	if code != 200 || info["enabled"] != true || info["running"] != true || info["createdBy"] != "user" {
		t.Fatalf("install %d %v", code, info)
	}
	if got := e.srv.cfg.Get().Platforms; len(got) != 2 || got[1] != "demo" {
		t.Fatalf("platforms %v", got)
	}
	_, plats := e.doList(t, "/api/platforms")
	last := plats[len(plats)-1].(map[string]any)
	if last["id"] != "demo" || last["plugin"] != true || last["version"] != "1.0.0" {
		t.Fatalf("platforms %v", plats)
	}
	if first := plats[0].(map[string]any); first["plugin"] != nil || first["version"] != nil {
		t.Fatalf("non-plugin provider grew plugin fields: %v", first)
	}

	// search through the normal pipeline
	rr := e.raw(t, "GET", "/api/search?q=晴天&platforms=demo&limit=5")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "晴天（插件）") {
		t.Fatalf("search %d %s", rr.Code, rr.Body.String())
	}

	// settings: password stored, never returned
	if code, m := e.do(t, "PUT", "/api/plugins/demo/settings", map[string]any{"values": map[string]any{"cookie": "SESSION=abcdef"}}); code != 200 ||
		strings.Contains(fmt.Sprint(m), "abcdef") {
		t.Fatalf("settings put %d %v", code, m)
	}
	if code, m := e.do(t, "GET", "/api/plugins/demo/settings", nil); code != 200 || strings.Contains(fmt.Sprint(m), "abcdef") ||
		m["settings"].([]any)[0].(map[string]any)["set"] != true {
		t.Fatalf("settings get %d %v", code, m)
	}
	if code, _ := e.do(t, "GET", "/api/plugins", nil); code != 200 {
		t.Fatal("list")
	}
	if rr := e.raw(t, "GET", "/api/plugins"); strings.Contains(rr.Body.String(), "abcdef") {
		t.Fatal("password in list")
	}

	// stream: plugin URL + Cookie header through the guarded client
	song := util.Song{}
	song.ID, song.Name, song.Source = "s1", "晴天（插件）", "demo"
	song.Extra = map[string]string{"token": "t-1"}
	song.Normalize()
	b64, err := util.EncodeSongB64(&song)
	if err != nil {
		t.Fatal(err)
	}
	if rr := e.raw(t, "GET", "/api/stream?s="+b64); rr.Code != 502 {
		t.Fatalf("loopback audio must be refused for plugins, got %d", rr.Code)
	}
	netguard.SetAllowLoopback(true)
	defer netguard.SetAllowLoopback(false)
	rr = e.raw(t, "GET", "/api/stream?s="+b64)
	if rr.Code != 200 || rr.Body.String() != "ID3fake-mp3" {
		t.Fatalf("stream %d %q", rr.Code, rr.Body.String())
	}
	e.mu.Lock()
	h := e.gotHdrs[len(e.gotHdrs)-1]
	e.mu.Unlock()
	if h.Get("Cookie") != "SESSION=abcdef" || h.Get("Referer") != "https://demo.example/" {
		t.Fatalf("upstream headers %v", h)
	}

	// disable, enable, uninstall
	if code, m := e.do(t, "PUT", "/api/plugins/demo", map[string]any{"enabled": false}); code != 200 || m["running"] != false {
		t.Fatalf("disable %d %v", code, m)
	}
	if _, ok := e.srv.providers.Get("demo"); ok {
		t.Fatal("disabled still registered")
	}
	if code, _ := e.do(t, "PUT", "/api/plugins/demo", map[string]any{"enabled": true}); code != 200 {
		t.Fatal("enable")
	}
	if code, _ := e.do(t, "POST", "/api/plugins/demo/reload", nil); code != 200 {
		t.Fatal("reload")
	}
	if code, _ := e.do(t, "DELETE", "/api/plugins/demo", nil); code != 200 {
		t.Fatal("uninstall")
	}
	if code, m := e.do(t, "DELETE", "/api/plugins/demo", nil); code != 404 || m["error"] != "not_found" {
		t.Fatalf("second uninstall %d %v", code, m)
	}
	if code, _ := e.do(t, "PUT", "/api/plugins/demo", map[string]any{"enabled": true}); code != 404 {
		t.Fatal("enable unknown")
	}
}

func (e *pluginEnv) raw(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Token", "t")
	rr := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rr, req)
	return rr
}

func (e *pluginEnv) rawBody(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("X-Token", "t")
	rr := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rr, req)
	return rr
}

func (e *pluginEnv) doList(t *testing.T, path string) (int, []any) {
	t.Helper()
	rr := e.raw(t, "GET", path)
	var l []any
	_ = json.Unmarshal(rr.Body.Bytes(), &l)
	return rr.Code, l
}

// window answers the next agent command with ok and reports what it saw.
func pluginWindow(t *testing.T, s *Server, ok bool) <-chan map[string]any {
	t.Helper()
	sub := s.agentHub.Subscribe()
	out := make(chan map[string]any, 4)
	go func() {
		defer s.agentHub.Unsubscribe(sub)
		for ev := range sub.C {
			if ev.Name != "command" {
				continue
			}
			var cmd map[string]any
			_ = json.Unmarshal(ev.Data, &cmd)
			out <- cmd
			ack := agentAck{OK: ok}
			if !ok {
				ack.Error = "用户没有确认安装"
			}
			s.finishAgent(cmd["id"].(string), ack)
			return
		}
	}()
	return out
}

func TestInstallPluginToolAlwaysAsksTheWindow(t *testing.T) {
	e := newPluginEnv(t)
	code := testPlugin("1.0.0", "https://audio.example")
	app := tools.Caller{Source: tools.SourceApp, SessionID: "sess1", Confirmed: true} // approved in chat: still asks
	if _, terr := e.srv.toolReg.Invoke(context.Background(), app, "install_plugin", map[string]any{"code": code}); terr == nil || terr.Code != tools.CodeUIOffline {
		t.Fatalf("no window: %v", terr)
	}
	if _, ok := e.srv.plugins.Get("demo"); ok {
		t.Fatal("installed without a window")
	}
	seen := pluginWindow(t, e.srv, false)
	if _, terr := e.srv.toolReg.Invoke(context.Background(), app, "install_plugin", map[string]any{"code": code}); terr == nil || terr.Code != tools.CodeRejected {
		t.Fatalf("rejected: %v", terr)
	}
	if cmd := <-seen; cmd["op"] != "plugin.install" || cmd["args"].(map[string]any)["preview"].(map[string]any)["id"] != "demo" {
		t.Fatalf("command %v", cmd)
	}
	if _, ok := e.srv.plugins.Get("demo"); ok {
		t.Fatal("installed although the user said no")
	}
	seen = pluginWindow(t, e.srv, true)
	res, terr := e.srv.toolReg.Invoke(context.Background(), app, "install_plugin", map[string]any{"code": code})
	if terr != nil {
		t.Fatal(terr)
	}
	<-seen
	if got := res.(map[string]any)["installed"].(map[string]any); got["id"] != "demo" || got["kind"] != "install" {
		t.Fatalf("result %v", res)
	}
	info, _ := e.srv.plugins.Get("demo")
	if info.CreatedBy != "sess1" {
		t.Fatalf("created_by %q", info.CreatedBy)
	}
	// bad code: readable invalid_args, no window
	if _, terr := e.srv.toolReg.Invoke(context.Background(), app, "install_plugin", map[string]any{"code": "module.exports = {}"}); terr == nil ||
		terr.Code != tools.CodeInvalidArgs || !strings.Contains(terr.Message, "OpenTonePlugin") {
		t.Fatalf("bad code: %v", terr)
	}
	// list / inspect never return setting values
	_, _ = e.srv.plugins.PutSettings("demo", map[string]*string{"cookie": strp("SESSION=zzzzzz")})
	res, _ = e.srv.toolReg.Invoke(context.Background(), app, "list_plugins", nil)
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "zzzzzz") || !strings.Contains(string(b), `"filled":true`) {
		t.Fatalf("list_plugins %s", b)
	}
	res, terr = e.srv.toolReg.Invoke(context.Background(), app, "inspect_plugin", map[string]any{"code": testPlugin("1.1.0", "https://audio.example")})
	if terr != nil || res.(map[string]any)["kind"] != "upgrade" || res.(map[string]any)["stageId"] != nil {
		t.Fatalf("inspect %v %v", res, terr)
	}
}

func TestUninstallPluginToolConfirmation(t *testing.T) {
	e := newPluginEnv(t)
	install := func() {
		pv, err := e.srv.plugins.Inspect(context.Background(), pluginInspect(testPlugin("1.0.0", "https://a.example")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.srv.plugins.Install(pv.StageID, "user"); err != nil {
			t.Fatal(err)
		}
	}
	install()
	// approved in the conversation: no window round trip
	app := tools.Caller{Source: tools.SourceApp, SessionID: "s", Confirmed: true}
	if _, terr := e.srv.toolReg.Invoke(context.Background(), app, "uninstall_plugin", map[string]any{"plugin_id": "demo"}); terr != nil {
		t.Fatal(terr)
	}
	install()
	// an external agent: the window confirms
	enableMCPWrite(t, e.srv)
	seen := pluginWindow(t, e.srv, true)
	if _, terr := e.srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "uninstall_plugin", map[string]any{"plugin_id": "demo"}); terr != nil {
		t.Fatal(terr)
	}
	select {
	case cmd := <-seen:
		if cmd["op"] != "plugin.uninstall" {
			t.Fatalf("op %v", cmd["op"])
		}
	case <-time.After(time.Second):
		t.Fatal("no window confirmation for mcp")
	}
	if _, ok := e.srv.plugins.Get("demo"); ok {
		t.Fatal("still installed")
	}
}

func enableMCPWrite(t *testing.T, s *Server) {
	t.Helper()
	f := s.cfg.Get()
	on := true
	f.MCP.Enabled, f.MCP.AllowWrite = &on, &on
	if err := s.cfg.Put(f); err != nil {
		t.Fatal(err)
	}
}

func strp(s string) *string { return &s }

func pluginInspect(code string) plugin.InspectInput {
	return plugin.InspectInput{Text: code, Origin: plugin.OriginText}
}

// The integration path of PLUGIN-SPEC §8: a plugin song goes through find_songs, download, a playlist,
// a sidecar restart, and plays again from the playlist with its extra intact.
func TestPluginSongThroughDownloadPlaylistAndRestart(t *testing.T) {
	e := newPluginEnv(t)
	netguard.SetAllowLoopback(true)
	defer netguard.SetAllowLoopback(false)
	pv, err := e.srv.plugins.Inspect(context.Background(), pluginInspect(testPlugin("1.0.0", e.audio.URL)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.plugins.Install(pv.StageID, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.plugins.PutSettings("demo", map[string]*string{"cookie": strp("SESSION=dl")}); err != nil {
		t.Fatal(err)
	}
	music := filepath.Join(e.dir, "Music")
	if code, m := e.do(t, "PUT", "/api/config", map[string]any{"downloadDir": music, "downloadFormat": "original", "platforms": []string{"demo"}}); code != 200 {
		t.Fatalf("config %d %v", code, m)
	}

	// find_songs searches the enabled platforms: only the plugin here.
	res, terr := e.srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceApp, SessionID: "s"}, "find_songs", map[string]any{"queries": []any{"晴天"}})
	if terr != nil {
		t.Fatal(terr)
	}
	if b, _ := json.Marshal(res); !strings.Contains(string(b), "晴天（插件）") {
		t.Fatalf("find_songs %s", b)
	}

	song := map[string]any{"id": "big1", "name": "晴天（插件）", "artist": "假歌手", "source": "demo", "platform": "demo", "duration": 180, "extra": map[string]string{"token": "t-1"}}
	code, enq := e.do(t, "POST", "/api/downloads", map[string]any{"song": song})
	if code != 200 || enq["id"] == nil {
		t.Fatalf("enqueue %d %v", code, enq)
	}
	var tasks []map[string]any
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		rr := e.raw(t, "GET", "/api/downloads")
		_ = json.Unmarshal(rr.Body.Bytes(), &tasks)
		if len(tasks) > 0 && (tasks[0]["status"] == "done" || tasks[0]["status"] == "error") {
			break
		}
	}
	if len(tasks) == 0 || tasks[0]["status"] != "done" {
		t.Fatalf("download %v", tasks)
	}
	if b, err := os.ReadFile(tasks[0]["path"].(string)); err != nil || len(b) != 66*1024 {
		t.Fatalf("file %q %v", b, err)
	}
	e.mu.Lock()
	h := e.gotHdrs[len(e.gotHdrs)-1]
	e.mu.Unlock()
	if h.Get("Cookie") != "SESSION=dl" {
		t.Fatalf("download request headers %v", h)
	}

	if code, m := e.do(t, "POST", "/api/library/playlists", map[string]any{"id": "p1", "name": "插件歌", "songs": []any{song}}); code != 200 && code != 201 {
		t.Fatalf("add to playlist %d %v", code, m)
	}

	// substitution candidates come from the enabled platforms, plugins included
	rr0 := e.rawBody(t, "POST", "/api/match", map[string]any{"song": map[string]any{"id": "n1", "name": "晴天", "artist": "假歌手", "source": "netease", "duration": 180}})
	if rr0.Code != 200 || !strings.Contains(rr0.Body.String(), `"source":"demo"`) {
		t.Fatalf("match %d %s", rr0.Code, rr0.Body.String())
	}

	// restart on the same config + data: the plugin comes back from the table and its file
	_ = e.srv.Shutdown(context.Background())
	e.srv, err = New(Options{Token: "t", Config: filepath.Join(e.dir, "config.toml"), DataDir: filepath.Join(e.dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.srv.providers.Get("demo"); !ok {
		t.Fatal("plugin not back after restart")
	}
	rr := e.raw(t, "GET", "/api/library")
	if !strings.Contains(rr.Body.String(), `"token":"t-1"`) {
		t.Fatalf("playlist lost the plugin's extra: %s", rr.Body.String())
	}
	s := util.Song{}
	s.ID, s.Name, s.Source, s.Extra = "big1", "晴天（插件）", "demo", map[string]string{"token": "t-1"}
	s.Normalize()
	b64, _ := util.EncodeSongB64(&s)
	if rr := e.raw(t, "GET", "/api/stream?s="+b64); rr.Code != 200 || rr.Body.Len() != 66*1024 {
		t.Fatalf("stream after restart %d %d bytes", rr.Code, rr.Body.Len())
	}
	e.mu.Lock()
	h = e.gotHdrs[len(e.gotHdrs)-1]
	e.mu.Unlock()
	if h.Get("Cookie") != "SESSION=dl" || !strings.Contains(h.Get("X-Req-URL"), "k=t-1") {
		t.Fatalf("settings lost after restart: %v", h)
	}
}

func hasPlatform(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// A source the user had switched off in 平台 keeps that switch when another plugin takes it over: the
// taken-over id is not new on this machine, so OnInstalled must not add it back to config.toml.
func TestPluginTakeoverKeepsTheSourceSwitchedOff(t *testing.T) {
	e := newPluginEnv(t)
	f := e.srv.cfg.Get()
	f.Platforms = []string{"netease"}
	if err := e.srv.cfg.Put(f); err != nil {
		t.Fatal(err)
	}
	solo := `// ==OpenTonePlugin==
// @id          solo
// @name        单音源
// @version     1.0.0
// @api         1
// ==/OpenTonePlugin==
module.exports = { async search() { return { songs: [], hasMore: false }; } };`
	code, pv := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": solo, "origin": "file"})
	if code != 200 {
		t.Fatalf("inspect solo %d %v", code, pv)
	}
	if code, info := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": pv["stageId"]}); code != 200 {
		t.Fatalf("install solo %d %v", code, info)
	}
	if got := e.srv.cfg.Get().Platforms; !hasPlatform(got, "solo") {
		t.Fatalf("a new plugin should be enabled: %v", got)
	}
	// the user switches it off (the list is not empty: an empty list means "no filtering at all")
	f = e.srv.cfg.Get()
	f.Platforms = []string{"netease"}
	if err := e.srv.cfg.Put(f); err != nil {
		t.Fatal(err)
	}
	pack := `// ==OpenTonePlugin==
// @id          pack
// @name        音源包
// @version     1.0.0
// @api         2
// ==/OpenTonePlugin==
// ==OpenToneSource==
// @id          solo
// @name        单音源
// ==/OpenToneSource==
module.exports = { async search() { return { songs: [], hasMore: false }; } };`
	code, pv = e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": pack, "origin": "file"})
	if code != 200 {
		t.Fatalf("inspect pack %d %v", code, pv)
	}
	if code, info := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": pv["stageId"]}); code != 200 {
		t.Fatalf("install pack %d %v", code, info)
	}
	if got := e.srv.cfg.Get().Platforms; hasPlatform(got, "solo") {
		t.Fatalf("taking over the source turned it back on: %v", got)
	}
}
