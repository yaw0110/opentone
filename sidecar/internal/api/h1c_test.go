package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
)

// gate holds a scripted model step until the test lets it go, and says when the step began. While
// a step waits the turn is running, so the test can send messages into it.
type gate struct {
	entered chan struct{}
	open    chan struct{}
	once    sync.Once
	rel     sync.Once
}

func newGate() *gate { return &gate{entered: make(chan struct{}), open: make(chan struct{})} }

func (g *gate) release() { g.rel.Do(func() { close(g.open) }) }

func (g *gate) then(inner step) step {
	return func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.open:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return inner(ctx, req, onText)
	}
}

type postResult struct {
	code int
	body map[string]any
}

// intoTurn is what happened while a gated step waited: the answers to the messages posted into
// the running turn, and the session as a window that reopened then would see it.
type intoTurn struct {
	posts   []postResult
	session map[string]any
	// withdrawn: the answer of DELETE …/pending, when the test asked for it.
	withdrawn *postResult
}

// intoTurn waits until the gated step has begun, posts the messages one after another into the
// running turn, optionally withdraws, and then lets the step go.
func (e *agentEnv) intoTurn(t *testing.T, g *gate, sid string, withdraw bool, texts ...string) <-chan *intoTurn {
	out := make(chan *intoTurn, 1)
	go func() {
		select {
		case <-g.entered:
		case <-time.After(5 * time.Second):
			g.release()
			out <- nil
			return
		}
		res := &intoTurn{}
		for _, text := range texts {
			code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": text})
			res.posts = append(res.posts, postResult{code, m})
		}
		_, res.session = e.do(t, http.MethodGet, "/api/agent/sessions/"+sid, nil)
		if withdraw {
			code, m := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid+"/pending", nil)
			res.withdrawn = &postResult{code, m}
		}
		g.release()
		out <- res
	}()
	return out
}

func wait(t *testing.T, ch <-chan *intoTurn) *intoTurn {
	t.Helper()
	select {
	case r := <-ch:
		if r == nil {
			t.Fatal("the model step never began")
		}
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no answer from the posting goroutine")
	}
	return nil
}

// follow reads the running turn's events from its first one to its end.
func (e *agentEnv) follow(t *testing.T, sid string) []ev {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, e.ts.URL+"/api/agent/sessions/"+sid+"/events", nil)
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("follow %d", resp.StatusCode)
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
	}
	return out
}

func lastMsg(req provider.Request) provider.Message { return req.Messages[len(req.Messages)-1] }

// reqHasUser reports whether any user message of the request has exactly this text.
func reqHasUser(req provider.Request, text string) bool {
	for _, m := range req.Messages {
		if m.Role == "user" && m.Text() == text {
			return true
		}
	}
	return false
}

func sameMessages(t *testing.T, a, b []provider.Message) {
	t.Helper()
	for i := range a {
		ja, _ := json.Marshal(a[i])
		jb, _ := json.Marshal(b[i])
		if string(ja) != string(jb) {
			t.Fatalf("message %d changed:\n%s\n%s", i, ja, jb)
		}
	}
}

// P4: a message sent while the turn runs is queued (202), shows in the session, and the model gets
// it as the last message of its next request, after everything the first request carried.
func TestH1cQueuedInputReachesNextRound(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	g := newGate()
	e.model.steps = []step{g.then(modelCalls("search_songs", fixed(`{"query":"晴天"}`))), say("好的，只要现场版。")}
	sid := e.newSession(t)
	into := e.intoTurn(t, g, sid, false, "只要现场版")
	evs := e.send(t, sid, "找几首晴天", nil)
	r := wait(t, into)

	if p := r.posts[0]; p.code != 202 || p.body["queued"] != true || p.body["text"] != "只要现场版" {
		t.Fatalf("post %+v", p)
	}
	if r.session["running"] != true || r.session["queued"] != "只要现场版" {
		t.Fatalf("session during the turn: running %v queued %v", r.session["running"], r.session["queued"])
	}
	if got := types(evs); got != "tool_call,tool_result,user,text,done" {
		t.Fatalf("events %s", got)
	}
	if u := find(evs, "user")[0]; u["text"] != "只要现场版" {
		t.Fatalf("user event %v", u)
	}
	if d := find(evs, "done")[0]; d["reason"] != "completed" || d["next"] != nil {
		t.Fatalf("done %v", d)
	}
	reqs := e.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	// append only: the second request starts with the whole first one, then the assistant call and its
	// result, and the user's line last
	n := len(reqs[0].Messages)
	if len(reqs[1].Messages) != n+3 {
		t.Fatalf("second request has %d messages, first %d", len(reqs[1].Messages), n)
	}
	sameMessages(t, reqs[0].Messages, reqs[1].Messages[:n])
	if m := lastMsg(reqs[1]); m.Role != "user" || m.Text() != "只要现场版" {
		t.Fatalf("last message %+v", m)
	}
	if reqHasUser(reqs[0], "只要现场版") {
		t.Fatal("the first request already had it")
	}
	// stored as a user message that did not start the turn; the queue is empty again
	waitIdle(t, e, sid)
	s := e.session(t, sid)
	msgs := messages(t, s)
	var roles []string
	for _, m := range msgs {
		roles = append(roles, m["role"].(string))
	}
	if strings.Join(roles, ",") != "user,assistant,tool,user,assistant" {
		t.Fatalf("roles %v", roles)
	}
	if msgs[3]["queued"] != true || msgs[0]["queued"] != nil {
		t.Fatalf("queued flags %v %v", msgs[0], msgs[3])
	}
	if s["queued"] != nil || s["running"] != false {
		t.Fatalf("session after: %v %v", s["running"], s["queued"])
	}
}

// Several messages during one turn become one queued text, lines joined.
func TestH1cQueuedInputIsMerged(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	g := newGate()
	e.model.steps = []step{g.then(modelCalls("search_songs", fixed(`{"query":"晴天"}`))), say("好")}
	sid := e.newSession(t)
	into := e.intoTurn(t, g, sid, false, "甲", "乙", "丙")
	evs := e.send(t, sid, "找歌", nil)
	r := wait(t, into)
	if r.posts[1].body["text"] != "甲\n乙" || r.posts[2].body["text"] != "甲\n乙\n丙" || r.session["queued"] != "甲\n乙\n丙" {
		t.Fatalf("posts %+v session %v", r.posts, r.session["queued"])
	}
	if got := len(find(evs, "user")); got != 1 {
		t.Fatalf("%d user events", got)
	}
	reqs := e.model.requests()
	if m := lastMsg(reqs[1]); m.Text() != "甲\n乙\n丙" {
		t.Fatalf("last %q", m.Text())
	}
}

// A withdrawn message never reaches the model.
func TestH1cWithdrawnInputDoesNotAppear(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	g := newGate()
	e.model.steps = []step{g.then(modelCalls("search_songs", fixed(`{"query":"晴天"}`))), say("好")}
	sid := e.newSession(t)
	into := e.intoTurn(t, g, sid, true, "算了别搜了")
	evs := e.send(t, sid, "找歌", nil)
	r := wait(t, into)
	if r.withdrawn == nil || r.withdrawn.code != 200 || r.withdrawn.body["text"] != "算了别搜了" {
		t.Fatalf("withdraw %+v", r.withdrawn)
	}
	if got := types(evs); got != "tool_call,tool_result,text,done" {
		t.Fatalf("events %s", got)
	}
	for i, req := range e.model.requests() {
		if reqHasUser(req, "算了别搜了") {
			t.Fatalf("request %d has the withdrawn text", i)
		}
	}
	waitIdle(t, e, sid)
	if n := len(e.model.requests()); n != 2 {
		t.Fatalf("requests %d: a withdrawn message started a turn", n)
	}
	// nothing running: nothing to withdraw
	if code, m := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid+"/pending", nil); code != 404 || m["error"].(map[string]any)["code"] != "no_turn" {
		t.Fatalf("withdraw when idle %d %v", code, m)
	}
}

// Input still queued when the turn ends starts the next turn at once, with its own step budget, and
// the old turn's end says so. A wrap-up round does not take the input (it has fixed instructions).
func TestH1cQueuedInputStartsNextTurnAndResetsBudget(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.srv.agent.MaxRounds = 1
	g1, g2 := newGate(), newGate()
	e.model.steps = []step{
		g1.then(modelCalls("search_songs", fixed(`{"query":"晴天"}`))), // turn 1, round 1: uses the only round
		say("先到这里。"), // turn 1, wrap-up round: the queued text must not be taken here
		g2.then(modelCalls("search_songs", fixed(`{"query":"七里香"}`))), // turn 2, round 1: allowed again
		say("找到了。"),
	}
	sid := e.newSession(t)
	into := e.intoTurn(t, g1, sid, false, "再找七里香")
	evs := e.send(t, sid, "找晴天", nil)
	r := wait(t, into)
	if r.posts[0].code != 202 {
		t.Fatalf("post %+v", r.posts[0])
	}
	done := evs[len(evs)-1]
	if done["type"] != "done" || done["next"] != true || done["text"] != "再找七里香" || done["reason"] != "limit" {
		t.Fatalf("end of turn 1: %v", done)
	}
	if len(find(evs, "user")) != 0 {
		t.Fatalf("a wrap-up round took the queued input: %s", types(evs))
	}
	reqs := e.model.requests()
	if len(reqs) < 2 || reqHasUser(reqs[1], "再找七里香") {
		t.Fatalf("wrap-up request carried the queued text (%d requests)", len(reqs))
	}

	// the next turn is already registered: follow it from its first event
	if e.srv.agent.Turn(sid) == nil {
		t.Fatal("no turn running after done with next")
	}
	g2.release()
	evs2 := e.follow(t, sid)
	if got := types(evs2); got != "tool_call,tool_result,text,done" {
		t.Fatalf("turn 2 events %s", got)
	}
	if res := find(evs2, "tool_result")[0]; res["ok"] != true {
		t.Fatalf("a fresh budget should allow the call: %v", res)
	}
	if d := evs2[len(evs2)-1]; d["next"] != nil || d["reason"] != "limit" {
		t.Fatalf("end of turn 2: %v", d)
	}
	reqs = e.model.requests()
	third := reqs[2]
	if m := lastMsg(third); m.Role != "user" || m.Text() != "再找七里香" {
		t.Fatalf("turn 2 starts with %+v", m)
	}
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	// the message that started turn 2 is an ordinary user message, not a queued one
	for _, m := range msgs {
		if m["role"] == "user" && m["queued"] != nil {
			t.Fatalf("%v", m)
		}
	}
}

// While an approval waits the queue is not taken; it is handed over once the call has run.
func TestH1cApprovalWaitDoesNotConsume(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.openWindow(t)
	e.model.steps = []step{
		modelCalls("create_playlist", fixed(`{"name":"夜跑"}`)),
		say("建好了"),
	}
	sid := e.newSession(t)
	var asked bool
	evs := e.send(t, sid, "建个夜跑歌单", func(m ev) {
		if m["type"] != "approval" || asked {
			return
		}
		asked = true
		code, body := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "再加一首晴天"})
		if code != 202 || body["text"] != "再加一首晴天" {
			t.Errorf("post during approval %d %v", code, body)
		}
		time.Sleep(60 * time.Millisecond)
		if n := len(e.model.requests()); n != 1 {
			t.Errorf("the model was called %d times while the approval waited", n)
		}
		if q := e.session(t, sid)["queued"]; q != "再加一首晴天" {
			t.Errorf("queued %v", q)
		}
		e.approve(t, sid, m["id"].(string), true)
	})
	if got := types(evs); got != "tool_call,approval,tool_result,user,text,done" {
		t.Fatalf("events %s", got)
	}
	reqs := e.model.requests()
	if len(reqs) != 2 || lastMsg(reqs[1]).Text() != "再加一首晴天" {
		t.Fatalf("requests %d", len(reqs))
	}
}

// Every way a turn can end names itself.
func TestH1cDoneReasons(t *testing.T) {
	// completed
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{say("好")}
	evs := e.send(t, e.newSession(t), "hi", nil)
	if last := evs[len(evs)-1]; last["type"] != "done" || last["reason"] != "completed" {
		t.Fatalf("completed: %v", last)
	}

	// truncated
	e = newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{func(_ context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
		onText("很长的")
		return &provider.Response{Content: "很长的", FinishReason: "length"}, nil
	}}
	evs = e.send(t, e.newSession(t), "hi", nil)
	if last := evs[len(evs)-1]; last["type"] != "done" || last["reason"] != "truncated" {
		t.Fatalf("truncated: %v", last)
	}

	// limit, and the reason survives in the stored session (the 「继续」 button after a reload)
	e = newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.MaxRounds = 1
	e.model.steps = []step{modelCalls("search_songs", fixed(`{"query":"晴天"}`)), say("先到这里")}
	sid := e.newSession(t)
	evs = e.send(t, sid, "hi", nil)
	if last := evs[len(evs)-1]; last["type"] != "done" || last["reason"] != "limit" {
		t.Fatalf("limit: %v", last)
	}
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	if m := msgs[len(msgs)-1]; m["reason"] != "limit" {
		t.Fatalf("stored final message %v", m)
	}
	if m := msgs[1]; m["reason"] != nil {
		t.Fatalf("a middle message carries a reason: %v", m)
	}

	// cancelled
	e = newAgentEnv(t, agent.ApprovalAsk)
	g := newGate()
	e.model.steps = []step{g.then(say("不会到这里"))}
	sid = e.newSession(t)
	go func() {
		<-g.entered
		e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil)
	}()
	evs = e.send(t, sid, "hi", nil)
	if last := evs[len(evs)-1]; last["type"] != "error" || last["code"] != agent.CodeCancelled || last["reason"] != "cancelled" {
		t.Fatalf("cancelled: %v", last)
	}

	// failed
	e = newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.RetryDelays = nil
	e.model.steps = []step{fail(401, "bad key")}
	evs = e.send(t, e.newSession(t), "hi", nil)
	if last := evs[len(evs)-1]; last["type"] != "error" || last["reason"] != "failed" {
		t.Fatalf("failed: %v", last)
	}
}

// A session that is deleted while input waits does not start another turn.
func TestH1cDeletedSessionDoesNotStartQueuedTurn(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	g := newGate()
	e.model.steps = []step{g.then(say("好"))}
	sid := e.newSession(t)
	deleted := make(chan int, 1)
	go func() {
		<-g.entered
		e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "还有一句"})
		code, _ := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid, nil)
		deleted <- code
	}()
	evs := e.send(t, sid, "hi", nil)
	if last := evs[len(evs)-1]; last["next"] != nil {
		t.Fatalf("end %v", last)
	}
	select {
	case code := <-deleted:
		if code != 200 {
			t.Fatalf("delete %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete did not return")
	}
	waitIdle(t, e, sid)
	if n := len(e.model.requests()); n != 1 {
		t.Fatalf("requests %d: the queued text started a turn of a deleted session", n)
	}
	if code, _ := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid, nil); code != 404 {
		t.Fatalf("session after delete %d", code)
	}
}

// Stop means stop: input waiting when the user cancels does not start a new turn; it comes back in
// the terminal event so the client can put it into the input box again.
func TestH1cCancelReturnsQueuedInputInsteadOfChaining(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	g := newGate()
	e.model.steps = []step{g.then(say("不会到这里"))}
	sid := e.newSession(t)
	go func() {
		<-g.entered
		e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/messages", map[string]any{"text": "改听周杰伦"})
		e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/cancel", nil)
	}()
	evs := e.send(t, sid, "hi", nil)
	last := evs[len(evs)-1]
	if last["type"] != "error" || last["reason"] != "cancelled" || last["text"] != "改听周杰伦" || last["next"] != nil {
		t.Fatalf("terminal event %v", last)
	}
	waitIdle(t, e, sid)
	if n := len(e.model.requests()); n != 1 {
		t.Fatalf("requests %d: the queued text started a turn after a stop", n)
	}
	for _, m := range messages(t, e.session(t, sid)) {
		if strings.Contains(fmt.Sprint(m), "改听周杰伦") {
			t.Fatalf("the returned input was stored in the session: %v", m)
		}
	}
	if q := e.session(t, sid)["queued"]; q != nil && q != "" {
		t.Fatalf("queued after stop: %v", q)
	}
}
