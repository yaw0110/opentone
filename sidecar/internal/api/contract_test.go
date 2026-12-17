package api_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

var updateGoldens = flag.Bool("update", false, "update contract golden files")

var (
	taskIDRe  = regexp.MustCompile(`^[0-9]{15,}$`)
	ruleIDRe  = regexp.MustCompile(`^[0-9a-f]{16}$`)
	absPathRe = regexp.MustCompile(`(?i)^(?:/[A-Za-z0-9._\- ]+)+$`)
)

var serviceIDRe = regexp.MustCompile(`^s[0-9a-f]{8}$`)

var stageIDRe = regexp.MustCompile(`^[0-9a-f]{24}$`) // plugin / setup stage ids (plugin.randomID, setup.randomID)

var scrubKeys = map[string]bool{
	"deviceId": true, "createdAt": true, "updatedAt": true, "matchedAt": true,
	"startedAt": true, "finishedAt": true, "iat": true, "playedAt": true,
	"ms": true, "downloadDir": true,
	"expiresAt": true, // staged checks: a time ten minutes from now
}

type contractCase struct {
	name    string
	method  string
	path    string
	body    any
	token   string // "" = none; "token" = use server token; ignored if noToken
	origin  string
	headers map[string]string
	noToken bool
}

func TestContractSnapshots(t *testing.T) {
	// The one-click install cases write into client configs; keep every lookup
	// (HOME, USERPROFILE, APPDATA, XDG_CONFIG_HOME) inside the temp dir.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	audioURL := "http://127.0.0.1:9/nope.mp3" // url handler returns this string only
	qq := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		CapsVal: provider.Caps{
			Search: true, Toplist: true, Lyrics: true, URL: true, Download: true,
			Playlist: true, PlaylistSearch: true, PlaylistCategory: true, Album: true,
		},
		SearchFn: func(keyword string, page, pageSize int) ([]model.Song, bool, error) {
			if keyword == "clip" {
				return []model.Song{
					{ID: "short", Name: "晴天", Artist: "周杰伦", Source: "qq", Duration: 30},
					{ID: "full", Name: "晴天", Artist: "周杰伦", Source: "qq", Duration: 269},
				}, false, nil
			}
			return []model.Song{{
				ID: "1", Name: "Hello", Artist: "World", Source: "qq",
			}}, false, nil
		},
		ToplistsFn: func() ([]model.TopList, error) {
			return []model.TopList{{ID: "top1", Name: "Hot", Source: "qq"}}, nil
		},
		SongsFn: func(id string) ([]model.Song, error) {
			return []model.Song{{ID: "1", Name: "Hello", Artist: "World", Source: "qq"}}, nil
		},
		LyricsFn: func(song *model.Song) (string, error) {
			return "[00:00.00]hello", nil
		},
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: audioURL, Ext: "mp3"}, nil
		},
	}
	kugou := &provider.Fake{
		IDVal: "kugou", NameVal: "酷狗",
		CapsVal: provider.Caps{Search: true}, // toplist/playlist/album unsupported via caps
		SearchFn: func(keyword string, page, pageSize int) ([]model.Song, bool, error) {
			return nil, false, fmt.Errorf("boom")
		},
	}
	reg := provider.NewRegistry(qq, kugou)
	srv, token, data := newTestServer(t, reg)
	h := srv.Handler()
	song := map[string]any{"id": "1", "name": "Hello", "artist": "World", "source": "qq"}

	cases := []contractCase{
		{name: "platforms", method: "GET", path: "/api/platforms"},
		{name: "plugins_list_empty", method: "GET", path: "/api/plugins"},
		{name: "plugins_inspect_invalid", method: "POST", path: "/api/plugins/inspect", body: map[string]any{"text": "module.exports = {}"}},
		{name: "plugins_install_unknown_stage", method: "POST", path: "/api/plugins", body: map[string]any{"stageId": "nope"}},
		{name: "plugins_put_unknown", method: "PUT", path: "/api/plugins/nope", body: map[string]any{"enabled": true}},
		{name: "search", method: "GET", path: "/api/search?q=test&platforms=qq,kugou&limit=5"},
		{name: "search_rule_hits", method: "GET", path: "/api/search?q=clip&platforms=qq&limit=5"},
		{name: "search_missing_q", method: "GET", path: "/api/search"},
		{name: "rank_weights", method: "GET", path: "/api/rank/weights"},
		{name: "match", method: "POST", path: "/api/match", body: map[string]any{"song": song}},
		{name: "toplists", method: "GET", path: "/api/toplists?platform=qq"},
		{name: "toplists_kugou_caps", method: "GET", path: "/api/toplists?platform=kugou"},
		{name: "toplists_missing_platform", method: "GET", path: "/api/toplists"},
		{name: "toplists_songs", method: "GET", path: "/api/toplists/songs?platform=qq&id=top1"},
		{name: "toplists_songs_missing", method: "GET", path: "/api/toplists/songs?platform=qq"},
		{name: "playlists_search", method: "GET", path: "/api/playlists/search?platform=qq&q=test"},
		{name: "playlists_search_missing_q", method: "GET", path: "/api/playlists/search?platform=qq"},
		{name: "playlists_recommend", method: "GET", path: "/api/playlists/recommend?platform=qq"},
		{name: "playlists_recommend_kugou", method: "GET", path: "/api/playlists/recommend?platform=kugou"},
		{name: "playlists_categories", method: "GET", path: "/api/playlists/categories?platform=qq"},
		{name: "playlists_category", method: "GET", path: "/api/playlists/category?platform=qq&id=cat1"},
		{name: "playlists_category_missing_id", method: "GET", path: "/api/playlists/category?platform=qq"},
		{name: "playlists_songs", method: "GET", path: "/api/playlists/songs?platform=qq&id=pl1"},
		{name: "playlists_songs_missing_id", method: "GET", path: "/api/playlists/songs?platform=qq"},
		{name: "albums_search", method: "GET", path: "/api/albums/search?platform=qq&q=test"},
		{name: "albums_search_missing_q", method: "GET", path: "/api/albums/search?platform=qq"},
		{name: "albums_songs", method: "GET", path: "/api/albums/songs?platform=qq&id=alb1"},
		{name: "albums_songs_missing_id", method: "GET", path: "/api/albums/songs?platform=qq"},
		{name: "lyrics", method: "POST", path: "/api/lyrics", body: map[string]any{"song": song}},
		{name: "url", method: "POST", path: "/api/url", body: map[string]any{"song": song}},
		{name: "cover_bad_u", method: "GET", path: "/api/cover?u=not-a-url"},
		{name: "downloads_get", method: "GET", path: "/api/downloads"},
		{name: "downloads_post", method: "POST", path: "/api/downloads", body: map[string]any{"song": song}},
		{name: "downloads_retry_unknown", method: "POST", path: "/api/downloads/no-such-id/retry"},
		{name: "downloads_notified_unknown", method: "POST", path: "/api/downloads/no-such-id/notified", body: map[string]any{"status": "done"}},
		{name: "downloads_delete_unknown", method: "DELETE", path: "/api/downloads/no-such-id"},
		{name: "exports_get", method: "GET", path: "/api/exports"},
		{name: "config_get", method: "GET", path: "/api/config"},
		{name: "config_put", method: "PUT", path: "/api/config", body: map[string]any{
			"downloadDir": filepath.Join(data, "Music"), "downloadFormat": "original",
		}},
		{name: "config_get_after_put", method: "GET", path: "/api/config"},
		{name: "library_get", method: "GET", path: "/api/library"},
		// H1b: playlists are written one operation at a time; the whole-list PUT is gone.
		{name: "library_put_gone", method: "PUT", path: "/api/library", body: []map[string]any{}},
		{name: "library_playlist_create", method: "POST", path: "/api/library/playlists", body: map[string]any{
			"id": "default", "name": "我的歌单", "createdAt": 0, "songs": []any{song},
		}},
		{name: "library_playlist_create_dup", method: "POST", path: "/api/library/playlists", body: map[string]any{
			"id": "default", "name": "我的歌单",
		}},
		{name: "library_playlist_create_noname", method: "POST", path: "/api/library/playlists", body: map[string]any{
			"id": "u1", "name": "  ",
		}},
		{name: "library_playlist_create_second", method: "POST", path: "/api/library/playlists", body: map[string]any{
			"id": "u1", "name": "跑步", "createdAt": 1700000000000, "sort": "name",
		}},
		{name: "library_playlist_songs_add", method: "POST", path: "/api/library/playlists/u1/songs", body: map[string]any{
			"songs": []any{song, song},
		}},
		{name: "library_playlist_songs_add_missing", method: "POST", path: "/api/library/playlists/nope/songs", body: map[string]any{
			"songs": []any{song},
		}},
		{name: "library_playlist_order", method: "PUT", path: "/api/library/playlists/u1/order", body: map[string]any{"keys": []string{"qq:1"}}},
		{name: "library_playlist_update", method: "PUT", path: "/api/library/playlists/u1", body: map[string]any{"name": "夜跑", "sort": "artist"}},
		{name: "library_get_after_ops", method: "GET", path: "/api/library"},
		{name: "library_playlist_songs_remove", method: "POST", path: "/api/library/playlists/u1/songs/remove", body: map[string]any{"keys": []string{"qq:1", "qq:404"}}},
		{name: "library_playlist_delete_default", method: "DELETE", path: "/api/library/playlists/default"},
		{name: "library_playlist_delete", method: "DELETE", path: "/api/library/playlists/u1"},
		{name: "library_playlist_delete_again", method: "DELETE", path: "/api/library/playlists/u1"},
		{name: "library_get_after_delete", method: "GET", path: "/api/library"},
		{name: "history_get_empty", method: "GET", path: "/api/history"},
		{name: "history_post", method: "POST", path: "/api/history", body: map[string]any{"song": song}},
		{name: "history_get_after_post", method: "GET", path: "/api/history"},
		{name: "history_delete", method: "DELETE", path: "/api/history"},
		{name: "state_get_missing", method: "GET", path: "/api/state/player"},
		{name: "state_put", method: "PUT", path: "/api/state/player", body: map[string]any{"volume": 0.5}},
		{name: "state_get_after_put", method: "GET", path: "/api/state/player"},
		{name: "state_bad_key", method: "GET", path: "/api/state/Bad.Key"},
		{name: "source_maps_get", method: "GET", path: "/api/source-maps"},
		{name: "source_maps_pending_post", method: "POST", path: "/api/source-maps/pending", body: map[string]any{"songs": []any{song}}},
		{name: "source_maps_put", method: "PUT", path: "/api/source-maps", body: map[string]any{
			"from": song, "to": map[string]any{"id": "9", "source": "kuwo", "name": "Hello"},
		}},
		{name: "source_maps_get_after_put", method: "GET", path: "/api/source-maps"},
		{name: "source_maps_delete", method: "DELETE", path: "/api/source-maps?key=qq:1"},
		{name: "source_maps_pending_post_again", method: "POST", path: "/api/source-maps/pending", body: map[string]any{"songs": []any{song}}},
		{name: "source_maps_pending_delete", method: "DELETE", path: "/api/source-maps/pending?key=qq:1"},
		{name: "substitute", method: "POST", path: "/api/substitute", body: map[string]any{"song": song}},
		{name: "source_maps_trials", method: "GET", path: "/api/source-maps/trials"},
		{name: "source_maps_search", method: "GET", path: "/api/source-maps/search?q=hello"},
		{name: "source_maps_search_miss", method: "GET", path: "/api/source-maps/search?q=zzznone"},
		{name: "rules_get", method: "GET", path: "/api/rules"},
		{name: "rules_post", method: "POST", path: "/api/rules", body: map[string]any{
			"name": "不要 DJ", "enabled": true, "match": "any", "action": "hide",
			"conditions": []map[string]any{{"field": "title", "op": "contains", "value": "DJ"}},
		}},
		{name: "rules_put", method: "PUT", path: "/api/rules/preset-short", body: map[string]any{
			"name": "时长少于 60 秒的片段", "enabled": false, "match": "all", "action": "demote",
			"conditions": []map[string]any{{"field": "duration", "op": "lt", "value": 60}},
		}},
		{name: "rules_delete", method: "DELETE", path: "/api/rules/preset-short"},
		{name: "rules_bad_regex", method: "POST", path: "/api/rules", body: map[string]any{
			"name": "坏正则", "enabled": true, "match": "all", "action": "hide",
			"conditions": []map[string]any{{"field": "title", "op": "regex", "value": "("}},
		}},
		{name: "blacklist_get", method: "GET", path: "/api/blacklist"},
		{name: "blacklist_keyword_post", method: "POST", path: "/api/blacklist/keywords", body: map[string]any{"keyword": " 伴奏 "}},
		{name: "blacklist_keyword_dup", method: "POST", path: "/api/blacklist/keywords", body: map[string]any{"keyword": "伴奏"}},
		{name: "blacklist_song_post", method: "POST", path: "/api/blacklist/songs", body: map[string]any{"song": song}},
		{name: "blacklist_get_after", method: "GET", path: "/api/blacklist"},
		{name: "blacklist_keyword_delete", method: "DELETE", path: "/api/blacklist/keywords?k=" + url.QueryEscape("伴奏")},
		{name: "blacklist_song_delete", method: "DELETE", path: "/api/blacklist/songs?key=qq:1"},
		{name: "blacklist_keyword_empty", method: "POST", path: "/api/blacklist/keywords", body: map[string]any{"keyword": " "}},
		{name: "downloads_post_unplayable", method: "POST", path: "/api/downloads", body: map[string]any{
			"song": map[string]any{"id": "locked", "name": "Locked", "artist": "World", "source": "qq", "playable": false},
		}},
		{name: "unauthorized", method: "GET", path: "/api/platforms", noToken: true},
		{name: "options_cors", method: "OPTIONS", path: "/api/platforms", origin: "http://localhost:1420", noToken: true},
		// Tool registry over HTTP. [mcp] is off on this server, so cli/mcp see nothing.
		{name: "tools_list_app", method: "GET", path: "/api/tools?source=app"},
		{name: "tools_list_cli_mcp_off", method: "GET", path: "/api/tools?source=cli"},
		{name: "tools_list_missing_source", method: "GET", path: "/api/tools"},
		{name: "tools_list_origin_cli", method: "GET", path: "/api/tools?source=cli", origin: "http://localhost:1420"},
		{name: "tools_call_app", method: "POST", path: "/api/tools/call", origin: "http://localhost:1420",
			body: map[string]any{"name": "list_platforms", "source": "app", "arguments": map[string]any{}}},
		{name: "tools_call_bad_args", method: "POST", path: "/api/tools/call",
			body: map[string]any{"name": "search_songs", "source": "app", "arguments": map[string]any{"query": "晴天", "limit": "ten"}}},
		{name: "tools_call_unknown", method: "POST", path: "/api/tools/call",
			body: map[string]any{"name": "nope", "source": "app"}},
		{name: "tools_call_ref_expired", method: "POST", path: "/api/tools/call",
			body: map[string]any{"name": "get_lyrics", "source": "app", "arguments": map[string]any{"song_ref": "s_zzzzzzzzzzzz"}}},
		{name: "tools_call_cli_mcp_off", method: "POST", path: "/api/tools/call",
			body: map[string]any{"name": "list_platforms", "source": "cli"}},
		{name: "tools_call_origin_mcp", method: "POST", path: "/api/tools/call", origin: "http://localhost:1420",
			body: map[string]any{"name": "list_platforms", "source": "mcp"}},
		// In-app agent (B1). New cases only; everything above is unchanged.
		{name: "tools_songs", method: "POST", path: "/api/tools/songs", body: map[string]any{"song_refs": []string{"s_zzzzzzzzzzzz"}}},
		{name: "agent_config_get", method: "GET", path: "/api/agent/config"},
		{name: "agent_config_put", method: "PUT", path: "/api/agent/config", body: map[string]any{
			"baseURL": "https://api.example.com/v1", "apiKey": "sk-contract", "model": "m1", "approval": "auto",
		}},
		{name: "agent_config_bad_approval", method: "PUT", path: "/api/agent/config", body: map[string]any{"approval": "yolo"}},
		{name: "agent_sessions_empty", method: "GET", path: "/api/agent/sessions"},
		{name: "agent_sessions_create", method: "POST", path: "/api/agent/sessions", body: map[string]any{"title": "测试"}},
		{name: "agent_sessions_list", method: "GET", path: "/api/agent/sessions"},
		{name: "agent_session_missing", method: "GET", path: "/api/agent/sessions/nope"},
		{name: "agent_send_missing", method: "POST", path: "/api/agent/sessions/nope/messages", body: map[string]any{"text": "hi"}},
		{name: "agent_session_export_missing", method: "GET", path: "/api/agent/sessions/nope/export"},
		{name: "agent_cancel_idle", method: "POST", path: "/api/agent/sessions/nope/cancel"},
		// H1c: withdrawing queued input needs a running turn (the 202 queued answer needs one too and is covered in h1c_test.go).
		{name: "agent_pending_idle", method: "DELETE", path: "/api/agent/sessions/nope/pending"},
		// H1d: what the user did in the interface goes into the conversation as a hidden note.
		{name: "agent_note_missing", method: "POST", path: "/api/agent/sessions/nope/notes", body: map[string]any{"kind": "undo", "text": "用户撤销了：向《夜跑》加入 3 首"}},
		{name: "agent_note_bad_kind", method: "POST", path: "/api/agent/sessions/nope/notes", body: map[string]any{"kind": "chat", "text": "hi"}},
		{name: "agent_approval_bad", method: "POST", path: "/api/agent/sessions/nope/approvals/c1", body: map[string]any{}},
		// WorkBuddy one-click setup (A1/A2): writes under HOME (temp dir here).
		{name: "mcp_install_workbuddy", method: "POST", path: "/api/mcp/install", body: map[string]any{"client": "workbuddy"}},
		{name: "mcp_install_workbuddy_again", method: "POST", path: "/api/mcp/install", body: map[string]any{"client": "workbuddy"}},
		// O1e: the other two one-click clients, and the list they come from (all under the temp HOME).
		// These come right after the WorkBuddy cases, which do not touch [mcp]; the external-credential
		// cases below need the master switch off, so nothing here may turn it on.
		{name: "mcp_clients_none", method: "GET", path: "/api/mcp/clients"},
		{name: "mcp_install_claude_desktop", method: "POST", path: "/api/mcp/install", body: map[string]any{"client": "claude-desktop"}},
		{name: "mcp_install_cursor_open_master", method: "POST", path: "/api/mcp/install",
			body: map[string]any{"client": "cursor", "openMaster": true}},
		{name: "mcp_clients_after", method: "GET", path: "/api/mcp/clients"},
		{name: "mcp_config_master_on", method: "GET", path: "/api/config"},
		// Switch back off so the cases below see a fresh server's [mcp].
		{name: "mcp_master_off", method: "PUT", path: "/api/config", body: map[string]any{"mcp": map[string]any{"enabled": false, "allowWrite": true, "allowDownload": false}}},
		{name: "mcp_install_bad_client", method: "POST", path: "/api/mcp/install", body: map[string]any{"client": "vscode"}},
		// R1 S1: the external agent credential (mcp-runtime.json) is only good for
		// /mcp and /api/tools*, and only while [mcp] is on (off on this server).
		{name: "agent_cred_business_route", method: "GET", path: "/api/platforms", token: "agent"},
		{name: "agent_cred_note_route", method: "POST", path: "/api/agent/sessions/nope/notes", token: "agent",
			body: map[string]any{"kind": "undo", "text": "用户撤销了：向《夜跑》加入 3 首"}},
		{name: "agent_cred_tools_mcp_off", method: "POST", path: "/api/tools/call", token: "agent",
			body: map[string]any{"name": "list_platforms", "source": "cli"}},
		// O1a: one import in two steps. The confirmation itself needs a real plugin check and key
		// values, so the contract covers the shapes and the refusals; setup_test.go covers the rest.
		{name: "setup_inspect_model", method: "POST", path: "/api/setup/inspect",
			body: map[string]any{"text": "DEEPSEEK_API_KEY=sk-contract\n", "filename": ".env"}},
		{name: "setup_inspect_junk", method: "POST", path: "/api/setup/inspect", body: map[string]any{"text": "今天天气不错。"}},
		{name: "setup_inspect_missing_input", method: "POST", path: "/api/setup/inspect", body: map[string]any{}},
		{name: "setup_apply_unknown_stage", method: "POST", path: "/api/setup/apply", body: map[string]any{"stageId": "nope"}},
		{name: "setup_apply_missing_stage", method: "POST", path: "/api/setup/apply", body: map[string]any{}},
		{name: "setup_agent_cred", method: "POST", path: "/api/setup/inspect", token: "agent", body: map[string]any{"text": "DEEPSEEK_API_KEY=sk-x"}},
		// O1b: the confirmation's model-name picker. Its refusals are the shapes; the listing itself needs
		// a service that answers (agent_models_test.go).
		{name: "agent_models_nothing", method: "POST", path: "/api/agent/models", body: map[string]any{}},
		{name: "agent_models_http", method: "POST", path: "/api/agent/models", body: map[string]any{"baseURL": "http://example.com/v1", "apiKey": "sk-contract"}},
		{name: "agent_models_no_service", method: "POST", path: "/api/agent/models", body: map[string]any{"serviceId": "nope"}},
		{name: "agent_models_agent_cred", method: "POST", path: "/api/agent/models", token: "agent", body: map[string]any{"baseURL": "https://api.deepseek.com"}},
		// O1c: the model form's catalogue. The cards carry no models (that is GET /{id}); detect is left
		// out here because nothing runs on 11434/1234 on the test machine, and a developer's Ollama is
		// not the test's to ask (discover's own tests cover it).
		{name: "agent_presets", method: "GET", path: "/api/agent/presets"},
		{name: "agent_preset", method: "GET", path: "/api/agent/presets/deepseek"},
		{name: "agent_preset_missing", method: "GET", path: "/api/agent/presets/nope"},
	}

	for _, tc := range cases {
		tc := tc
		if tc.token == "" && !tc.noToken {
			tc.token = token
		}
		if tc.token == "agent" {
			tc.token = srv.AgentToken()
		}
		rr := doContractReq(t, h, tc)
		got := formatContract(tc, rr, data)
		path := filepath.Join("testdata", "contract", tc.name+".golden")
		if *updateGoldens {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: read golden: %v (run with -update)", tc.name, err)
		}
		if string(want) != got {
			t.Fatalf("%s mismatch:\n--- got ---\n%s\n--- want ---\n%s", tc.name, got, want)
		}
	}
}

func doContractReq(t *testing.T, h http.Handler, tc contractCase) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if tc.body != nil {
		raw, _ := json.Marshal(tc.body)
		req = httptest.NewRequest(tc.method, tc.path, bytes.NewReader(raw))
	} else {
		req = httptest.NewRequest(tc.method, tc.path, nil)
	}
	if tc.token != "" && !tc.noToken {
		req.Header.Set("X-Token", tc.token)
	}
	if tc.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tc.origin != "" {
		req.Header.Set("Origin", tc.origin)
	}
	for k, v := range tc.headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func formatContract(tc contractCase, rr *httptest.ResponseRecorder, tmpRoot string) string {
	var reqBody string
	if tc.body != nil {
		b, _ := json.Marshal(tc.body)
		reqBody = string(normalizeJSON(b, tmpRoot))
	}
	ct := rr.Header().Get("Content-Type")
	body := rr.Body.Bytes()
	var bodyOut string
	if looksJSON(ct, body) {
		bodyOut = string(normalizeJSON(body, tmpRoot))
	} else {
		bodyOut = string(body)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", tc.method, tc.path)
	if reqBody != "" {
		fmt.Fprintf(&b, "request-body:\n%s\n", reqBody)
	}
	fmt.Fprintf(&b, "---\nstatus: %d\ncontent-type: %s\n", rr.Code, ct)
	if tc.method == http.MethodOptions {
		for _, hname := range []string{
			"Access-Control-Allow-Origin",
			"Access-Control-Allow-Credentials",
			"Access-Control-Allow-Headers",
			"Access-Control-Allow-Methods",
			"Access-Control-Expose-Headers",
		} {
			fmt.Fprintf(&b, "%s: %s\n", hname, rr.Header().Get(hname))
		}
	}
	fmt.Fprintf(&b, "---\n%s", bodyOut)
	if !strings.HasSuffix(bodyOut, "\n") && bodyOut != "" {
		b.WriteByte('\n')
	}
	return b.String()
}

func looksJSON(ct string, body []byte) bool {
	if strings.Contains(ct, "json") {
		return true
	}
	s := bytes.TrimSpace(body)
	return len(s) > 0 && (s[0] == '{' || s[0] == '[')
}

func normalizeJSON(raw []byte, tmpRoot string) []byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return raw
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	v = scrubJSON(v, tmpRoot)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return raw
	}
	return buf.Bytes()
}

func scrubJSON(v any, tmpRoot string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if scrubKeys[k] {
				out[k] = "<" + k + ">"
				continue
			}
			if k == "id" || k == "active" || k == "stageId" { // saved services and staged checks get random ids
				if s, ok := val.(string); ok && (taskIDRe.MatchString(s) || ruleIDRe.MatchString(s) || serviceIDRe.MatchString(s) || stageIDRe.MatchString(s)) {
					out[k] = "<id>"
					continue
				}
			}
			out[k] = scrubJSON(val, tmpRoot)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = scrubJSON(x[i], tmpRoot)
		}
		return out
	case string:
		if tmpRoot != "" && strings.Contains(x, tmpRoot) {
			return strings.ReplaceAll(x, tmpRoot, "<tmpdir>")
		}
		if filepath.IsAbs(x) && absPathRe.MatchString(x) {
			return "<path>"
		}
		return x
	default:
		return v
	}
}
