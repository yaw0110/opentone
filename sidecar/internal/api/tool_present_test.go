package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// B1: present_songs is for outside callers only (mcp / cli). The in-app conversation keeps
// show_songs; list_sessions and read_session stay app-only.
func TestPresentSongsVisibility(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	has := func(names []string, name string) bool {
		return strings.Contains(","+strings.Join(names, ",")+",", ","+name+",")
	}
	app := listNames(t, srv, "app", "")
	if !has(app, "show_songs") || has(app, "present_songs") || !has(app, "list_sessions") || !has(app, "read_session") {
		t.Fatalf("app list %v", app)
	}
	for _, src := range []string{"mcp", "cli"} {
		names := listNames(t, srv, src, "")
		if !has(names, "present_songs") || has(names, "show_songs") || has(names, "list_sessions") || has(names, "read_session") || len(names) != 31 {
			t.Fatalf("%s sees %d %v", src, len(names), names)
		}
	}
	mcpNames := s2(srv.mcpToolList(false))
	if !has(mcpNames, "present_songs") || has(mcpNames, "show_songs") {
		t.Fatalf("tools/list %v", mcpNames)
	}
	if _, ok := srv.toolReg.LookupFor(tools.SourceMCP, "present_songs"); !ok {
		t.Fatal("LookupFor mcp")
	}
	if _, ok := srv.toolReg.LookupFor(tools.SourceCLI, "present_songs"); !ok {
		t.Fatal("LookupFor cli")
	}
	if _, ok := srv.toolReg.LookupFor(tools.SourceApp, "present_songs"); ok {
		t.Fatal("LookupFor app")
	}
	if _, ok := srv.toolReg.LookupFor(tools.SourceMCP, "show_songs"); ok {
		t.Fatal("LookupFor mcp show_songs")
	}
}

func TestPresentSongsArgs(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	mcp := tools.Caller{Source: tools.SourceMCP}
	ref := seedRef(srv, "q1", true)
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
		{"too many", map[string]any{"song_refs": many}, tools.CodeTooMany},
		{"expired", map[string]any{"song_refs": []any{ref, "s_aaaaaaaaaaaa"}}, tools.CodeRefExpired},
		{"unknown action", map[string]any{"song_refs": []any{ref}, "actions": []any{map[string]any{"kind": "rm_rf"}}}, tools.CodeInvalidArgs},
		{"action missing playlist", map[string]any{"song_refs": []any{ref}, "actions": []any{map[string]any{"kind": "add_to_playlist", "playlistId": "pl_nope"}}}, tools.CodeNotFound},
	} {
		if _, terr := srv.toolReg.Invoke(context.Background(), mcp, "present_songs", tc.args); terr == nil || terr.Code != tc.code {
			t.Fatalf("%s: %v", tc.name, terr)
		}
	}
}

func TestPresentSongsOffline(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "q1", true)
	_, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
		"song_refs": []any{ref}, "title": "夜跑",
	})
	if terr == nil || terr.Code != tools.CodeUIOffline || terr.Text() != agentUIOffline {
		t.Fatalf("offline %+v", terr)
	}
}

type presentResult struct {
	res  any
	terr *tools.ToolError
}

func runPresent(t *testing.T, srv *Server, caller tools.Caller, ctx context.Context, args map[string]any) presentResult {
	t.Helper()
	out := make(chan presentResult, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(ctx, caller, "present_songs", args)
		out <- presentResult{res, terr}
	}()
	return <-out
}

func TestPresentSongsDispatchAndAttribution(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	srv.rememberClient("WorkBuddy", "5.12.3")
	ref := seedRef(srv, "q1", true)
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)

	resCh := make(chan presentResult, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
			"song_refs": []any{ref}, "title": "  夜跑  ", "note": "适合跑步",
			"actions": []any{map[string]any{"kind": "download"}, map[string]any{"kind": "play"}},
		})
		resCh <- presentResult{res, terr}
	}()
	ev := nextCommand(sub.C)
	var cmd struct {
		ID      string         `json:"id"`
		Op      string         `json:"op"`
		Args    map[string]any `json:"args"`
		Source  string         `json:"source"`
		By      string         `json:"by"`
		Session any            `json:"session"`
	}
	if err := json.Unmarshal(ev.Data, &cmd); err != nil || cmd.ID == "" {
		t.Fatalf("cmd %s", ev.Data)
	}
	if cmd.Op != "songs.present" || cmd.Source != "mcp" || cmd.By != "mcp:WorkBuddy" || cmd.Session != nil {
		t.Fatalf("cmd %s", ev.Data)
	}
	if cmd.Args["title"] != "夜跑" || cmd.Args["note"] != "适合跑步" {
		t.Fatalf("args %s", ev.Data)
	}
	songs, _ := cmd.Args["songs"].([]any)
	if len(songs) != 1 {
		t.Fatalf("songs %s", ev.Data)
	}
	if song, _ := songs[0].(map[string]any); song["id"] != "q1" || song["source"] != "qq" || song["name"] == "" {
		t.Fatalf("song %s", ev.Data)
	}
	if _, ok := cmd.Args["song_refs"]; ok {
		t.Fatalf("refs leaked into the window payload: %s", ev.Data)
	}
	if acts, _ := cmd.Args["actions"].([]any); len(acts) != 2 {
		t.Fatalf("actions %s", ev.Data)
	}
	srv.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{"presented":true}`)})
	out := <-resCh
	if out.terr != nil {
		t.Fatal(out.terr)
	}
	model := out.res.(map[string]any)
	if model["shown"] != 1 || model["suggested_actions"] != 2 || !strings.Contains(model["message"].(string), "已在 OpenTone 窗口向用户展示「夜跑」1 首") ||
		!strings.Contains(model["message"].(string), "用户点击前不会执行") {
		t.Fatalf("model %v", model)
	}

	// cli: credited to cli, never a session.
	go func() {
		res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceCLI}, "present_songs", map[string]any{
			"song_refs": []any{ref},
		})
		resCh <- presentResult{res, terr}
	}()
	ev = nextCommand(sub.C)
	cmd = struct {
		ID      string         `json:"id"`
		Op      string         `json:"op"`
		Args    map[string]any `json:"args"`
		Source  string         `json:"source"`
		By      string         `json:"by"`
		Session any            `json:"session"`
	}{}
	if err := json.Unmarshal(ev.Data, &cmd); err != nil || cmd.By != "cli" || cmd.Source != "cli" || cmd.Session != nil {
		t.Fatalf("cli cmd %s", ev.Data)
	}
	srv.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{}`)})
	out = <-resCh
	if out.terr != nil {
		t.Fatal(out.terr)
	}
	if m := out.res.(map[string]any); m["message"] != "已在 OpenTone 窗口向用户展示 1 首" {
		t.Fatalf("cli model %v", m)
	}
}

// actionKinds reads the kinds of the actions a songs.present payload carries, in order.
func actionKinds(raw any) []string {
	list, _ := raw.([]any)
	var out []string
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, argString(m, "kind"))
		}
	}
	return out
}

// presentOnce pushes one present_songs card as mcp, answers the window command, and returns both
// what the window was asked to draw and the receipt the model read.
func presentOnce(t *testing.T, srv *Server, sub *sse.Subscriber, ref string, actions []any) (map[string]any, map[string]any) {
	t.Helper()
	resCh := make(chan presentResult, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
			"song_refs": []any{ref},
			"actions":   actions,
		})
		resCh <- presentResult{res, terr}
	}()
	ev := nextCommand(sub.C)
	var cmd struct {
		ID   string         `json:"id"`
		Args map[string]any `json:"args"`
	}
	if err := json.Unmarshal(ev.Data, &cmd); err != nil || cmd.ID == "" {
		t.Fatalf("cmd %s", ev.Data)
	}
	srv.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{}`)})
	out := <-resCh
	if out.terr != nil {
		t.Fatalf("present_songs: %+v", out.terr)
	}
	return cmd.Args, out.res.(map[string]any)
}

// B1: present_songs is RiskRead, so the [mcp] switches never stop the call. They must still bound
// the card's suggested buttons: allowWrite hides the playlist/playback ones, allowDownload hides
// download, the list is presented either way, and the receipt tells the model what was hidden.
func TestPresentSongsActionsFollowMCPPermissions(t *testing.T) {
	writeKinds := []string{"save_playlist", "add_to_playlist", "play", "queue"}
	writeActions := []any{
		map[string]any{"kind": "save_playlist", "name": "夜跑"},
		map[string]any{"kind": "add_to_playlist", "playlistId": "pl1"},
		map[string]any{"kind": "play"},
		map[string]any{"kind": "queue"},
	}
	writeMsg := "存为歌单按钮、加入歌单按钮、播放按钮、加入队列按钮已按用户的设置隐去"
	for _, tc := range []struct {
		name                      string
		allowWrite, allowDownload bool
		wantWrite, wantDownload   []string
		droppedWrite, droppedDown []string
		msgWrite, msgDownload     string
	}{
		{"allowWrite on, allowDownload on", true, true,
			writeKinds, []string{"download"}, nil, nil, "", ""},
		{"allowWrite off, allowDownload on", false, true,
			nil, []string{"download"}, writeKinds, nil, writeMsg, ""},
		{"allowWrite on, allowDownload off", true, false,
			writeKinds, nil, nil, []string{"download"}, "", "下载按钮已按用户的设置隐去"},
		{"both off", false, false,
			nil, nil, writeKinds, []string{"download"}, writeMsg, "下载按钮已按用户的设置隐去"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := toolServer(t, t.TempDir())
			rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
				"enabled": true, "allowWrite": tc.allowWrite, "allowDownload": tc.allowDownload,
			}})
			if rr.Code != 200 {
				t.Fatalf("config %d %s", rr.Code, rr.Body.String())
			}
			if _, err := srv.db.CreatePlaylist(store.NewPlaylist{ID: "pl1", Name: "通勤", Index: -1}, "user"); err != nil {
				t.Fatal(err)
			}
			ref := seedRef(srv, "q1", true)
			sub := srv.agentHub.Subscribe()
			defer srv.agentHub.Unsubscribe(sub)

			// A card with all four write actions (schema max is 4), then one with download.
			for _, card := range []struct {
				actions []any
				want    []string
				dropped []string
				msg     string
			}{
				{writeActions, tc.wantWrite, tc.droppedWrite, tc.msgWrite},
				{[]any{map[string]any{"kind": "download"}}, tc.wantDownload, tc.droppedDown, tc.msgDownload},
			} {
				args, model := presentOnce(t, srv, sub, ref, card.actions)
				// The list itself is always presented, even when every button was dropped.
				if songs, _ := args["songs"].([]any); len(songs) != 1 {
					t.Fatalf("songs in payload: %v", args)
				}
				if got := actionKinds(args["actions"]); !slices.Equal(got, card.want) {
					t.Fatalf("window actions = %v, want %v", got, card.want)
				}
				if model["shown"] != 1 {
					t.Fatalf("model %v", model)
				}
				msg, _ := model["message"].(string)
				if !strings.HasPrefix(msg, "已在 OpenTone 窗口向用户展示 1 首") {
					t.Fatalf("message %q", msg)
				}
				if len(card.want) > 0 {
					if model["suggested_actions"] != len(card.want) || !strings.Contains(msg, "用户点击前不会执行") {
						t.Fatalf("model %v msg %q", model, msg)
					}
				} else if _, ok := model["suggested_actions"]; ok || strings.Contains(msg, "用户点击前不会执行") {
					t.Fatalf("no actions kept, model %v msg %q", model, msg)
				}
				gotDropped, _ := model["dropped_actions"].([]string)
				if !slices.Equal(gotDropped, card.dropped) {
					t.Fatalf("dropped_actions = %v, want %v (model %v)", gotDropped, card.dropped, model)
				}
				if card.dropped == nil {
					if _, ok := model["dropped_actions"]; ok {
						t.Fatalf("unexpected dropped_actions: %v", model)
					}
				} else if card.msg == "" || !strings.Contains(msg, card.msg) {
					t.Fatalf("message %q should mention %q", msg, card.msg)
				}
			}
		})
	}
}

// Filtering happens before validation, so a forbidden button whose playlist is gone cannot fail
// the whole call (the list is read-only and still goes to the window).
func TestPresentSongsDroppedButtonNeverFailsTheCall(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{"mcp": map[string]any{
		"enabled": true, "allowWrite": false, "allowDownload": false,
	}})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	ref := seedRef(srv, "q1", true)
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	args, model := presentOnce(t, srv, sub, ref, []any{
		map[string]any{"kind": "add_to_playlist", "playlistId": "pl_gone"},
		map[string]any{"kind": "download"},
	})
	if songs, _ := args["songs"].([]any); len(songs) != 1 {
		t.Fatalf("card not presented: %v", args)
	}
	if _, ok := args["actions"]; ok {
		t.Fatalf("forbidden actions reached the window: %v", args)
	}
	if got, _ := model["dropped_actions"].([]string); !slices.Equal(got, []string{"add_to_playlist", "download"}) {
		t.Fatalf("dropped_actions = %v", model["dropped_actions"])
	}
}

func TestPresentSongsRejected(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "q1", true)
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)

	resCh := make(chan presentResult, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
			"song_refs": []any{ref},
		})
		resCh <- presentResult{res, terr}
	}()
	ev := nextCommand(sub.C)
	var cmd struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(ev.Data, &cmd); err != nil || cmd.ID == "" {
		t.Fatalf("cmd %s", ev.Data)
	}
	srv.finishAgent(cmd.ID, agentAck{OK: false, Error: "窗口现在不能展示"})
	out := <-resCh
	if out.terr == nil || out.terr.Code != tools.CodeRejected || out.terr.Message != "窗口现在不能展示" {
		t.Fatalf("rejected %+v", out.terr)
	}
}

func TestPresentSongsTimeout(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "q1", true)
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)

	// The window receives the command but never answers.
	got := make(chan sse.Event, 1)
	go func() { got <- nextCommand(sub.C) }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	out := runPresent(t, srv, tools.Caller{Source: tools.SourceMCP}, ctx, map[string]any{
		"song_refs": []any{ref},
	})
	if out.terr == nil || out.terr.Code != tools.CodeUITimeout || out.terr.Text() != agentUITimeout+"，"+agentUIMaybeDone {
		t.Fatalf("timeout %+v", out.terr)
	}
	select {
	case ev := <-got:
		if !strings.Contains(string(ev.Data), `"op":"songs.present"`) {
			t.Fatalf("command %s", ev.Data)
		}
	case <-time.After(time.Second):
		t.Fatal("no command was sent to the window")
	}
}
