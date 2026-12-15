package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
)

// silentWindow subscribes to agent commands and never answers them: the
// command reaches a window, but no ack comes back.
type silentWindow struct {
	mu   sync.Mutex
	cmds []windowCmd
}

func (w *silentWindow) got() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.cmds)
}

func (e *agentEnv) openSilentWindow(t *testing.T) *silentWindow {
	t.Helper()
	win := &silentWindow{}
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
				var cmd windowCmd
				_ = json.Unmarshal([]byte(data), &cmd)
				win.mu.Lock()
				win.cmds = append(win.cmds, cmd)
				win.mu.Unlock()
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

func assistantCalls(req provider.Request) []provider.ToolCall {
	var out []provider.ToolCall
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			out = append(out, m.ToolCalls...)
		}
	}
	return out
}

// D-38: a reply cut off by the output limit (finish_reason "length") may carry
// tool calls with incomplete arguments. None of them may run, and a call whose
// arguments are not valid JSON must not be replayed as such.
func TestD38TruncatedToolCallsAreNotRun(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	win := e.openWindow(t)
	e.model.steps = []step{
		func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
			return &provider.Response{FinishReason: "length", ToolCalls: []provider.ToolCall{
				{ID: "call_t1", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{"name":"夜跑"}`}},
				{ID: "call_t2", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{"name":"夜`}},
			}}, nil
		},
		say("好"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个夜跑歌单", nil)
	if ops := win.ops(); len(ops) != 0 {
		t.Fatalf("a truncated reply ran tools: %+v", ops)
	}
	for _, id := range []string{"call_t1", "call_t2"} {
		r := toolResultForCall(evs, id)
		if r == nil || r["ok"] != false || r["error"].(map[string]any)["code"] != agent.CodeTruncated {
			t.Fatalf("%s: %v", id, r)
		}
	}
	reqs := e.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	args := map[string]string{}
	for _, c := range assistantCalls(reqs[1]) {
		args[c.ID] = c.Function.Arguments
	}
	if args["call_t1"] != `{"name":"夜跑"}` || args["call_t2"] != "{}" {
		t.Fatalf("replayed arguments %v", args)
	}
}

// D-38: a text reply cut off by the output limit says so when the turn ends.
func TestD38TruncatedTextSaysSo(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.model.steps = []step{func(_ context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
		onText("这是一段很长的")
		return &provider.Response{Content: "这是一段很长的", FinishReason: "length"}, nil
	}}
	sid := e.newSession(t)
	evs := e.send(t, sid, "讲讲", nil)
	last := evs[len(evs)-1]
	if last["type"] != "done" || !strings.Contains(last["notice"].(string), "截断") {
		t.Fatalf("%v", last)
	}
}

// D-39: a command the window received but never acknowledged may have run. When
// the turn is cancelled meanwhile, the model must not be told it did not run.
func TestD39CancelAfterDispatchIsNotNotRun(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	win := e.openSilentWindow(t)
	e.model.steps = []step{modelCalls("create_playlist", fixed(`{"name":"夜跑"}`)), say("好")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "建个夜跑歌单", func(m ev) {
		if m["type"] != "tool_call" {
			return
		}
		go func() {
			deadline := time.Now().Add(3 * time.Second)
			for win.got() == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil)
		}()
	})
	if win.got() != 1 {
		t.Fatalf("window got %d commands", win.got())
	}
	var res ev
	for _, r := range find(evs, "tool_result") {
		res = r
	}
	if res == nil {
		t.Fatalf("no tool result: %v", evs)
	}
	msg := res["error"].(map[string]any)["message"].(string)
	if strings.Contains(msg, "没有执行") || !strings.Contains(msg, "可能已经执行") {
		t.Fatalf("message %q", msg)
	}
}

// D-39: a command that timed out waiting for the window says it may have run.
func TestD39TimeoutSaysMayHaveRun(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.openSilentWindow(t)
	_, err := e.srv.dispatchToUI(context.Background(), "playlist.create", map[string]any{"name": "x"}, 30*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "可能已经执行") {
		t.Fatalf("%v", err)
	}
}

func fail(status int, body string) step {
	return func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
		return nil, provider.ErrFor(status, body)
	}
}

// D-40: a passing failure (5xx, plain 429) is retried before any text was shown.
func TestD40TransientFailureIsRetried(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.RetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	e.model.steps = []step{fail(503, "overloaded"), fail(429, "rate limit reached"), say("好了")}
	sid := e.newSession(t)
	evs := e.send(t, sid, "hi", nil)
	if got := types(evs); got != "retry,retry,text,done" {
		t.Fatalf("%s", got)
	}
	r := find(evs, "retry")[0]
	if r["attempt"] != float64(1) || r["code"] != provider.CodeServer || !strings.Contains(r["message"].(string), "自动重试（1/2）") {
		t.Fatalf("%v", r)
	}
	if n := len(e.model.requests()); n != 3 {
		t.Fatalf("requests %d", n)
	}
	// the attempts are kept on the record, not shown to the model
	waitIdle(t, e, sid)
	rows, _ := e.srv.db.AgentMessages(sid)
	if !strings.Contains(string(rows[len(rows)-1].Payload), `"attempts":[{"code":"model_server"`) {
		t.Fatalf("%s", rows[len(rows)-1].Payload)
	}
}

// D-40: balance or quota errors fail at once with their own message.
func TestD40QuotaIsNotRetried(t *testing.T) {
	for _, s := range []step{fail(402, `{"error":{"message":"Insufficient Balance"}}`), fail(429, `{"error":{"code":"insufficient_quota"}}`)} {
		e := newAgentEnv(t, agent.ApprovalAsk)
		e.srv.agent.RetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
		e.model.steps = []step{s}
		sid := e.newSession(t)
		evs := e.send(t, sid, "hi", nil)
		last := evs[len(evs)-1]
		if last["type"] != "error" || last["code"] != provider.CodeQuota || !strings.Contains(last["message"].(string), "余额") {
			t.Fatalf("%v", last)
		}
		if n := len(e.model.requests()); n != 1 || len(find(evs, "retry")) != 0 {
			t.Fatalf("requests %d, events %s", n, types(evs))
		}
	}
}

// D-40: after text reached the user a failure is not retried (the text would repeat), and
// the retries stop at the configured count.
func TestD40NoRetryAfterTextAndBounded(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.RetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	e.model.steps = []step{func(_ context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
		onText("说到一半")
		return nil, provider.ErrFor(502, "bad gateway")
	}}
	sid := e.newSession(t)
	evs := e.send(t, sid, "hi", nil)
	if n := len(e.model.requests()); n != 1 || evs[len(evs)-1]["code"] != provider.CodeServer {
		t.Fatalf("requests %d %v", n, evs[len(evs)-1])
	}

	e2 := newAgentEnv(t, agent.ApprovalAsk)
	e2.srv.agent.RetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	e2.model.after = fail(503, "down")
	evs = e2.send(t, e2.newSession(t), "hi", nil)
	if n := len(e2.model.requests()); n != 3 || types(evs) != "retry,retry,error" {
		t.Fatalf("requests %d %s", n, types(evs))
	}
}

// D-40: stopping during the wait before a retry ends the turn as cancelled.
func TestD40CancelDuringRetryWait(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.RetryDelays = []time.Duration{5 * time.Second}
	e.model.after = fail(503, "down")
	sid := e.newSession(t)
	start := time.Now()
	evs := e.send(t, sid, "hi", func(m ev) {
		if m["type"] == "retry" {
			e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil)
		}
	})
	if evs[len(evs)-1]["code"] != agent.CodeCancelled || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", evs[len(evs)-1], time.Since(start))
	}
}
