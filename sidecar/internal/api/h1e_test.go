package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
)

// H1e: a stored assistant record says which model made it, and the turn's first one what its
// request was made of.

func sha16(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// uiOf returns the ui part of every stored record of a session, in order, with its role.
func uiOf(t *testing.T, e *agentEnv, sid string) []map[string]any {
	t.Helper()
	rows, err := e.srv.db.AgentMessages(sid)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, r := range rows {
		var rec map[string]any
		if err := json.Unmarshal(r.Payload, &rec); err != nil {
			t.Fatal(err)
		}
		ui, _ := rec["ui"].(map[string]any)
		if ui == nil {
			ui = map[string]any{}
		}
		ui["_role"] = rec["role"]
		out = append(out, ui)
	}
	return out
}

func assistantUIs(uis []map[string]any) []map[string]any {
	var out []map[string]any
	for _, u := range uis {
		if u["_role"] == "assistant" {
			out = append(out, u)
		}
	}
	return out
}

func TestH1eAssistantRecordsNameTheModelAndTheFirstOneTheRequest(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.model.steps = []step{modelCalls("list_platforms", fixed(`{}`)), say("好了"), modelCalls("list_platforms", fixed(`{}`)), say("又好了")}
	sid := e.newSession(t)
	e.send(t, sid, "有哪些平台", nil)
	waitIdle(t, e, sid)
	e.send(t, sid, "再看一次", nil)
	waitIdle(t, e, sid)

	cfg := e.srv.agent.Config().Get()
	if cfg.Active == "" || cfg.Model != "m" {
		t.Fatalf("config %+v", cfg)
	}
	reqs := e.model.requests()
	wantPrompt := sha16([]byte(reqs[0].Messages[0].Text()))
	wantTools, _ := json.Marshal(reqs[0].Tools)
	as := assistantUIs(uiOf(t, e, sid))
	if len(as) != 4 {
		t.Fatalf("%d assistant records", len(as))
	}
	for i, u := range as {
		if u["service"] != cfg.Active || u["model"] != "m" {
			t.Fatalf("record %d names %v/%v, want %s/m", i, u["service"], u["model"], cfg.Active)
		}
		req, _ := u["request"].(map[string]any)
		first := i == 0 || i == 2 // the first reply of each turn
		if !first {
			if req != nil {
				t.Fatalf("record %d carries a request note: %v", i, req)
			}
			continue
		}
		if req == nil {
			t.Fatalf("first reply of a turn has no request note (record %d)", i)
		}
		if req["promptHash"] != wantPrompt || req["toolsHash"] != sha16(wantTools) {
			t.Fatalf("hashes %v, want %s %s", req, wantPrompt, sha16(wantTools))
		}
		if ok, _ := regexp.MatchString(`^[0-9a-f]{16}$`, req["promptHash"].(string)); !ok {
			t.Fatalf("promptHash %v", req["promptHash"])
		}
		if w, _ := req["contextWindow"].(float64); int(w) != agent.ContextWindow(cfg) {
			t.Fatalf("contextWindow %v", req["contextWindow"])
		}
		if _, has := req["toolChoice"]; has {
			t.Fatalf("toolChoice recorded when none was sent: %v", req)
		}
	}
	// the same prompt and tool list give the same hashes in the next turn
	if as[0]["request"].(map[string]any)["promptHash"] != as[2]["request"].(map[string]any)["promptHash"] ||
		as[0]["request"].(map[string]any)["toolsHash"] != as[2]["request"].(map[string]any)["toolsHash"] {
		t.Fatalf("hashes changed between turns: %v vs %v", as[0]["request"], as[2]["request"])
	}
	// the model never sees any of it
	for _, r := range e.model.requests() {
		raw, _ := json.Marshal(r.Messages)
		for _, w := range []string{"promptHash", "toolsHash", `"service"`} {
			if strings.Contains(string(raw), w) {
				t.Fatalf("request to the model carries %s", w)
			}
		}
	}
	// the interface format does not show it either
	for _, m := range messages(t, e.session(t, sid)) {
		for _, k := range []string{"model", "service", "request"} {
			if _, has := m[k]; has {
				t.Fatalf("session message shows %s: %v", k, m)
			}
		}
	}
}

// Another model after a switch is named on its own records.
func TestH1eARecordNamesTheModelThatMadeIt(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	sid := e.newSession(t)
	e.send(t, sid, "一", nil)
	waitIdle(t, e, sid)
	cfg := e.srv.agent.Config().Get()
	cfg.Model = "m2"
	cfg, id := cfg.SaveService(agent.Service{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: "m2"}, true)
	if err := e.srv.agent.Config().Put(cfg); err != nil {
		t.Fatal(err)
	}
	e.send(t, sid, "二", nil)
	waitIdle(t, e, sid)
	as := assistantUIs(uiOf(t, e, sid))
	if len(as) != 2 || as[0]["model"] != "m" || as[1]["model"] != "m2" || as[1]["service"] != id || as[0]["service"] == as[1]["service"] {
		t.Fatalf("%v", as)
	}
}

// The tool_choice of a request is recorded: the last round of a turn that used up its steps is sent with "none".
func TestH1eToolChoiceIsRecorded(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	e.srv.agent.MaxRounds = 1
	e.model.steps = []step{
		modelCalls("list_platforms", fixed(`{}`)),                           // round 1: uses the only round
		modelCalls("show_songs", fixed(`{"song_refs":["s_aaaaaaaaaaaa"]}`)), // wrap-up round
		say("收尾"), // no tools offered: tool_choice none
	}
	sid := e.newSession(t)
	e.send(t, sid, "找", nil)
	waitIdle(t, e, sid)
	reqs := e.model.requests()
	if len(reqs) != 3 || reqs[0].ToolChoice != "" || reqs[2].ToolChoice != "none" {
		t.Fatalf("tool choices %q %q", reqs[0].ToolChoice, reqs[len(reqs)-1].ToolChoice)
	}
	as := assistantUIs(uiOf(t, e, sid))
	if len(as) != 3 {
		t.Fatalf("%d records", len(as))
	}
	if r, _ := as[0]["request"].(map[string]any); r == nil || r["promptHash"] == nil || r["toolChoice"] != nil {
		t.Fatalf("first: %v", as[0]["request"])
	}
	if r, _ := as[1]["request"].(map[string]any); r != nil {
		t.Fatalf("middle: %v", r)
	}
	if r, _ := as[2]["request"].(map[string]any); r == nil || r["toolChoice"] != "none" || r["promptHash"] != nil {
		t.Fatalf("last: %v", as[2]["request"])
	}
}

// A reply that was retried says so in the interface format of the session (H1e), and the failed
// tries are not part of the history the model sees.
func TestH1eAttemptsReachTheSessionView(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.srv.agent.RetryDelays = []time.Duration{time.Millisecond, 2 * time.Millisecond}
	e.model.steps = []step{fail(503, "overloaded"), fail(429, "rate limit reached"), say("好了")}
	sid := e.newSession(t)
	e.send(t, sid, "hi", nil)
	waitIdle(t, e, sid)
	msgs := messages(t, e.session(t, sid))
	last := msgs[len(msgs)-1]
	at, _ := last["attempts"].([]any)
	if last["role"] != "assistant" || len(at) != 2 {
		t.Fatalf("%v", last)
	}
	a0, a1 := at[0].(map[string]any), at[1].(map[string]any)
	if a0["code"] != provider.CodeServer || a0["delayMs"] != float64(1) || a1["code"] != provider.CodeRateLimited || a1["delayMs"] != float64(2) {
		t.Fatalf("%v", at)
	}
	for _, r := range e.model.requests() {
		raw, _ := json.Marshal(r.Messages)
		if strings.Contains(string(raw), "attempts") {
			t.Fatalf("the model saw the attempts")
		}
	}
	// an answer that needed no retry has none
	e2 := newAgentEnv(t, agent.ApprovalAsk)
	sid2 := e2.newSession(t)
	e2.send(t, sid2, "hi", nil)
	waitIdle(t, e2, sid2)
	for _, m := range messages(t, e2.session(t, sid2)) {
		if _, has := m["attempts"]; has {
			t.Fatalf("%v", m)
		}
	}
}

// The export carries the reconstruction notes along (no extra work: it is the stored record).
func TestH1eExportCarriesTheNotes(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	sid := e.newSession(t)
	e.send(t, sid, "hi", nil)
	waitIdle(t, e, sid)
	code, m := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid+"/export", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	raw, _ := json.Marshal(m)
	for _, w := range []string{"promptHash", "toolsHash", `"model":"m"`} {
		if !strings.Contains(string(raw), w) {
			t.Fatalf("export lacks %s: %.600s", w, raw)
		}
	}
	if strings.Contains(string(raw), "sk-test") {
		t.Fatal("the key is in the export")
	}
}
