package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// H1d: suggested actions on song cards, and the user's clicks and undos written into the conversation.

func TestH1dShowSongsActions(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	app := tools.Caller{Source: tools.SourceApp}
	ref := seedRef(srv, "q1", true)
	pl, err := srv.db.CreatePlaylist(store.NewPlaylist{ID: "pl_commute", Name: "通勤"}, "user")
	if err != nil {
		t.Fatal(err)
	}
	call := func(actions any) (any, *tools.ToolError) {
		args := map[string]any{"song_refs": []any{ref}, "title": "夜跑"}
		if actions != nil {
			args["actions"] = actions
		}
		return srv.toolReg.Invoke(context.Background(), app, "show_songs", args)
	}
	for _, tc := range []struct {
		name    string
		actions any
		code    string
	}{
		{"not an array", map[string]any{"kind": "play"}, tools.CodeInvalidArgs},
		{"not objects", []any{"play"}, tools.CodeInvalidArgs},
		{"unknown kind", []any{map[string]any{"kind": "delete_everything"}}, tools.CodeInvalidArgs},
		{"no kind", []any{map[string]any{"name": "夜跑"}}, tools.CodeInvalidArgs},
		{"save without name", []any{map[string]any{"kind": "save_playlist", "name": "  "}}, tools.CodeInvalidArgs},
		{"add without id", []any{map[string]any{"kind": "add_to_playlist"}}, tools.CodeInvalidArgs},
		{"add to a playlist that does not exist", []any{map[string]any{"kind": "add_to_playlist", "playlistId": "pl_nope"}}, tools.CodeNotFound},
		{"too many", []any{
			map[string]any{"kind": "play"}, map[string]any{"kind": "queue"}, map[string]any{"kind": "download"},
			map[string]any{"kind": "save_playlist", "name": "a"}, map[string]any{"kind": "save_playlist", "name": "b"},
		}, tools.CodeTooMany},
	} {
		if res, terr := call(tc.actions); terr == nil || terr.Code != tc.code {
			t.Fatalf("%s: %v %v", tc.name, res, terr)
		}
	}
	// The refusal of a missing playlist tells the model where to look.
	if _, terr := call([]any{map[string]any{"kind": "add_to_playlist", "playlistId": "pl_nope"}}); !strings.Contains(terr.Hint, "list_my_playlists") {
		t.Fatalf("hint %q", terr.Hint)
	}

	res, terr := call([]any{
		map[string]any{"kind": "save_playlist", "name": " 夜跑 "},
		map[string]any{"kind": "add_to_playlist", "playlistId": pl.ID},
		map[string]any{"kind": "play"},
		map[string]any{"kind": "play"}, // the same twice is one button
	})
	if terr != nil {
		t.Fatal(terr)
	}
	model := tools.ForModel(res).(map[string]any)
	// One row, nothing twice: the named save/add replace the card's own 存为歌单 / 加入歌单, the bare
	// play is the card's own 播放全部, so two buttons — not five.
	if model["suggested_actions"] != 2 || !strings.Contains(model["message"].(string), "2 个建议操作，用户点击前不会执行") {
		t.Fatalf("model %v", model)
	}
	ui := tools.ForUI(res).(showSongsUI)
	if len(ui.Actions) != 2 || ui.Actions[0] != (showAction{Kind: "save_playlist", Name: "夜跑", Label: "存为歌单《夜跑》"}) ||
		ui.Actions[1] != (showAction{Kind: "add_to_playlist", PlaylistID: pl.ID, PlaylistName: "通勤", Label: "加入《通勤》"}) {
		t.Fatalf("ui actions %+v", ui.Actions)
	}
	if len(ui.Builtins) != 0 || ui.ActionsHandle != cardActionsHandle {
		t.Fatalf("ui builtins %+v handle %q", ui.Builtins, ui.ActionsHandle)
	}
	// No actions: the receipt is what it was.
	res, _ = call(nil)
	if m := tools.ForModel(res).(map[string]any); m["message"] != "已向用户展示「夜跑」1 首" || m["suggested_actions"] != nil {
		t.Fatalf("plain receipt %v", m)
	}
	if ui := tools.ForUI(res).(showSongsUI); ui.Actions != nil {
		t.Fatalf("ui actions %+v", ui.Actions)
	}
}

func (e *agentEnv) note(t *testing.T, sid string, body map[string]any) (int, map[string]any) {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/notes", body)
}

// A click on a card and an undo each become one hidden user record; the next request carries them
// after everything the model already saw, and the chat does not draw them.
func TestH1dNotesReachTheNextRequestAndStayHidden(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{say("先给你这几首。"), say("好的。")}
	sid := e.newSession(t)
	e.send(t, sid, "来点夜跑的歌", nil)

	code, m := e.note(t, sid, map[string]any{
		"kind": "card_action", "text": "用户在歌曲卡片上：存为歌单《夜跑》（12 首）", "ref": "call_9",
		"data": map[string]any{"action": "save_playlist", "playlistId": "pl_1", "name": "夜跑", "added": 12},
	})
	if code != 200 || m["ok"] != true {
		t.Fatalf("note %d %v", code, m)
	}
	first := m["note"].(map[string]any)
	if first["kind"] != "card_action" || first["ref"] != "call_9" || first["seq"].(float64) != 3 {
		t.Fatalf("note answer %v", first)
	}
	if code, _ := e.note(t, sid, map[string]any{"kind": "undo", "text": "用户撤销了：新建了歌单『夜跑』（12 首）"}); code != 200 {
		t.Fatalf("undo note %d", code)
	}

	// nothing ran: no turn, no extra model call
	if e.srv.agent.Turn(sid) != nil || len(e.model.requests()) != 1 {
		t.Fatalf("a note started something: %d requests", len(e.model.requests()))
	}
	s := e.session(t, sid)
	if got := len(messages(t, s)); got != 2 {
		t.Fatalf("chat shows %d messages, want the 2 it had", got)
	}
	notes := s["notes"].([]any)
	if len(notes) != 2 {
		t.Fatalf("notes %v", notes)
	}
	n0 := notes[0].(map[string]any)
	d := n0["data"].(map[string]any)
	if n0["kind"] != "card_action" || n0["ref"] != "call_9" || d["playlistId"] != "pl_1" || d["added"].(float64) != 12 || n0["text"] != "用户在歌曲卡片上：存为歌单《夜跑》（12 首）" {
		t.Fatalf("note 0 %v", n0)
	}
	if n1 := notes[1].(map[string]any); n1["kind"] != "undo" || n1["ref"] != nil || n1["data"] != nil {
		t.Fatalf("note 1 %v", n1)
	}

	// the next turn: both notes after the first answer, before the new question, the old prefix untouched
	e.send(t, sid, "再来几首", nil)
	reqs := e.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	n := len(reqs[0].Messages)
	sameMessages(t, reqs[0].Messages, reqs[1].Messages[:n])
	tail := reqs[1].Messages[n:]
	if len(tail) != 4 {
		t.Fatalf("tail has %d messages", len(tail))
	}
	want := []struct{ role, text string }{
		{"assistant", "先给你这几首。"},
		{"user", "用户在歌曲卡片上：存为歌单《夜跑》（12 首）"},
		{"user", "用户撤销了：新建了歌单『夜跑』（12 首）"},
		{"user", "再来几首"},
	}
	for i, w := range want {
		if tail[i].Role != w.role || tail[i].Text() != w.text {
			t.Fatalf("tail[%d] = %s %q, want %s %q", i, tail[i].Role, tail[i].Text(), w.role, w.text)
		}
	}
	// the stored rows are the user's own (the click was theirs), hidden, and say what they are
	code, ex := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid+"/export", nil)
	if code != 200 {
		t.Fatalf("export %d", code)
	}
	var kinds []string
	for _, row := range ex["messages"].([]any) {
		r := row.(map[string]any)
		ui, _ := r["payload"].(map[string]any)["ui"].(map[string]any)
		if k, _ := ui["kind"].(string); k != "" {
			kinds = append(kinds, k)
			if r["createdBy"] != "user" || ui["hidden"] != true {
				t.Fatalf("row %v", r)
			}
		}
	}
	if strings.Join(kinds, ",") != "card_action,undo" {
		t.Fatalf("kinds %v", kinds)
	}
}

func TestH1dNoteIsChecked(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	sid := e.newSession(t)
	big := map[string]any{"blob": strings.Repeat("x", 5000)}
	for _, tc := range []struct {
		name string
		sid  string
		body map[string]any
		code int
	}{
		{"unknown kind", sid, map[string]any{"kind": "message", "text": "hi"}, 400},
		{"no kind", sid, map[string]any{"text": "hi"}, 400},
		{"empty text", sid, map[string]any{"kind": "undo", "text": "  "}, 400},
		{"data is not an object", sid, map[string]any{"kind": "undo", "text": "x", "data": []any{1}}, 400},
		{"data too big", sid, map[string]any{"kind": "undo", "text": "x", "data": big}, 400},
		{"ref too long", sid, map[string]any{"kind": "undo", "text": "x", "ref": strings.Repeat("r", 65)}, 400},
		{"no such session", "nope", map[string]any{"kind": "undo", "text": "x"}, 404},
	} {
		code, m := e.note(t, tc.sid, tc.body)
		if code != tc.code {
			t.Fatalf("%s: %d %v", tc.name, code, m)
		}
	}
	// a long text is clipped, not refused
	code, m := e.note(t, sid, map[string]any{"kind": "undo", "text": strings.Repeat("撤", 400)})
	if code != 200 || len([]rune(m["note"].(map[string]any)["text"].(string))) != 300 {
		t.Fatalf("long note %d %v", code, m)
	}
	if got := e.session(t, sid)["notes"].([]any); len(got) != 1 {
		t.Fatalf("notes %v", got)
	}
}

// Neither approval mode asks anything when the user clicks: it is not a tool call, and nothing starts.
// A click while a turn waits for its own approval does not answer that approval either.
func TestH1dNoteNeverAsksForApproval(t *testing.T) {
	for _, mode := range []string{agent.ApprovalAsk, agent.ApprovalAuto} {
		e := newAgentEnv(t, mode)
		sid := e.newSession(t)
		if code, _ := e.note(t, sid, map[string]any{"kind": "card_action", "text": "用户在歌曲卡片上：存为歌单《夜跑》（3 首）"}); code != 200 {
			t.Fatalf("%s: %d", mode, code)
		}
		s := e.session(t, sid)
		if s["running"] != false || len(s["pending"].([]any)) != 0 || len(e.model.requests()) != 0 {
			t.Fatalf("%s: session %v requests %d", mode, s, len(e.model.requests()))
		}
		g := newGate()
		e.model.steps = []step{g.then(modelCalls("create_playlist", fixed(`{"name":"夜跑"}`))), say("好")}
		done := make(chan struct{})
		go func() {
			defer close(done)
			select {
			case <-g.entered:
			case <-time.After(5 * time.Second):
			}
			e.note(t, sid, map[string]any{"kind": "card_action", "text": "用户在歌曲卡片上：播放全部（3 首）"})
			g.release()
		}()
		var approvals int
		e.send(t, sid, "建个歌单", func(ev ev) {
			if ev["type"] == "approval" {
				approvals++
				e.approve(t, sid, ev["id"].(string), false)
			}
		})
		<-done
		if want := map[string]int{agent.ApprovalAsk: 1, agent.ApprovalAuto: 0}[mode]; approvals != want {
			t.Fatalf("%s: %d approvals, want %d", mode, approvals, want)
		}
	}
}

// A note written while the turn runs only appends: no new turn, no event, the request already on its
// way is untouched, and the next one has the note after the history it extends.
func TestH1dNoteWhileATurnRuns(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	g := newGate()
	e.model.steps = []step{g.then(modelCalls("search_songs", fixed(`{"query":"晴天"}`))), say("好")}
	sid := e.newSession(t)
	posted := make(chan int, 1)
	go func() {
		select {
		case <-g.entered:
		case <-time.After(5 * time.Second):
		}
		code, _ := e.note(t, sid, map[string]any{"kind": "card_action", "text": "用户在歌曲卡片上：加入队列（5 首）", "ref": "c0"})
		g.release()
		posted <- code
	}()
	evs := e.send(t, sid, "找晴天", nil)
	if code := <-posted; code != 200 {
		t.Fatalf("note %d", code)
	}
	if got := types(evs); got != "tool_call,tool_result,text,done" {
		t.Fatalf("events %s", got)
	}
	reqs := e.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	if reqHasUser(reqs[0], "用户在歌曲卡片上：加入队列（5 首）") || !reqHasUser(reqs[1], "用户在歌曲卡片上：加入队列（5 首）") {
		t.Fatal("the request in flight must not have it, the next must")
	}
	for i, m := range reqs[1].Messages {
		if m.Role == "tool" && reqs[1].Messages[i-1].Role == "user" {
			t.Fatalf("a user message sits before a tool result at %d", i)
		}
	}
	if s := e.session(t, sid); len(s["notes"].([]any)) != 1 || len(messages(t, s)) != 4 {
		t.Fatalf("session %v", s)
	}
}

// The restricted credential of an external agent cannot write into conversations (D-31):
// undo notes are only for the app's own conversations, so MCP and CLI undos never reach one.
func TestH1dNoteIsNotForExternalAgents(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	setMCP(t, e.srv, true)
	sid := e.newSession(t)
	rr := credReq(t, e.srv, "POST", "/api/agent/sessions/"+sid+"/notes", e.srv.AgentToken(), false, `{"kind":"undo","text":"用户撤销了：x"}`)
	if rr.Code != http.StatusForbidden && rr.Code != http.StatusUnauthorized {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
	if got, _ := e.session(t, sid)["notes"].([]any); len(got) != 0 {
		t.Fatalf("notes %v", got)
	}
}
