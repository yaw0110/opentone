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
	// {download} is the model's own; the bare {play} is the card's own 播放全部, so the card row is
	// 下载这些歌 / 存为歌单 / 加入歌单 — each action once.
	if acts, _ := cmd.Args["actions"].([]any); len(acts) != 1 || actionKinds(acts)[0] != "download" {
		t.Fatalf("actions %s", ev.Data)
	}
	builtins, _ := cmd.Args["builtins"].([]any)
	if len(builtins) != 2 || actionKinds(builtins)[0] != "save_playlist" || actionKinds(builtins)[1] != "add_to_playlist" {
		t.Fatalf("builtins %s", ev.Data)
	}
	if cmd.Args["actions_handle"] != presentCardActionsHandle {
		t.Fatalf("actions_handle %s", ev.Data)
	}
	srv.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{"presented":true}`)})
	out := <-resCh
	if out.terr != nil {
		t.Fatal(out.terr)
	}
	model := out.res.(map[string]any)
	if model["shown"] != 1 || model["suggested_actions"] != 3 || !strings.Contains(model["message"].(string), "已在 OpenTone 窗口向用户展示「夜跑」1 首") ||
		!strings.Contains(model["message"].(string), "并展示了 3 个建议操作，用户点击前不会执行") {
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

// presentRejected runs one present_songs call that is expected to fail and reports what the model
// got back; if a command still reaches the window the test fails (nothing should be drawn).
func presentRejected(t *testing.T, srv *Server, sub *sse.Subscriber, ref string, actions []any) (json.RawMessage, *tools.ToolError) {
	t.Helper()
	out := make(chan presentResult, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
			"song_refs": []any{ref},
			"actions":   actions,
		})
		out <- presentResult{res, terr}
	}()
	select {
	case <-sub.C:
		t.Fatal("a card was sent to the window although every button was forbidden")
	case r := <-out:
		return nil, r.terr
	}
	return nil, nil
}

// presentTool calls present_songs as mcp and a UI session (the card data path, which does not need
// a window) and returns the receipt the model would read and the card data. It answers the window
// command in the background if the call takes that path anyway.
func presentTool(t *testing.T, srv *Server, ref string, actions []any) (map[string]any, map[string]any, *tools.ToolError) {
	t.Helper()
	sub := srv.agentHub.Subscribe()
	defer srv.agentHub.Unsubscribe(sub)
	type out struct {
		c    uiCard
		terr *tools.ToolError
	}
	ch := make(chan out, 1)
	go func() {
		res, terr := srv.toolReg.Invoke(withUIRequest(context.Background()), tools.Caller{Source: tools.SourceMCP}, "present_songs", map[string]any{
			"song_refs": []any{ref}, "actions": actions,
		})
		c, _ := res.(uiCard)
		ch <- out{c, terr}
	}()
	o := <-ch
	model, _ := o.c.Model.(map[string]any)
	return model, o.c.Data, o.terr
}

// B1: present_songs is RiskRead, so the [mcp] switches never stop the call. They must still bound
// the card's buttons: allowWrite hides 存为歌单 / 加入歌单 (and the model's write suggestions),
// allowDownload hides download, and the receipt tells the model what was hidden. present_songs
// itself always succeeds, so these tests call the tool directly (the window side of the dispatch).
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
		// save/add are named, so they replace the card's own buttons; the bare play/queue are the
		// card's own buttons and are not repeated: one row of two.
		{"allowWrite on, allowDownload on", true, true,
			[]string{"save_playlist", "add_to_playlist"}, []string{"download"}, nil, nil, "", ""},
		{"allowWrite off, allowDownload on", false, true,
			nil, []string{"download"}, writeKinds, nil, writeMsg, ""},
		{"allowWrite on, allowDownload off", true, false,
			[]string{"save_playlist", "add_to_playlist"}, nil, nil, []string{"download"}, "", "下载按钮已按用户的设置隐去"},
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

			// A card with all four write actions (schema max is 4), then one with download.
			for _, card := range []struct {
				actions []any
				want    []string
				dropped []string
				msg     string
				// builtins is what the card still draws by itself after the merge: none when the
				// model suggested every built-in kind, else 存为歌单 / 加入歌单 (the write switch).
				builtins []string
				// play: the card's own 播放全部 survives (the switch allows it and the model did
				// not suggest one itself).
				play bool
			}{
				// The bare play suggestion is the card's own 播放全部 (merged into one button; the model
				// did not add a second one), so the card keeps its play button.
				{writeActions, tc.wantWrite, tc.droppedWrite, tc.msgWrite, nil, tc.allowWrite},
				// A download-only card: with write off the write card above is dropped before parsing, so
				// this one presents with the list alone. With write on the model suggested nothing here,
				// so the card's own 存为歌单 / 加入歌单 are all there is; that row also has 播放全部.
				{[]any{map[string]any{"kind": "download"}}, tc.wantDownload, tc.droppedDown, tc.msgDownload,
					map[bool][]string{true: {"save_playlist", "add_to_playlist"}}[tc.allowDownload],
					tc.allowWrite && tc.allowDownload},
			} {
				model, data, terr := presentTool(t, srv, ref, card.actions)
				if terr != nil {
					t.Fatalf("present_songs: %v", terr)
				}
				// The list itself is always presented, even when every button was dropped.
				if songs, _ := data["songs"].([]mcpSong); len(songs) != 1 {
					t.Fatalf("songs in card data: %v", data)
				}
				var got, gotBuiltins []string
				actionsIn, _ := data["actions"].([]showAction)
				builtinsIn, _ := data["builtins"].([]showAction)
				for _, a := range actionsIn {
					got = append(got, a.Kind)
				}
				for _, a := range builtinsIn {
					gotBuiltins = append(gotBuiltins, a.Kind)
				}
				if !slices.Equal(got, card.want) {
					t.Fatalf("card actions = %v, want %v", got, card.want)
				}
				if !slices.Equal(gotBuiltins, card.builtins) {
					t.Fatalf("card builtins = %v, want %v", gotBuiltins, card.builtins)
				}
				if data["play_button"] != card.play {
					t.Fatalf("play_button = %v, want %v", data["play_button"], card.play)
				}
				perms, _ := data["permissions"].(map[string]any)
				if perms["write"] != tc.allowWrite || perms["download"] != tc.allowDownload {
					t.Fatalf("permissions = %v", data)
				}
				receipt := model
				if receipt["shown"] != 1 {
					t.Fatalf("model %v", receipt)
				}
				msg, _ := receipt["message"].(string)
				if !strings.HasPrefix(msg, "已把清单发给客户端渲染 1 首") {
					t.Fatalf("message %q", msg)
				}
				// The card's row is the kept suggestions plus the built-in buttons the same switches
				// leave, plus the card's own 播放全部 — each action once.
				wantButtons := len(card.want) + len(card.builtins)
				if card.play {
					wantButtons++
				}
				// The card receipt never promises a count (the server cannot see the card): it names
				// the buttons only in the window path, where a receipt follows the window's answer.
				if _, ok := receipt["suggested_actions"]; ok || strings.Contains(msg, "个建议操作") {
					t.Fatalf("model %v msg %q", receipt, msg)
				}
				_ = wantButtons
				gotDropped, _ := receipt["dropped_actions"].([]string)
				if !slices.Equal(gotDropped, card.dropped) {
					t.Fatalf("dropped_actions = %v, want %v (model %v)", gotDropped, card.dropped, receipt)
				}
				if card.msg != "" && !strings.Contains(msg, card.msg) {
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
