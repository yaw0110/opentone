package api

// B4: every tool's outputSchema must describe what tools/call really returns.
//
// The test is in package api (not api_test) so it can call the tools on a
// server built here, with the window round trips stubbed the way the real
// window answers them.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// TestOutputSchemasCoverEveryTool: no tool may ship without a description of
// what it returns, and every schema is the object form the spec recommends.
func TestOutputSchemasCoverEveryTool(t *testing.T) {
	srv := schemaTestServer(t, provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"}))
	all := srv.toolReg.All()
	// docs/TOOLS.md: 34 tools in all, 33 of them for the in-app conversation.
	if len(all) != 34 {
		t.Fatalf("tools %d, want 34 (see docs/TOOLS.md)", len(all))
	}
	for _, tool := range all {
		out := srv.outputs[tool.Name]
		if out.Schema == nil {
			t.Errorf("%s: no outputSchema", tool.Name)
			continue
		}
		if out.Schema["type"] != "object" {
			t.Errorf("%s: outputSchema type %v", tool.Name, out.Schema["type"])
		}
		props, ok := out.Schema["properties"].(map[string]any)
		if !ok || len(props) == 0 {
			t.Errorf("%s: outputSchema without properties", tool.Name)
		}
		for name, raw := range props {
			prop, _ := raw.(map[string]any)
			if prop == nil || prop["type"] == nil {
				t.Errorf("%s: property %s has no type", tool.Name, name)
			}
			if _, bad := prop["format"]; bad {
				t.Errorf("%s: property %s uses format (not used here)", tool.Name, name)
			}
		}
		for _, name := range requiredList(out.Schema) {
			if _, ok := props[name]; !ok {
				t.Errorf("%s: required %s is not a property", tool.Name, name)
			}
		}
	}
	// A schema for a tool that no longer exists is dead weight.
	for name := range srv.outputs {
		if _, ok := srv.toolReg.Lookup(name); !ok {
			t.Errorf("outputSchema for unknown tool %s", name)
		}
	}
}

// TestOutputSchemasMatchResults runs every tool against a fake platform and its
// own example calls and checks the result, key by key, against outputSchema:
// every key the result has is described, every required key is there, and the
// declared types match. Runs under -race: the tools run as tools/call runs them.
func TestOutputSchemasMatchResults(t *testing.T) {
	const (
		ref = "s_aaaaaaaaaaaa"
		pid = "pl-1"
		tid = "1786000000000001"
	)
	srv := schemaServer(t)
	srv.songRefs.Set(ref, testSong())
	args := schemaToolArgs(t, srv, ref, pid, tid)

	for _, tool := range srv.toolReg.All() {
		t.Run(tool.Name, func(t *testing.T) {
			schema := srv.outputs[tool.Name].Schema
			if schema == nil {
				t.Fatalf("no outputSchema")
			}
			toolArgs, ok := args[tool.Name]
			if !ok {
				t.Fatalf("no example call for %s", tool.Name)
			}
			// The in-app conversation's own tools run as app; everything else as mcp.
			caller := tools.Caller{Source: tools.SourceMCP}
			if tool.For(tools.SourceApp) && !tool.For(tools.SourceMCP) {
				caller = tools.Caller{Source: tools.SourceApp, SessionID: "sess-1"}
			}
			res, terr := srv.toolReg.Invoke(context.Background(), caller, tool.Name, toolArgs)
			if terr != nil {
				if schemaErrorCases[tool.Name] {
					if terr.Code != tools.CodeNotFound {
						t.Fatalf("want not_found, got %s: %s", terr.Code, terr.Text())
					}
					return
				}
				t.Fatalf("call failed: %s (%s)", terr.Text(), terr.Code)
			}
			value := tools.ForModel(res)
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var val any
			if err := json.Unmarshal(raw, &val); err != nil {
				t.Fatal(err)
			}
			checkAgainst(t, "", schema, val)
		})
	}

	// The examples in outputSchemas are the calls a model would make, and they
	// must be valid arguments (the registry refuses unknown keys).
	for name, out := range srv.outputs {
		if out.Example == nil {
			continue
		}
		tool, ok := srv.toolReg.Lookup(name)
		if !ok {
			t.Fatalf("%s: no such tool", name)
		}
		if terr := tools.Validate(tool.Schema, out.Example); terr != nil {
			t.Errorf("%s: example is not valid arguments: %s", name, terr.Text())
		}
	}
}

// TestUIOutputSchemasMatchResults is D-56: a UI-capable session's tools/list must
// describe the structuredContent it really gets. The card tools answer with two
// faces in one object — the model's receipt and the card's own data (present_songs'
// card, tool_present.go:presentCard) — and the host validates that object against
// the outputSchema of this session. Before D-56 present_songs' row described only
// the receipt, so every real card call was "structured content does not match the
// tool's output schema" and the host drew nothing.
func TestUIOutputSchemasMatchResults(t *testing.T) {
	const (
		ref = "s_aaaaaaaaaaaa"
		pid = "pl-1"
		tid = "1786000000000001"
	)
	srv := schemaServer(t)
	srv.songRefs.Set(ref, testSong())
	args := schemaToolArgs(t, srv, ref, pid, tid)

	// The merge only works while the two faces stay disjoint: a model key the card
	// also used would be silently overwritten in structuredContent.
	res, terr := srv.toolReg.Invoke(withUIRequest(context.Background()), tools.Caller{Source: tools.SourceMCP}, "present_songs", args["present_songs"])
	if terr != nil {
		t.Fatalf("present_songs: %s (%s)", terr.Text(), terr.Code)
	}
	card, ok := res.(uiCard)
	if !ok {
		t.Fatalf("present_songs in a UI session = %T, want uiCard", res)
	}
	model, ok := card.Model.(map[string]any)
	if !ok {
		t.Fatalf("card model = %T", card.Model)
	}
	for k := range card.Data {
		if _, clash := model[k]; clash {
			t.Errorf("card key %q collides with the model's receipt", k)
		}
	}

	// Every tool this session sees, called for real; the schema is the one the host
	// will validate against (its own tools/list row, not outputSchemas' map).
	listed := mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	for _, raw := range listed {
		row := raw.(map[string]any)
		name, _ := row["name"].(string)
		if name != "present_songs" {
			continue
		}
		if props, _ := row["outputSchema"].(map[string]any)["properties"].(map[string]any); props["songs"] == nil {
			t.Fatalf("present_songs' UI outputSchema does not describe the card: %v", row["outputSchema"])
		}
	}
	for _, raw := range listed {
		row := raw.(map[string]any)
		name, _ := row["name"].(string)
		schema, _ := row["outputSchema"].(map[string]any)
		if schema == nil {
			t.Fatalf("%s: no outputSchema in a UI session's tools/list", name)
		}
		toolArgs, ok := args[name]
		if !ok || schemaErrorCases[name] {
			continue // app-only tools are not callable as mcp; error cases have their own shape
		}
		t.Run("ui/"+name, func(t *testing.T) {
			got := mcpToolCall(t, srv, true, name, toolArgs)
			if got["isError"] == true {
				t.Fatalf("call failed: %s", resultText(t, got))
			}
			sc, ok := got["structuredContent"].(map[string]any)
			if !ok {
				t.Fatalf("no structuredContent: %v", got)
			}
			checkAgainst(t, "", schema, sc)
		})
	}

	// Only present_songs forks; every other row (and every row of a session without the header)
	// keeps the hand-written model-only schema byte for byte.
	same := func(a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	for _, raw := range listed {
		row := raw.(map[string]any)
		name, _ := row["name"].(string)
		if name != "present_songs" && !same(row["outputSchema"], srv.outputs[name].Schema) {
			t.Errorf("%s: a UI session's outputSchema changed", name)
		}
	}
	for _, raw := range mcpRPCUI(t, srv, false, "tools/list", nil)["result"].(map[string]any)["tools"].([]any) {
		row := raw.(map[string]any)
		name, _ := row["name"].(string)
		if !same(row["outputSchema"], srv.outputs[name].Schema) {
			t.Errorf("%s: a non-UI session's outputSchema changed", name)
		}
	}
}

// schemaErrorCases are the example calls whose answer is the error shape
// (mcp_errors.go), not a structuredContent; the tool tests cover those.
var schemaErrorCases = map[string]bool{"retry_download": true, "read_session": true}

// schemaServer is what the schema tests run against: every tool callable ([mcp]
// fully on, its switches open), one plugin, and the window stubbed per op.
func schemaServer(t *testing.T) *Server {
	t.Helper()
	srv := schemaTestServer(t, schemaRegistry(t))
	installTestPlugin(t, srv)
	on := true
	cfg := srv.cfg.Get()
	cfg.MCP = config.MCP{Enabled: &on, AllowWrite: &on, AllowDownload: &on}
	if err := srv.cfg.Put(cfg); err != nil {
		t.Fatal(err)
	}

	// The window is not part of these tests: its answers are stubbed per op.
	answers := map[string]any{
		"playlist.create":  map[string]any{"id": "pl-1", "name": "测试歌单", "added": 1},
		"playlist.add":     map[string]any{"added": 1, "skipped": 0},
		"playlist.remove":  map[string]any{"removed": 1},
		"playlist.reorder": map[string]any{"count": 1, "note": "当前按添加顺序显示，切回默认顺序可见"},
		"playlist.rename":  map[string]any{"name": "新名字"},
		"playlist.delete":  map[string]any{"deleted": true},
		"player.play":      map[string]any{"mode": "now", "count": 1, "now_playing": map[string]any{"name": "晴天", "artist": "周杰伦", "platform": "netease", "note": "播放的是 netease 平台的试用版本"}},
		"player.control":   map[string]any{"state": "paused"},
		"player.state":     map[string]any{"song": seedSong(), "playing": true, "position_sec": 12, "queue": []any{seedSong()}, "queue_total": 1},
		"songs.present":    map[string]any{"presented": true, "shown": 1},
		"download.confirm": map[string]any{"confirmed": true},
		"plugin.install":   map[string]any{"confirmed": true},
		"plugin.uninstall": map[string]any{"confirmed": true},
	}
	srv.windowForTest = func(_ context.Context, op string, _ any) (json.RawMessage, error) {
		v, ok := answers[op]
		if !ok {
			return nil, fmt.Errorf("test window: no answer for %s", op)
		}
		if v == nil {
			return json.RawMessage("null"), nil
		}
		b, err := json.Marshal(v)
		return b, err
	}
	return srv
}

// schemaToolArgs is one example call per tool — the calls a model would make, with
// the examples' placeholder ids swapped for the ones the test made.
func schemaToolArgs(t *testing.T, srv *Server, ref, pid, tid string) map[string]map[string]any {
	t.Helper()
	const demoPluginID = "demo"
	args := map[string]map[string]any{
		"search_songs":         {"query": "晴天", "limit": 2},
		"find_songs":           {"queries": []any{"晴天 周杰伦"}},
		"list_platforms":       {},
		"list_toplists":        {},
		"get_toplist_songs":    {"id": "top"},
		"search_playlists":     {"query": "跑步"},
		"get_playlist_songs":   {"id": "pl"},
		"search_albums":        {"query": "叶惠美"},
		"get_album_songs":      {"id": "al"},
		"get_lyrics":           {"song_ref": ref},
		"list_my_playlists":    {},
		"get_my_playlist":      {"playlist_id": pid},
		"get_recent_plays":     {"limit": 5},
		"list_downloads":       {},
		"create_playlist":      {"name": "测试歌单", "song_refs": []any{ref}},
		"add_to_playlist":      {"playlist_id": pid, "song_refs": []any{ref}},
		"remove_from_playlist": {"playlist_id": pid, "song_refs": []any{ref}},
		"reorder_playlist":     {"playlist_id": pid, "song_refs": []any{ref}},
		"rename_playlist":      {"playlist_id": pid, "name": "新名字"},
		"delete_playlist":      {"playlist_id": pid},
		"play":                 {"song_refs": []any{ref}, "mode": "now"},
		"playback_control":     {"action": "pause"},
		"get_now_playing":      {},
		"download_songs":       {"song_refs": []any{ref}},
		"retry_download":       {"task_id": tid}, // no such task on purpose: see schemaErrorCases
		"list_plugins":         {},
		"inspect_plugin":       {"code": testPluginSource},
		"install_plugin":       {"code": testPluginSource},
		"set_plugin_enabled":   {"plugin_id": "demo", "enabled": true},
		"uninstall_plugin":     {"plugin_id": "demo"},
		"present_songs":        {"song_refs": []any{ref}, "actions": []any{map[string]any{"kind": "download"}}},
		"show_songs":           {"song_refs": []any{ref}},
		"list_sessions":        {"limit": 3},
		"read_session":         {"session_id": "sess-1"},
	}
	// The examples carry placeholder ids; swap in the ones this test made.
	swap := strings.NewReplacer("s_000000000000", ref, `"playlist_id":"x"`, `"playlist_id":"`+pid+`"`, `"session_id":"x"`, `"session_id":"sess-1"`, `"plugin_id":"x"`, `"plugin_id":"`+demoPluginID+`"`)
	for name, out := range srv.outputs {
		if out.Example == nil || args[name] != nil || schemaErrorCases[name] {
			continue
		}
		b, _ := json.Marshal(out.Example)
		var ex map[string]any
		if err := json.Unmarshal([]byte(swap.Replace(string(b))), &ex); err != nil {
			t.Fatalf("%s: example: %v", name, err)
		}
		args[name] = ex
	}
	return args
}

// checkAgainst compares a decoded JSON value with a schema: objects by key,
// arrays item by item, every scalar by its declared type, enums by value. at is
// a path for the message.
//
// What "conforms" means here:
//   - every key the result has is described (unless the schema allows extras);
//   - a "required" object has all its keys, except the few whose description
//     says they come only sometimes ("只在…", "才有", "省略");
//   - types and enum values match everywhere.
//
// Objects whose optional keys legitimately come and go (a song: empty album,
// playable true; a playlist row: *_by, *_title) are checked by type only.
func checkAgainst(t *testing.T, at string, schema map[string]any, val any) {
	t.Helper()
	if at == "" {
		at = "$"
	}
	if val == nil {
		return // a tool may answer "nothing" (a null result)
	}
	switch schema["type"] {
	case "object":
		obj, ok := val.(map[string]any)
		if !ok {
			t.Errorf("%s: want object, got %T", at, val)
			return
		}
		props, _ := schema["properties"].(map[string]any)
		allowExtra, _ := schema["additionalProperties"].(bool)
		for _, k := range sortedKeys(obj) {
			prop, ok := props[k].(map[string]any)
			if !ok {
				if !allowExtra {
					t.Errorf("%s: key %q is not in the outputSchema", at, k)
				}
				continue
			}
			checkAgainst(t, at+"."+k, prop, obj[k])
		}
		for _, k := range requiredList(schema) {
			if _, ok := obj[k]; ok {
				continue
			}
			if p, isProp := props[k].(map[string]any); isProp && !optionalHere(p) {
				t.Errorf("%s: required key %q missing", at, k)
			}
		}
	case "array":
		list, ok := val.([]any)
		if !ok {
			t.Errorf("%s: want array, got %T", at, val)
			return
		}
		items, _ := schema["items"].(map[string]any)
		for i, item := range list {
			checkAgainst(t, fmt.Sprintf("%s[%d]", at, i), items, item)
		}
	case "string", "integer", "number", "boolean":
		if !jsonTypeOK(schema["type"].(string), val) {
			t.Errorf("%s: want %s, got %T (%v)", at, schema["type"], val, val)
			return
		}
		enum, _ := schema["enum"].([]string)
		if len(enum) == 0 {
			return
		}
		s, _ := val.(string)
		for _, e := range enum {
			if e == s {
				return
			}
		}
		t.Errorf("%s: %q is not one of %v", at, s, enum)
	}
}

// optionalWord marks a property that only comes sometimes; every schema in
// mcp_output.go says so in the property's own description.
const optionalWord = "省略"

// optionalHere: the property's description says it comes only sometimes.
func optionalHere(raw any) bool {
	p, _ := raw.(map[string]any)
	return strings.Contains(fmt.Sprint(p["description"]), optionalWord)
}

// dropsOptionalKeys: the object has properties that come and go.
func dropsOptionalKeys(schema map[string]any) bool {
	props, _ := schema["properties"].(map[string]any)
	for _, raw := range props {
		if optionalHere(raw) {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func jsonTypeOK(typ string, val any) bool {
	switch typ {
	case "string":
		_, ok := val.(string)
		return ok
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "integer":
		n, ok := val.(float64)
		return ok && n == float64(int64(n))
	case "number":
		_, ok := val.(float64)
		return ok
	}
	return true
}

func requiredList(schema map[string]any) []string {
	switch v := schema["required"].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// schemaTestServer is a server with a database, plugins and a seeded playlist.
func schemaTestServer(t *testing.T, reg *provider.Registry) *Server {
	t.Helper()
	dir := t.TempDir()
	srv, err := New(Options{Token: "t", Config: newTestConfig(t, dir), DataDir: filepath.Join(dir, "data"), Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	// A playlist of ours, so get_my_playlist has something real to read.
	song, _ := json.Marshal(testSong())
	if _, err := srv.db.CreatePlaylist(store.NewPlaylist{ID: "pl-1", Name: "跑步", Index: -1, Songs: []json.RawMessage{song}}, store.ActorUser); err != nil {
		t.Fatal(err)
	}
	return srv
}

// testSong is the song the fake platform returns and the one song_ref points at.
func testSong() util.Song {
	return util.Song{Song: model.Song{ID: "1", Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269, Source: "netease"}, Playable: true}
}

func seedSong() map[string]any {
	return map[string]any{"id": "1", "name": "晴天", "artist": "周杰伦", "source": "netease", "platform": "netease", "playable": true}
}

// schemaRegistry is a fake platform with every capability, so every read tool
// has real data to shape.
func schemaRegistry(t *testing.T) *provider.Registry {
	t.Helper()
	songs := []model.Song{
		{ID: "1", Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269},
		{ID: "2", Name: "晴天（Live）", Artist: "周杰伦", Duration: 250},
	}
	f := &schemaFake{Fake: &provider.Fake{IDVal: "netease", NameVal: "网易云", CapsVal: provider.Caps{Search: true, Toplist: true, Lyrics: true, URL: true, Playlist: true, PlaylistSearch: true, Album: true}}, songs: songs}
	return provider.NewRegistry(f)
}

// schemaFake is provider.Fake plus the playlist / album endpoints, which the
// shared Fake leaves unimplemented (the concrete type is sealed to Package).
type schemaFake struct {
	*provider.Fake
	songs []model.Song
}

func (f *schemaFake) Search(context.Context, string, int, int) ([]model.Song, bool, error) {
	return f.songs, false, nil
}
func (f *schemaFake) Toplists() ([]model.TopList, error) {
	return []model.TopList{{ID: "top", Name: "热歌榜", TrackCount: 2, UpdateFrequency: "每天"}}, nil
}
func (f *schemaFake) ToplistSongs(string) ([]model.Song, error)           { return f.songs, nil }
func (f *schemaFake) PlaylistSongs(string) ([]model.Song, error)          { return f.songs, nil }
func (f *schemaFake) AlbumSongs(string) ([]model.Song, error)             { return f.songs, nil }
func (f *schemaFake) SearchPlaylists(string) ([]provider.Playlist, error) { return f.lists(), nil }
func (f *schemaFake) SearchAlbums(string) ([]provider.Playlist, error)    { return f.lists(), nil }
func (f *schemaFake) Lyrics(*model.Song) (string, error)                  { return "[00:01.00]故事的小黄花", nil }
func (f *schemaFake) lists() []provider.Playlist {
	return []provider.Playlist{{ID: "pl", Name: "跑步歌单", Creator: "小明", Count: 2, Platform: "netease"}}
}

const testPluginSource = `// ==OpenTonePlugin==
// @id demo
// @name 示例
// @version 1.0.0
// @api 1
// @hosts a.example
// ==/OpenTonePlugin==
module.exports = {
	settings: [{ key: "cookie", label: "Cookie", type: "password" }],
	async search(q) { return []; }
};`

// installTestPlugin puts one plugin in the manager so list_plugins / inspect /
// set_enabled / uninstall have something to report.
func installTestPlugin(t *testing.T, srv *Server) {
	t.Helper()
	pv, err := srv.plugins.Inspect(context.Background(), plugin.InspectInput{Text: testPluginSource, Origin: plugin.OriginText})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.plugins.Install(pv.StageID, store.ActorUser); err != nil {
		t.Fatal(err)
	}
}
