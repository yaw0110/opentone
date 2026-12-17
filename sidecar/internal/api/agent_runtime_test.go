package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// ---------- scripted model ----------

type step func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error)

type scriptModel struct {
	mu    sync.Mutex
	steps []step
	reqs  []provider.Request
	after step // used once steps run out; default: answer "好了"
}

func (m *scriptModel) Chat(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	var s step
	if len(m.steps) > 0 {
		s, m.steps = m.steps[0], m.steps[1:]
	} else {
		s = m.after
	}
	m.mu.Unlock()
	if s == nil {
		s = say("好了")
	}
	return s(ctx, req, onText)
}

func (m *scriptModel) requests() []provider.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]provider.Request(nil), m.reqs...)
}

func say(text string) step {
	return func(_ context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
		for _, r := range []rune(text) {
			onText(string(r))
		}
		return &provider.Response{Content: text, FinishReason: "stop", Usage: &provider.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}}, nil
	}
}

var callSeq int
var callMu sync.Mutex

func modelCalls(name string, args func(req provider.Request) string) step {
	return func(_ context.Context, req provider.Request, _ func(string)) (*provider.Response, error) {
		callMu.Lock()
		callSeq++
		id := "call_" + itoa(callSeq)
		callMu.Unlock()
		return &provider.Response{FinishReason: "tool_calls", ToolCalls: []provider.ToolCall{{
			ID: id, Type: "function", Function: provider.FunctionCall{Name: name, Arguments: args(req)},
		}}}, nil
	}
}

func fixed(s string) func(provider.Request) string { return func(provider.Request) string { return s } }

var refRe = regexp.MustCompile(`s_[a-z2-7]{12}`)

// lastRef finds the first song_ref in the latest tool message the model saw.
func lastRef(req provider.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "tool" {
			return refRe.FindString(req.Messages[i].Text())
		}
	}
	return ""
}

func historyHasWrapNote(msgs []provider.Message) bool {
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Text(), "（OpenTone 提示）") {
			return true
		}
	}
	return false
}

func lastToolText(req provider.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "tool" {
			return req.Messages[i].Text()
		}
	}
	return ""
}

// ---------- server and window ----------

type agentEnv struct {
	srv   *Server
	ts    *httptest.Server
	model *scriptModel
}

func newAgentEnv(t *testing.T, approval string) *agentEnv {
	t.Helper()
	srv := toolServer(t, t.TempDir())
	if err := srv.agent.Config().Put(agent.Config{BaseURL: "https://model.invalid/v1", APIKey: "sk-test", Model: "m", Approval: approval}); err != nil {
		t.Fatal(err)
	}
	m := &scriptModel{}
	srv.agent.SetModelFactory(func(agent.Config) agent.Model { return m })
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &agentEnv{srv: srv, ts: ts, model: m}
}

type windowCmd struct {
	Op   string         `json:"op"`
	Args map[string]any `json:"args"`
	// Session is the in-app agent session that issued the command (Q1).
	Session string `json:"session"`
	// Keys is the whole command as published, for what the window is told besides
	// the op (idempotency_key, D-50).
	Keys map[string]any `json:"-"`
}

type window struct {
	mu   sync.Mutex
	cmds []windowCmd
}

func (w *window) ops() []windowCmd {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]windowCmd(nil), w.cmds...)
}

// openWindow connects a fake OpenTone window that executes every command.
func (e *agentEnv) openWindow(t *testing.T) *window {
	t.Helper()
	win := &window{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/api/agent/events", nil)
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var name, data string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && name == "command":
				var cmd struct {
					ID      string         `json:"id"`
					Op      string         `json:"op"`
					Args    map[string]any `json:"args"`
					Session string         `json:"session"`
					Key     string         `json:"idempotency_key"`
				}
				_ = json.Unmarshal([]byte(data), &cmd)
				win.mu.Lock()
				win.cmds = append(win.cmds, windowCmd{Op: cmd.Op, Args: cmd.Args, Session: cmd.Session,
					Keys: map[string]any{"idempotency_key": cmd.Key}})
				win.mu.Unlock()
				result := map[string]any{}
				switch cmd.Op {
				case "playlist.create":
					songs, _ := cmd.Args["songs"].([]any)
					result = map[string]any{"id": "pl_new", "name": cmd.Args["name"], "added": len(songs)}
				case "playlist.delete":
					result = map[string]any{"deleted": true}
				}
				gateDo(t, e.srv, http.MethodPost, "/api/agent/ack", map[string]any{"id": cmd.ID, "ok": true, "result": result})
				name, data = "", ""
			case line == "":
				name, data = "", ""
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for e.srv.agentHub.Subscribers() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("window did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return win
}

func (e *agentEnv) do(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rdr *bytes.Reader
	if body == nil {
		rdr = bytes.NewReader(nil)
	} else {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rdr)
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func (e *agentEnv) newSession(t *testing.T) string {
	t.Helper()
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions", map[string]any{})
	if code != 200 || m["id"] == "" {
		t.Fatalf("create %d %v", code, m)
	}
	return m["id"].(string)
}

type ev = map[string]any

// send posts a message and reads the ndjson stream to the end. onEvent may
// answer approvals; it runs on the reading goroutine.
func (e *agentEnv) send(t *testing.T, sid, text string, onEvent func(ev)) []ev {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"text": text})
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/agent/sessions/"+sid+"/messages", bytes.NewReader(raw))
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-ndjson; charset=utf-8" {
		t.Fatalf("send %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var out []ev
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var m ev
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %q", sc.Text())
		}
		out = append(out, m)
		if onEvent != nil {
			onEvent(m)
		}
	}
	if len(out) == 0 {
		t.Fatal("no events")
	}
	last := out[len(out)-1]["type"]
	if last != "done" && last != "error" {
		t.Fatalf("stream did not end with done/error: %v", out[len(out)-1])
	}
	return out
}

func (e *agentEnv) approve(t *testing.T, sid, callID string, allow bool) {
	t.Helper()
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/approvals/"+callID, map[string]any{"allow": allow})
	if code != 200 || m["ok"] != true {
		t.Fatalf("approve %d %v", code, m)
	}
}

func (e *agentEnv) session(t *testing.T, sid string) map[string]any {
	t.Helper()
	code, m := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid, nil)
	if code != 200 {
		t.Fatalf("session %d %v", code, m)
	}
	return m
}

func types(evs []ev) string {
	var parts []string
	for _, e := range evs {
		if e["type"] == "text" {
			if len(parts) > 0 && parts[len(parts)-1] == "text" {
				continue
			}
		}
		parts = append(parts, e["type"].(string))
	}
	return strings.Join(parts, ",")
}

func find(evs []ev, typ string) []ev {
	var out []ev
	for _, e := range evs {
		if e["type"] == typ {
			out = append(out, e)
		}
	}
	return out
}

func toolResultForCall(evs []ev, callID string) ev {
	for _, e := range evs {
		if e["type"] == "tool_result" && e["id"] == callID {
			return e
		}
	}
	return nil
}

func messages(t *testing.T, sess map[string]any) []map[string]any {
	t.Helper()
	raw := sess["messages"].([]any)
	out := make([]map[string]any, len(raw))
	for i, m := range raw {
		out[i] = m.(map[string]any)
	}
	return out
}

func waitIdle(t *testing.T, e *agentEnv, sid string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for e.srv.agent.Turn(sid) != nil {
		if time.Now().After(deadline) {
			t.Fatal("turn did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ---------- tests ----------

func TestAgentSearchThenCreateApproved(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	win := e.openWindow(t)
	e.model.steps = []step{
		modelCalls("search_songs", fixed(`{"query":"晴天"}`)),
		modelCalls("create_playlist", func(req provider.Request) string {
			return `{"name":"晴天合集","song_refs":["` + lastRef(req) + `"]}`
		}),
		say("建好了歌单『晴天合集』。"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "搜一下晴天，然后建一个歌单叫晴天合集", func(m ev) {
		if m["type"] == "approval" {
			e.approve(t, sid, m["id"].(string), true)
		}
	})
	if got := types(evs); got != "tool_call,tool_result,tool_call,approval,tool_result,text,done" {
		t.Fatalf("events %s", got)
	}
	appr := find(evs, "approval")[0]
	if appr["name"] != "create_playlist" || appr["risk"] != "write" || appr["summary"] != "新建歌单『晴天合集』并加入 『晴天』（周杰伦）" {
		t.Fatalf("approval %v", appr)
	}
	results := find(evs, "tool_result")
	if results[0]["ok"] != true || results[1]["ok"] != true {
		t.Fatalf("results %v", results)
	}
	if res := results[1]["result"].(map[string]any); res["id"] != "pl_new" {
		t.Fatalf("create result %v", res)
	}
	search := results[0]["result"].(map[string]any)
	if len(search["songs"].([]any)) == 0 {
		t.Fatalf("search result for ui %v", search)
	}
	done := find(evs, "done")[0]
	if u := done["usage"].(map[string]any); u["total_tokens"] != float64(12) {
		t.Fatalf("usage %v", done)
	}
	ops := win.ops()
	if len(ops) != 1 || ops[0].Op != "playlist.create" || len(ops[0].Args["songs"].([]any)) != 1 {
		t.Fatalf("window %+v", ops)
	}
	// Q1: the window is told which conversation issued the command
	if ops[0].Session != sid {
		t.Fatalf("command session %q, want %q", ops[0].Session, sid)
	}
	reqs := e.model.requests()
	if len(reqs) != 3 || reqs[0].Messages[0].Role != "system" || !strings.Contains(reqs[0].Messages[0].Text(), "song_ref") {
		t.Fatalf("requests %d", len(reqs))
	}
	if n := len(reqs[0].Tools); n != len(e.srv.toolReg.Visible(tools.Caller{Source: tools.SourceApp})) || n != 33 {
		t.Fatalf("ask offers %d tools", n)
	}
	// the model sees compact JSON, the same as MCP text
	if txt := lastToolText(reqs[1]); !strings.HasPrefix(txt, `{"songs":[`) || strings.Contains(txt, "\n") {
		t.Fatalf("tool text %q", txt)
	}

	sess := e.session(t, sid)
	if sess["title"] != "搜一下晴天，然后建一个歌单叫晴天合集" || sess["running"] != false {
		t.Fatalf("session %v %v", sess["title"], sess["running"])
	}
	msgs := messages(t, sess)
	var roles []string
	for _, m := range msgs {
		roles = append(roles, m["role"].(string))
	}
	if strings.Join(roles, ",") != "user,assistant,tool,assistant,tool,assistant" {
		t.Fatalf("roles %v", roles)
	}
	if msgs[4]["approval"] != "approved" || msgs[4]["name"] != "create_playlist" || msgs[5]["text"] != "建好了歌单『晴天合集』。" {
		t.Fatalf("stored %v / %v", msgs[4], msgs[5])
	}
	if calls := msgs[1]["toolCalls"].([]any); calls[0].(map[string]any)["name"] != "search_songs" {
		t.Fatalf("tool calls %v", calls)
	}
	// the turn's usage rides on the message that ends it; tool rows keep their duration
	if u, ok := msgs[5]["usage"].(map[string]any); !ok || u["total_tokens"] != float64(12) {
		t.Fatalf("final usage %v", msgs[5])
	}
	if _, ok := msgs[1]["usage"]; ok {
		t.Fatalf("usage on a non-final message %v", msgs[1])
	}
	if results[1]["durationMs"] != msgs[4]["durationMs"] {
		t.Fatalf("duration event %v stored %v", results[1]["durationMs"], msgs[4]["durationMs"])
	}
	if d, ok := msgs[4]["durationMs"]; ok && d.(float64) < 0 {
		t.Fatalf("duration %v", d)
	}

	// a second turn sees the whole history
	e.model.steps = []step{say("还有别的吗？")}
	e.send(t, sid, "谢谢", nil)
	reqs = e.model.requests()
	if last := reqs[len(reqs)-1]; len(last.Messages) != 1+6+1 {
		t.Fatalf("history %d", len(last.Messages))
	}
}

func TestAgentApprovalRejected(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	win := e.openWindow(t)
	e.model.steps = []step{modelCalls("create_playlist", fixed(`{"name":"跑步"}`)), say("好的，不建了。")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个歌单叫跑步", func(m ev) {
		if m["type"] == "approval" {
			e.approve(t, sid, m["id"].(string), false)
		}
	})
	res := find(evs, "tool_result")[0]
	errObj := res["error"].(map[string]any)
	if res["ok"] != false || errObj["code"] != "rejected" || errObj["message"] != agent.TextRejected {
		t.Fatalf("%v", res)
	}
	if len(win.ops()) != 0 {
		t.Fatal("window ran a rejected call")
	}
	reqs := e.model.requests()
	if lastToolText(reqs[1]) != agent.TextRejected {
		t.Fatalf("model saw %q", lastToolText(reqs[1]))
	}
	msgs := messages(t, e.session(t, sid))
	if msgs[2]["approval"] != "rejected" {
		t.Fatalf("%v", msgs[2])
	}
}

func TestAgentApprovalTimeout(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.ApprovalTimeout = 100 * time.Millisecond
	e.model.steps = []step{modelCalls("create_playlist", fixed(`{"name":"跑步"}`))}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个歌单", nil)
	res := find(evs, "tool_result")[0]
	if res["ok"] != false || res["error"].(map[string]any)["code"] != "rejected" {
		t.Fatalf("%v", res)
	}
	if msgs := messages(t, e.session(t, sid)); msgs[2]["approval"] != "timeout" {
		t.Fatalf("%v", msgs[2])
	}
}

func TestAgentReadonlyRefusesWrite(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalReadonly)
	win := e.openWindow(t)
	e.model.steps = []step{modelCalls("create_playlist", fixed(`{"name":"x"}`)), say("只读模式下不能建歌单。")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个歌单", nil)
	if len(find(evs, "approval")) != 0 {
		t.Fatal("readonly asked for approval")
	}
	res := find(evs, "tool_result")[0]
	if res["ok"] != false || res["error"].(map[string]any)["code"] != tools.CodePermissionOff {
		t.Fatalf("%v", res)
	}
	if len(win.ops()) != 0 {
		t.Fatal("window ran a write in readonly")
	}
	offered := e.model.requests()[0].Tools
	if len(offered) == 0 {
		t.Fatal("no tools offered")
	}
	var hasWrite bool
	for _, d := range offered {
		tool, _ := e.srv.toolReg.Lookup(d.Name)
		if tool.Risk == tools.RiskWrite {
			hasWrite = true
		}
	}
	if !hasWrite {
		t.Fatal("readonly should still list write tools for a stable prefix")
	}
}

func TestAgentAutoMode(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	win := e.openWindow(t)
	e.model.steps = []step{
		modelCalls("create_playlist", fixed(`{"name":"临时"}`)),
		modelCalls("delete_playlist", fixed(`{"playlist_id":"pl_new"}`)),
		say("删掉了。"),
	}
	sid := e.newSession(t)
	var approvals []ev
	evs := e.send(t, sid, "建一个再删掉", func(m ev) {
		if m["type"] == "approval" {
			approvals = append(approvals, m)
			e.approve(t, sid, m["id"].(string), true)
		}
	})
	if len(approvals) != 1 || approvals[0]["name"] != "delete_playlist" || approvals[0]["risk"] != "destructive" {
		t.Fatalf("approvals %v", approvals)
	}
	if !strings.HasPrefix(approvals[0]["summary"].(string), "删除歌单『") {
		t.Fatalf("summary %v", approvals[0]["summary"])
	}
	for _, r := range find(evs, "tool_result") {
		if r["ok"] != true {
			t.Fatalf("%v", r)
		}
	}
	ops := win.ops()
	if len(ops) != 2 || ops[0].Op != "playlist.create" || ops[1].Op != "playlist.delete" {
		t.Fatalf("%+v", ops)
	}
	// approved in the conversation → the window skips its own confirm bar
	if ops[1].Args["confirmed"] != true {
		t.Fatalf("delete args %v", ops[1].Args)
	}
	msgs := messages(t, e.session(t, sid))
	if msgs[2]["approval"] != "none" || msgs[4]["approval"] != "approved" {
		t.Fatalf("%v / %v", msgs[2]["approval"], msgs[4]["approval"])
	}
}

// TestAgentStepLimit moved to d2_test.go (limits by round since D2).

func TestAgentCancelDuringApproval(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	win := e.openWindow(t)
	e.model.steps = []step{modelCalls("create_playlist", fixed(`{"name":"x"}`))}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个歌单", func(m ev) {
		if m["type"] == "approval" {
			code, body := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid, nil)
			pend := body["pending"].([]any)
			if code != 200 || body["running"] != true || len(pend) != 1 || pend[0].(map[string]any)["id"] != m["id"] {
				t.Errorf("pending view %v", body)
			}
			if code, _ := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil); code != 200 {
				t.Errorf("cancel %d", code)
			}
		}
	})
	last := evs[len(evs)-1]
	if last["type"] != "error" || last["code"] != agent.CodeCancelled || last["message"] != agent.TextCancelled {
		t.Fatalf("%v", last)
	}
	if res := find(evs, "tool_result"); len(res) != 1 || res[0]["error"].(map[string]any)["code"] != agent.CodeCancelled {
		t.Fatalf("%v", res)
	}
	if len(win.ops()) != 0 {
		t.Fatal("cancelled call ran")
	}
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	if len(msgs) != 3 || msgs[2]["cancelled"] != true {
		t.Fatalf("%v", msgs)
	}
	if code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil); code != 404 || m["error"].(map[string]any)["code"] != "no_turn" {
		t.Fatalf("cancel idle %d %v", code, m)
	}
	// the next turn works and its history is well formed
	e.model.steps = []step{say("好")}
	e.send(t, sid, "算了", nil)
}

func TestAgentCancelWhileStreaming(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{func(ctx context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
		onText("说到一半")
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	sid := e.newSession(t)
	evs := e.send(t, sid, "讲讲", func(m ev) {
		if m["type"] == "text" {
			e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil)
		}
	})
	if evs[len(evs)-1]["code"] != agent.CodeCancelled {
		t.Fatalf("%v", evs)
	}
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	if len(msgs) != 2 || msgs[1]["text"] != "说到一半" || msgs[1]["cancelled"] != true {
		t.Fatalf("%v", msgs)
	}
}

func TestAgentBusyAndDisconnect(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	release := make(chan struct{})
	e.model.steps = []step{func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
		onText("先说一句")
		<-release
		return &provider.Response{Content: "先说一句，再说完。", FinishReason: "stop"}, nil
	}}
	sid := e.newSession(t)

	// start the turn and leave after the first event
	ctx, cancel := context.WithCancel(context.Background())
	raw, _ := json.Marshal(map[string]any{"text": "你好"})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.ts.URL+"/api/agent/sessions/"+sid+"/messages", bytes.NewReader(raw))
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(resp.Body).ReadString('\n')
	if !strings.Contains(line, `"type":"text"`) {
		t.Fatalf("first line %q", line)
	}

	// same session, second message → queued for the running turn (H1c; it was 409 before); take
	// it back so the rest of this test sees the turn it started with
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "再来"})
	if code != 202 || m["queued"] != true || m["text"] != "再来" {
		t.Fatalf("queued %d %v", code, m)
	}
	if code, m := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid+"/pending", nil); code != 200 || m["text"] != "再来" {
		t.Fatalf("withdraw %d %v", code, m)
	}
	// another session is not blocked by it
	other := e.newSession(t)
	e.model.mu.Lock()
	e.model.steps = append(e.model.steps, say("另一个"))
	e.model.mu.Unlock()
	e.send(t, other, "hi", nil)

	// the client goes away; the turn keeps running and is stored
	cancel()
	resp.Body.Close()
	time.Sleep(50 * time.Millisecond)
	if e.srv.agent.Turn(sid) == nil {
		t.Fatal("disconnect cancelled the turn")
	}
	// a reconnecting window can replay the running turn
	replayCtx, stopReplay := context.WithCancel(context.Background())
	defer stopReplay()
	rreq, _ := http.NewRequestWithContext(replayCtx, http.MethodGet, e.ts.URL+"/api/agent/sessions/"+sid+"/events", nil)
	rreq.Header.Set("X-Token", "t")
	rresp, err := http.DefaultClient.Do(rreq)
	if err != nil || rresp.StatusCode != 200 {
		t.Fatalf("replay %v", err)
	}
	close(release)
	all, _ := readAll(rresp)
	if !strings.Contains(all, `"delta":"先说一句"`) || !strings.Contains(all, `"type":"done"`) {
		t.Fatalf("replay %s", all)
	}
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	if len(msgs) != 2 || msgs[1]["text"] != "先说一句，再说完。" {
		t.Fatalf("%v", msgs)
	}
	if code, _ := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid+"/events", nil); code != 404 {
		t.Fatalf("replay idle %d", code)
	}
}

func readAll(resp *http.Response) (string, error) {
	defer resp.Body.Close()
	var b strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		b.WriteString(sc.Text())
		b.WriteByte('\n')
	}
	return b.String(), sc.Err()
}

func TestAgentModelErrors(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
		return nil, &provider.Error{Code: provider.CodeAuth, Message: "Key 无效或无权限", Hint: "请在模型设置里检查 Key"}
	}}
	sid := e.newSession(t)
	evs := e.send(t, sid, "hi", nil)
	last := evs[len(evs)-1]
	if last["type"] != "error" || last["code"] != provider.CodeAuth || last["message"] != "Key 无效或无权限" {
		t.Fatalf("%v", last)
	}
	// not configured → 400 before any stream
	if err := e.srv.agent.Config().Put(agent.Config{Approval: agent.ApprovalAsk}); err != nil {
		t.Fatal(err)
	}
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "hi"})
	if code != 400 || m["error"].(map[string]any)["code"] != provider.CodeNotConfig {
		t.Fatalf("%d %v", code, m)
	}
	if code, _ := e.do(t, http.MethodPost, "/api/agent/sessions/nope/messages", map[string]any{"text": "hi"}); code != 404 {
		t.Fatalf("missing session %d", code)
	}
	if code, _ := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "  "}); code != 400 {
		t.Fatalf("empty %d", code)
	}
}

func TestAgentBadArgumentsAndUnknownTool(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{
		modelCalls("search_songs", fixed(`{"query":`)),
		modelCalls("no_such_tool", fixed(`{}`)),
		modelCalls("search_songs", fixed(`{}`)),
		say("放弃"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "x", nil)
	var codes []string
	for _, r := range find(evs, "tool_result") {
		codes = append(codes, r["error"].(map[string]any)["code"].(string))
	}
	if strings.Join(codes, ",") != "invalid_args,unknown_tool,invalid_args" {
		t.Fatalf("%v", codes)
	}
	if calls := find(evs, "tool_call"); calls[0]["arguments"] != `{"query":` {
		t.Fatalf("raw args %v", calls[0])
	}
}

func TestAgentSessionsAPI(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	a := e.newSession(t)
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions", map[string]any{"title": "命名的"})
	if code != 200 || m["title"] != "命名的" {
		t.Fatalf("%v", m)
	}
	b := m["id"].(string)
	e.model.steps = []step{say("hi")}
	e.send(t, b, "这句不会成为标题", nil)
	// updatedAt has millisecond resolution: two turns inside one millisecond tie and the order is a coin toss.
	time.Sleep(5 * time.Millisecond)
	e.send(t, a, "一二三四五六七八九十一二三四五六七八九十多出来的", nil)
	code, m = e.do(t, http.MethodGet, "/api/agent/sessions", nil)
	list := m["sessions"].([]any)
	if code != 200 || len(list) != 2 {
		t.Fatalf("%v", m)
	}
	first := list[0].(map[string]any)
	if first["id"] != a || first["title"] != "一二三四五六七八九十一二三四五六七八九十" || first["running"] != false {
		t.Fatalf("%v", first)
	}
	if list[1].(map[string]any)["title"] != "命名的" {
		t.Fatalf("%v", list[1])
	}
	for _, method := range []string{http.MethodPatch, http.MethodPut} {
		code, m = e.do(t, method, "/api/agent/sessions/"+a, map[string]any{"title": "改名" + method})
		if code != 200 || m["title"] != "改名"+method {
			t.Fatalf("%s %d %v", method, code, m)
		}
	}
	if code, _ := e.do(t, http.MethodPatch, "/api/agent/sessions/nope", map[string]any{"title": "x"}); code != 404 {
		t.Fatal(code)
	}
	if code, _ := e.do(t, http.MethodDelete, "/api/agent/sessions/"+a, nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ := e.do(t, http.MethodGet, "/api/agent/sessions/"+a, nil); code != 404 {
		t.Fatal(code)
	}
	if code, _ := e.do(t, http.MethodDelete, "/api/agent/sessions/"+a, nil); code != 404 {
		t.Fatal(code)
	}
}

func TestAgentConfigAPI(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	get := func() map[string]any {
		rr := gateDo(t, srv, http.MethodGet, "/api/agent/config", nil)
		if rr.Code != 200 {
			t.Fatal(rr.Body.String())
		}
		if strings.Contains(rr.Body.String(), "sk-very-secret") || strings.Contains(rr.Body.String(), "apiKey") {
			t.Fatalf("key returned: %s", rr.Body.String())
		}
		var m map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &m)
		return m
	}
	m := get()
	if m["hasKey"] != false || m["approval"] != "auto" || len(m["services"].([]any)) != 0 || m["presets"] != nil {
		t.Fatalf("%v", m)
	}
	rr := gateDo(t, srv, http.MethodPut, "/api/agent/config", map[string]any{
		"baseURL": "https://api.example.com/v1", "apiKey": "sk-very-secret", "model": "m1", "approval": "auto",
	})
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "sk-very-secret") {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	m = get()
	if m["hasKey"] != true || m["baseURL"] != "https://api.example.com/v1" || m["model"] != "m1" || m["approval"] != "auto" {
		t.Fatalf("%v", m)
	}
	path := agent.ConfigPath(srv.cfg.Path())
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("agent.toml %v %v", st, err)
	}
	// apiKey omitted keeps it
	gateDo(t, srv, http.MethodPut, "/api/agent/config", map[string]any{"model": "m2"})
	if c := srv.agent.Config().Get(); c.APIKey != "sk-very-secret" || c.Model != "m2" {
		t.Fatalf("%+v", c.Model)
	}
	// bad approval and bad url are refused and change nothing
	if rr := gateDo(t, srv, http.MethodPut, "/api/agent/config", map[string]any{"approval": "yolo"}); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := gateDo(t, srv, http.MethodPut, "/api/agent/config", map[string]any{"baseURL": "ftp://x"}); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	// test uses the stored settings layered with the body
	var seen agent.Config
	srv.agent.SetModelFactory(func(c agent.Config) agent.Model {
		seen = c
		return &scriptModel{steps: []step{func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
			if c.APIKey == "bad" {
				return nil, &provider.Error{Code: provider.CodeAuth, Message: "Key 无效或无权限", Hint: "请在模型设置里检查 Key"}
			}
			return &provider.Response{Content: "ok"}, nil
		}}}
	})
	rr = gateDo(t, srv, http.MethodPost, "/api/agent/config/test", nil)
	if rr.Code != 200 || strings.TrimSpace(rr.Body.String()) != `{"ok":true}` || seen.APIKey != "sk-very-secret" {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	rr = gateDo(t, srv, http.MethodPost, "/api/agent/config/test", map[string]any{"apiKey": "bad"})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"code":"model_auth"`) || strings.Contains(rr.Body.String(), "sk-very") {
		t.Fatalf("%s", rr.Body.String())
	}
	if c := srv.agent.Config().Get(); c.APIKey != "sk-very-secret" {
		t.Fatal("test saved the key")
	}
	// empty string clears the key
	gateDo(t, srv, http.MethodPut, "/api/agent/config", map[string]any{"apiKey": ""})
	if m := get(); m["hasKey"] != false {
		t.Fatal("key not cleared")
	}
	// it survives a restart
	_ = srv.Shutdown(context.Background())
	srv2 := toolServer(t, dir)
	if c := srv2.agent.Config().Get(); c.Model != "m2" || c.Approval != "auto" || c.APIKey != "" {
		t.Fatalf("%+v", c)
	}
}

// Several saved services, one in use; keys never come back; a new service is tested without
// any saved key.
func TestAgentServicesAPI(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	call := func(method, path string, body any) map[string]any {
		t.Helper()
		rr := gateDo(t, srv, method, path, body)
		if strings.Contains(rr.Body.String(), "sk-one") || strings.Contains(rr.Body.String(), "sk-two") || strings.Contains(rr.Body.String(), `"apiKey"`) {
			t.Fatalf("key returned: %s", rr.Body.String())
		}
		var m map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &m)
		m["_code"] = float64(rr.Code)
		return m
	}
	services := func(m map[string]any) []map[string]any {
		var out []map[string]any
		for _, v := range m["services"].([]any) {
			out = append(out, v.(map[string]any))
		}
		return out
	}
	// create two; each save puts it in use
	a := call(http.MethodPost, "/api/agent/services", map[string]any{"baseURL": "https://one.example.com/v1", "model": "m1", "apiKey": "sk-one"})
	if a["_code"] != 200.0 || a["id"] == "" || a["active"] != a["id"] || a["model"] != "m1" || a["hasKey"] != true {
		t.Fatalf("%v", a)
	}
	idA := a["id"].(string)
	b := call(http.MethodPost, "/api/agent/services", map[string]any{"baseURL": "http://127.0.0.1:11434/v1", "model": "qwen3"})
	idB := b["id"].(string)
	if b["active"] != idB || b["hasKey"] != false || len(services(b)) != 2 {
		t.Fatalf("%v", b)
	}
	if c := srv.agent.Config().Get(); c.Model != "qwen3" || c.APIKey != "" {
		t.Fatalf("runtime sees %+v", c)
	}
	// switch back: the runtime gets A's key again
	m := call(http.MethodPost, "/api/agent/services/"+idA+"/activate", nil)
	if m["active"] != idA || m["model"] != "m1" {
		t.Fatalf("%v", m)
	}
	if c := srv.agent.Config().Get(); c.APIKey != "sk-one" || c.BaseURL != "https://one.example.com/v1" {
		t.Fatalf("%+v", c.BaseURL)
	}
	// edit B without activating; an empty key keeps none, a new key is set, clearKey removes it
	m = call(http.MethodPut, "/api/agent/services/"+idB, map[string]any{"model": "qwen3:8b", "apiKey": "", "activate": false})
	if m["active"] != idA || services(m)[1]["model"] != "qwen3:8b" {
		t.Fatalf("%v", m)
	}
	call(http.MethodPut, "/api/agent/services/"+idB, map[string]any{"apiKey": "sk-two", "activate": false})
	if v, _ := srv.agent.Config().Get().Service(idB); v.APIKey != "sk-two" {
		t.Fatal("key not set")
	}
	call(http.MethodPut, "/api/agent/services/"+idB, map[string]any{"clearKey": true, "activate": false})
	if v, _ := srv.agent.Config().Get().Service(idB); v.APIKey != "" {
		t.Fatal("key not cleared")
	}
	// bad input changes nothing
	if m := call(http.MethodPost, "/api/agent/services", map[string]any{"baseURL": "http://remote.example.com/v1", "model": "x"}); m["_code"] != 400.0 {
		t.Fatalf("%v", m)
	}
	if m := call(http.MethodPost, "/api/agent/services", map[string]any{"baseURL": "https://x.example.com"}); m["_code"] != 400.0 {
		t.Fatalf("%v", m)
	}
	if m := call(http.MethodPut, "/api/agent/services/nope", map[string]any{"model": "x"}); m["_code"] != 404.0 {
		t.Fatalf("%v", m)
	}
	// test: a new service never borrows the active service's key; a saved one uses its own
	var seen agent.Config
	srv.agent.SetModelFactory(func(c agent.Config) agent.Model {
		seen = c
		return &scriptModel{steps: []step{func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "ok"}, nil
		}}}
	})
	call(http.MethodPost, "/api/agent/config/test", map[string]any{"new": true, "baseURL": "https://three.example.com/v1", "model": "m3"})
	if seen.APIKey != "" || seen.BaseURL != "https://three.example.com/v1" {
		t.Fatalf("new service tested with %q at %s", seen.APIKey, seen.BaseURL)
	}
	call(http.MethodPut, "/api/agent/services/"+idB, map[string]any{"apiKey": "sk-two", "activate": false})
	call(http.MethodPost, "/api/agent/config/test", map[string]any{"serviceId": idB})
	if seen.APIKey != "sk-two" || seen.Model != "qwen3:8b" {
		t.Fatalf("saved service tested with %+v", seen.Model)
	}
	// deleting the active service puts the remaining one in use; deleting the last leaves nothing
	m = call(http.MethodDelete, "/api/agent/services/"+idA, nil)
	if m["active"] != idB || len(services(m)) != 1 || m["model"] != "qwen3:8b" {
		t.Fatalf("%v", m)
	}
	m = call(http.MethodDelete, "/api/agent/services/"+idB, nil)
	if m["active"] != "" || len(services(m)) != 0 || srv.agent.Config().Get().Configured() {
		t.Fatalf("%v", m)
	}
}

func TestToolSongsEndpoint(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	ref := seedRef(srv, "q9", true)
	rr := gateDo(t, srv, http.MethodPost, "/api/tools/songs", map[string]any{"song_refs": []string{ref, "s_aaaaaaaaaaaa"}})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var m struct {
		OK    bool             `json:"ok"`
		Songs []map[string]any `json:"songs"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	if !m.OK || len(m.Songs) != 2 || m.Songs[0]["id"] != "q9" || m.Songs[0]["source"] != "qq" || m.Songs[1] != nil {
		t.Fatalf("%s", rr.Body.String())
	}
	if rr := gateDo(t, srv, http.MethodPost, "/api/tools/songs", "{bad"); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	// from the window (Origin) too
	req := httptest.NewRequest(http.MethodPost, "/api/tools/songs", strings.NewReader(`{"song_refs":["`+ref+`"]}`))
	req.Header.Set("X-Token", "t")
	req.Header.Set("Origin", "http://localhost:1420")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"q9"`) {
		t.Fatal(w.Body.String())
	}
}

func TestConfirmedSkipsWindowConfirm(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	refs := make([]any, 12)
	for i := range refs {
		refs[i] = seedRef(srv, "c"+itoa(i), false)
	}
	args := map[string]any{"song_refs": refs}
	// No window is open. Without chat approval the batch needs the window → ui_offline.
	for _, c := range []tools.Caller{
		{Source: tools.SourceApp},
		{Source: tools.SourceMCP, Confirmed: true}, // only app may skip
	} {
		if c.Source == tools.SourceMCP {
			enableDownloadMCP(t, srv, true)
		}
		_, terr := srv.toolReg.Invoke(context.Background(), c, "download_songs", args)
		if terr == nil || terr.Code != tools.CodeUIOffline {
			t.Fatalf("%+v: %v", c, terr)
		}
	}
	res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceApp, Confirmed: true}, "download_songs", args)
	if terr != nil {
		t.Fatal(terr)
	}
	if rows := res.(map[string]any)["results"].([]mcpDownloadRow); len(rows) != 12 {
		t.Fatalf("%v", res)
	}

	// delete_playlist: confirmed:true reaches the window only for app + Confirmed
	e := &agentEnv{srv: srv, ts: httptest.NewServer(srv.Handler())}
	t.Cleanup(e.ts.Close)
	win := e.openWindow(t)
	for _, c := range []tools.Caller{{Source: tools.SourceApp}, {Source: tools.SourceMCP, Confirmed: true}, {Source: tools.SourceApp, Confirmed: true}} {
		if _, terr := srv.toolReg.Invoke(context.Background(), c, "delete_playlist", map[string]any{"playlist_id": "p1"}); terr != nil {
			t.Fatal(terr)
		}
	}
	ops := win.ops()
	if len(ops) != 3 || ops[0].Args["confirmed"] != nil || ops[1].Args["confirmed"] != nil || ops[2].Args["confirmed"] != true {
		t.Fatalf("%+v", ops)
	}
}

// The real provider client against a fake OpenAI-compatible server: one tool
// call streamed in fragments, then a text answer.
func TestAgentRealProviderEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	var toolCount []int
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
			Tools    []any            `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		toolCount = append(toolCount, len(req.Tools))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		sawTool := false
		for _, m := range req.Messages {
			if m["role"] == "tool" {
				sawTool = true
			}
		}
		var lines []string
		if !sawTool {
			lines = []string{
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_x","type":"function","function":{"name":"search_songs","arguments":"{\"que"}}]},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ry\":\"晴天\"}"}}]},"finish_reason":"tool_calls"}]}`,
			}
		} else {
			lines = []string{
				`{"choices":[{"index":0,"delta":{"reasoning_content":"内部思考"},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"content":"找到了晴天。"},"finish_reason":"stop"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`,
			}
		}
		for _, l := range lines {
			_, _ = w.Write([]byte("data: " + l + "\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer fake.Close()

	srv := toolServer(t, t.TempDir())
	if err := srv.agent.Config().Put(agent.Config{BaseURL: fake.URL + "/v1", APIKey: "sk-e2e", Model: "m", Approval: agent.ApprovalAsk}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	e := &agentEnv{srv: srv, ts: ts}
	sid := e.newSession(t)
	evs := e.send(t, sid, "搜晴天", nil)
	if got := types(evs); got != "tool_call,tool_result,text,done" {
		t.Fatalf("%s", got)
	}
	if find(evs, "tool_call")[0]["arguments"].(map[string]any)["query"] != "晴天" || find(evs, "tool_result")[0]["ok"] != true {
		t.Fatalf("%v", evs)
	}
	all, _ := json.Marshal(evs)
	if strings.Contains(string(all), "内部思考") {
		t.Fatal("reasoning leaked")
	}
	if u := find(evs, "done")[0]["usage"].(map[string]any); u["total_tokens"] != float64(105) {
		t.Fatalf("%v", u)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auths) != 2 || auths[0] != "Bearer sk-e2e" || toolCount[0] != 33 {
		t.Fatalf("%v %v", auths, toolCount)
	}
}
