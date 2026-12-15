package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// D-32: a tool that panics must not take the sidecar down; the call becomes an
// internal error and the turn goes on.
func TestAgentToolPanicRecovered(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.srv.toolReg.MustRegister(tools.Tool{
		Name: "boom_tool", Description: "panics", Risk: tools.RiskRead,
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
		Call: func(context.Context, map[string]any) (any, error) {
			var m map[string]int
			m["x"] = 1 // nil map write: a real panic
			return nil, nil
		},
	})
	e.model.steps = []step{modelCalls("boom_tool", fixed("{}")), say("工具出错了")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "试试", nil)
	if got := types(evs); got != "tool_call,tool_result,text,done" {
		t.Fatalf("events %s", got)
	}
	res := find(evs, "tool_result")[0]
	if res["ok"] != false || res["error"].(map[string]any)["code"] != tools.CodeInternal {
		t.Fatalf("result %v", res)
	}
	// The same call over HTTP (another source path) is also contained.
	code, m := e.do(t, http.MethodPost, "/api/tools/call", map[string]any{"name": "boom_tool", "source": "app"})
	if code != 200 || m["ok"] != false || m["error"].(map[string]any)["code"] != tools.CodeInternal {
		t.Fatalf("http %d %v", code, m)
	}
}

// D-32: a panic in the turn itself (here, inside the model) ends that turn with
// an error event and frees the session for the next message.
func TestAgentTurnPanicRecovered(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.model.steps = []step{func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
		panic("boom")
	}, say("又好了")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "第一句", nil)
	last := evs[len(evs)-1]
	if last["type"] != "error" || last["code"] != "internal" || last["message"] != "助手内部出错，已停止本轮" {
		t.Fatalf("last %v", last)
	}
	waitIdle(t, e, sid)
	evs = e.send(t, sid, "第二句", nil)
	if evs[len(evs)-1]["type"] != "done" {
		t.Fatalf("second turn %s", types(evs))
	}
}

// D-33: a process killed between storing the assistant's tool_calls and their
// results leaves orphans. The next request fills them in, and the session view
// shows them as cancelled.
func TestOrphanToolCallsRepaired(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	sid := e.newSession(t)
	db := e.srv.db
	for _, row := range []struct{ role, payload string }{
		{"user", `{"role":"user","content":"找歌"}`},
		{"assistant", `{"role":"assistant","content":null,"tool_calls":[` +
			`{"id":"c1","type":"function","function":{"name":"search_songs","arguments":"{\"query\":\"晴天\"}"}},` +
			`{"id":"c2","type":"function","function":{"name":"search_songs","arguments":"{\"query\":\"七里香\"}"}}]}`},
		{"tool", `{"role":"tool","tool_call_id":"c1","content":"{}","ui":{"name":"search_songs","ok":true}}`},
	} {
		if _, err := db.AppendAgentMessage(sid, row.role, []byte(row.payload)); err != nil {
			t.Fatal(err)
		}
	}

	// The session view: c2 is a cancelled step.
	msgs := messages(t, e.session(t, sid))
	var c2 map[string]any
	for _, m := range msgs {
		if m["role"] == "tool" && m["id"] == "c2" {
			c2 = m
		}
	}
	if c2 == nil || c2["cancelled"] != true || c2["ok"] != false || c2["name"] != "search_songs" {
		t.Fatalf("ui c2 %v (all %v)", c2, msgs)
	}

	// The model request: every tool_call has a result right after its round.
	e.send(t, sid, "继续", nil)
	req := e.model.requests()[0]
	var seq []string
	for _, m := range req.Messages {
		switch {
		case m.Role == "tool":
			seq = append(seq, "tool:"+m.ToolCallID)
			if m.ToolCallID == "c2" && !strings.Contains(m.Text(), "这次调用没有完成（应用在执行中退出）") {
				t.Fatalf("c2 text %q", m.Text())
			}
		case len(m.ToolCalls) > 0:
			seq = append(seq, "calls")
		default:
			seq = append(seq, m.Role)
		}
	}
	if got := strings.Join(seq, ","); got != "system,user,calls,tool:c1,tool:c2,user" {
		t.Fatalf("request %s", got)
	}
	// The stored rows are left as they were.
	rows, _ := db.AgentMessages(sid)
	if len(rows) != 5 { // 3 above + 继续 + 好了
		t.Fatalf("rows %d", len(rows))
	}
}

// F3: in auto mode, splitting a big download into batches of ≤10 must not
// avoid approval: once the turn's downloads would pass 10 songs, every
// download_songs asks. Rejected calls do not count.
func TestAgentAutoDownloadCumulative(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	var got []int
	e.srv.toolReg.MustRegister(tools.Tool{
		Name: "fake_download", Description: "d", Risk: tools.RiskDownload,
		Schema: map[string]any{"type": "object", "required": []any{"song_refs"}, "properties": map[string]any{
			"song_refs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}},
		Call: func(_ context.Context, args map[string]any) (any, error) {
			got = append(got, len(args["song_refs"].([]any)))
			return map[string]any{"queued": len(args["song_refs"].([]any))}, nil
		},
	})
	refs := func(n int) string {
		var r []string
		for i := 0; i < n; i++ {
			r = append(r, `"s_aaaaaaaaaaa`+string(rune('a'+i))+`"`)
		}
		return `{"song_refs":[` + strings.Join(r, ",") + `]}`
	}
	e.model.steps = []step{
		modelCalls("fake_download", fixed(refs(6))),
		modelCalls("fake_download", fixed(refs(6))), // 12 > 10: asks; rejected
		modelCalls("fake_download", fixed(refs(4))), // 6+4 = 10: no
		modelCalls("fake_download", fixed(refs(1))), // 11: asks; approved
		say("好了"),
	}
	sid := e.newSession(t)
	var asked []int
	n := 0
	e.send(t, sid, "下载", func(m ev) {
		switch m["type"] {
		case "tool_call":
			n++
		case "approval":
			asked = append(asked, n)
			e.approve(t, sid, m["id"].(string), n == 4)
		}
	})
	if len(asked) != 2 || asked[0] != 2 || asked[1] != 4 {
		t.Fatalf("approvals at calls %v", asked)
	}
	if len(got) != 3 || got[0] != 6 || got[1] != 4 || got[2] != 1 {
		t.Fatalf("ran %v", got)
	}
}

// F4: at most MaxTurns turns run at once across sessions; the next is 429 busy.
func TestAgentGlobalTurnLimit(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	release := make(chan struct{})
	e.model.after = func(ctx context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &provider.Response{Content: "好", FinishReason: "stop"}, nil
	}
	var sids []string
	for i := 0; i < agent.DefaultMaxTurns+1; i++ {
		sids = append(sids, e.newSession(t))
	}
	done := make(chan struct{}, agent.DefaultMaxTurns)
	for _, sid := range sids[:agent.DefaultMaxTurns] {
		go func(sid string) {
			raw := `{"text":"hi"}`
			req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/agent/sessions/"+sid+"/messages", strings.NewReader(raw))
			req.Header.Set("X-Token", "t")
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_, _ = readAll(resp)
				resp.Body.Close()
			}
			done <- struct{}{}
		}(sid)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		n := 0
		for _, sid := range sids[:agent.DefaultMaxTurns] {
			if e.srv.agent.Turn(sid) != nil {
				n++
			}
		}
		if n == agent.DefaultMaxTurns {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d turns started", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sids[agent.DefaultMaxTurns]+"/messages", map[string]any{"text": "hi"})
	errObj, _ := m["error"].(map[string]any)
	if code != http.StatusTooManyRequests || errObj["code"] != agent.CodeBusy || errObj["message"] != "同时进行的对话太多，请稍后" {
		t.Fatalf("4th turn %d %v", code, m)
	}
	close(release)
	for i := 0; i < agent.DefaultMaxTurns; i++ {
		<-done
	}
	for _, sid := range sids {
		waitIdle(t, e, sid)
	}
	// Freed: the 4th goes through now.
	if evs := e.send(t, sids[agent.DefaultMaxTurns], "hi", nil); evs[len(evs)-1]["type"] != "done" {
		t.Fatalf("after release %s", types(evs))
	}
}

// F5: a plain-http model endpoint is only allowed on loopback (Ollama and other
// local models); elsewhere the key would travel in clear text.
func TestAgentBaseURLScheme(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	for u, ok := range map[string]bool{
		"https://api.deepseek.com":     true,
		"http://127.0.0.1:11434/v1":    true,
		"http://localhost:11434/v1":    true,
		"http://[::1]:11434/v1":        true,
		"http://api.example.com/v1":    false,
		"http://192.168.1.5:8080/v1":   false,
		"http://localhost.evil.com/v1": false,
	} {
		code, m := e.do(t, http.MethodPut, "/api/agent/config", map[string]any{"baseURL": u, "model": "m"})
		if ok && code != 200 {
			t.Fatalf("put %s: %d %v", u, code, m)
		}
		if !ok {
			errObj, _ := m["error"].(map[string]any)
			if code != 400 || errObj["message"] != "请使用 https 地址" {
				t.Fatalf("put %s: %d %v", u, code, m)
			}
			code, m = e.do(t, http.MethodPost, "/api/agent/config/test", map[string]any{"baseURL": u, "model": "m"})
			// Like every other failed test, 200 with ok false (the form shows the error).
			errObj, _ = m["error"].(map[string]any)
			if code != 200 || m["ok"] == true || errObj["message"] != "请使用 https 地址" {
				t.Fatalf("test %s: %d %v", u, code, m)
			}
		}
	}
}
