package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

type recordingModel struct {
	mu    sync.Mutex
	reqs  []provider.Request
	steps []func(context.Context, provider.Request, func(string)) (*provider.Response, error)
	after func(context.Context, provider.Request, func(string)) (*provider.Response, error)
}

func (m *recordingModel) Chat(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	var fn func(context.Context, provider.Request, func(string)) (*provider.Response, error)
	if len(m.steps) > 0 {
		fn = m.steps[0]
		m.steps = m.steps[1:]
	} else if m.after != nil {
		fn = m.after
	}
	m.mu.Unlock()
	if fn == nil {
		if onText != nil {
			onText("好了")
		}
		return &provider.Response{Content: "好了", FinishReason: "stop"}, nil
	}
	return fn(ctx, req, onText)
}

func (m *recordingModel) requests() []provider.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]provider.Request(nil), m.reqs...)
}

func jsonTools(tools []provider.ToolDef) []byte {
	b, _ := json.Marshal(tools)
	return b
}

func assertPrefixInvariant(t *testing.T, reqs []provider.Request) error {
	t.Helper()
	for n := 1; n < len(reqs); n++ {
		if err := assertMessagesPrefix(reqs[n-1].Messages, reqs[n].Messages); err != nil {
			return fmt.Errorf("request %d→%d: %w", n, n+1, err)
		}
		t1 := jsonTools(reqs[n-1].Tools)
		t2 := jsonTools(reqs[n].Tools)
		if !bytes.Equal(t1, t2) {
			return fmt.Errorf("request %d→%d tools differ", n, n+1)
		}
	}
	return nil
}

// assertMessagesPrefix checks each message of the earlier request is byte-identical
// to the corresponding message in the later one (whole-array JSON is not a prefix).
func assertMessagesPrefix(prev, next []provider.Message) error {
	if len(next) < len(prev) {
		return fmt.Errorf("message count %d < %d", len(next), len(prev))
	}
	for i := 0; i < len(prev); i++ {
		b1, err := json.Marshal(prev[i])
		if err != nil {
			return err
		}
		b2, err := json.Marshal(next[i])
		if err != nil {
			return err
		}
		if !bytes.Equal(b1, b2) {
			return fmt.Errorf("message %d role=%s rewritten", i, prev[i].Role)
		}
	}
	return nil
}

func stubRegistry() *tools.Registry {
	r := tools.NewRegistry()
	echo := func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"ok": true, "args": args}, nil
	}
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"query":     map[string]any{"type": "string"},
		"song_refs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"title":     map[string]any{"type": "string"},
		"name":      map[string]any{"type": "string"},
		"queries":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}}
	search := func(ctx context.Context, args map[string]any) (any, error) {
		q, _ := args["query"].(string)
		return map[string]any{"songs": []any{map[string]any{
			"name": q, "versions": []any{map[string]any{"song_ref": "s_aaaaaaaaaaaa"}},
		}}}, nil
	}
	r.MustRegister(
		tools.Tool{Name: "search_songs", Risk: tools.RiskRead, Schema: schema, Call: search, Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "find_songs", Risk: tools.RiskRead, Schema: schema, Call: search, Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "show_songs", Risk: tools.RiskRead, Schema: schema, Call: echo, Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "create_playlist", Risk: tools.RiskWrite, Schema: schema, Call: echo, Sources: []tools.Source{tools.SourceApp}},
	)
	return r
}

func newPrefixRuntime(t *testing.T, model *recordingModel, approval string) (*Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfgPath := ConfigPath(filepath.Join(dir, "config.toml"))
	cs, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", Approval: approval}); err != nil {
		t.Fatal(err)
	}
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return model })
	rt.MaxRounds = 8
	sess, err := rt.CreateSession("")
	if err != nil {
		t.Fatal(err)
	}
	return rt, sess.ID
}

func drainTurn(t *testing.T, turn *Turn) {
	t.Helper()
	<-turn.Done()
}

func callStep(name, args string) func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
	return func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		id := fmt.Sprintf("c_%s", name)
		return &provider.Response{FinishReason: "tool_calls", ToolCalls: []provider.ToolCall{{
			ID: id, Type: "function", Function: provider.FunctionCall{Name: name, Arguments: args},
		}}}, nil
	}
}

func TestPrefixInvariantMultiToolRound(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"晴天"}`),
		callStep("search_songs", `{"query":"稻香"}`),
	}}
	rt, sid := newPrefixRuntime(t, m, ApprovalAuto)
	turn, err := rt.Send(sid, "找两首歌")
	if err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	if err := assertPrefixInvariant(t, m.requests()); err != nil {
		t.Fatal(err)
	}
}

func TestPrefixInvariantTwoTurnsSmallHistory(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"a"}`),
	}}
	rt, sid := newPrefixRuntime(t, m, ApprovalAuto)
	drainTurn(t, mustSend(t, rt, sid, "第一轮"))
	drainTurn(t, mustSend(t, rt, sid, "第二轮"))
	if err := assertPrefixInvariant(t, m.requests()); err != nil {
		t.Fatal(err)
	}
}

func mustSend(t *testing.T, rt *Runtime, sid, text string) *Turn {
	t.Helper()
	turn, err := rt.Send(sid, text)
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func TestPrefixInvariantReadonly(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"a"}`),
		callStep("search_songs", `{"query":"b"}`),
	}}
	rt, sid := newPrefixRuntime(t, m, ApprovalReadonly)
	drainTurn(t, mustSend(t, rt, sid, "只读"))
	reqs := m.requests()
	if len(reqs) < 2 {
		t.Fatal("expected 2+ requests")
	}
	if err := assertPrefixInvariant(t, reqs); err != nil {
		t.Fatal(err)
	}
}

func TestPrefixInvariantWrapUp(t *testing.T) {
	steps := make([]func(context.Context, provider.Request, func(string)) (*provider.Response, error), 0, 9)
	for i := 0; i < 9; i++ {
		steps = append(steps, callStep("search_songs", fmt.Sprintf(`{"query":"q%d"}`, i)))
	}
	m := &recordingModel{steps: steps}
	rt, sid := newPrefixRuntime(t, m, ApprovalAuto)
	rt.MaxRounds = 1
	drainTurn(t, mustSend(t, rt, sid, "用完步数"))
	if err := assertPrefixInvariant(t, m.requests()); err != nil {
		t.Fatal(err)
	}
}

func TestPrefixInvariantReopenSession(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"a"}`),
		callStep("search_songs", `{"query":"b"}`),
	}}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "a.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := ConfigPath(filepath.Join(dir, "config.toml"))
	cs, _ := LoadConfig(cfgPath)
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", Approval: ApprovalAuto})
	rt1 := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt1.SetModelFactory(func(Config) Model { return m })
	sess, _ := rt1.CreateSession("")
	drainTurn(t, mustSend(t, rt1, sess.ID, "续聊前"))
	db.Close()

	db2, _ := store.Open(dbPath)
	cs2, _ := LoadConfig(cfgPath)
	rt2 := New(Options{Registry: stubRegistry(), DB: db2, Config: cs2})
	rt2.SetModelFactory(func(Config) Model { return m })
	drainTurn(t, mustSend(t, rt2, sess.ID, "续聊后"))
	if err := assertPrefixInvariant(t, m.requests()); err != nil {
		t.Fatal(err)
	}
}

func TestPrefixInvariantCompactionTurnStart(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"x"}`),
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "好", FinishReason: "stop"}, nil
		},
	}}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfgPath := ConfigPath(filepath.Join(dir, "config.toml"))
	cs, _ := LoadConfig(cfgPath)
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: 200000, Approval: ApprovalAuto})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	rt.MaxRounds = 2
	sess, _ := rt.CreateSession("")
	for i := 0; i < 3; i++ {
		rt.save(sess.ID, record{Message: provider.Message{Role: "user", Content: provider.Str(stringsRepeat("历", 80))}})
		rt.save(sess.ID, record{Message: provider.Message{Role: "assistant", Content: provider.Str("答")}})
	}
	rows, _ := db.AgentMessages(sess.ID)
	msgs := modelMessages(rows)
	rt.saveCompaction(sess.ID, compactionPayload{
		UpToSeq: rt.maxStoredSeq(rows), Messages: compactLevel1(msgs), Level: 1,
	})
	drainTurn(t, mustSend(t, rt, sess.ID, "继续"))
	if len(m.reqs) < 2 {
		t.Fatal("expected multi-step turn")
	}
	if err := assertPrefixInvariant(t, m.reqs); err != nil {
		t.Fatal(err)
	}
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}

func TestPrefixInvariantListCompactionOnNewUser(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"晴天"}`),
		callStep("show_songs", `{"song_refs":["s_aaaaaaaaaaaa"],"title":"t"}`),
		callStep("search_songs", `{"query":"稻香"}`),
	}}
	rt, sid := newPrefixRuntime(t, m, ApprovalAuto)
	drainTurn(t, mustSend(t, rt, sid, "第一轮"))
	drainTurn(t, mustSend(t, rt, sid, "第二轮"))
	reqs := m.requests()
	if len(reqs) < 3 {
		t.Fatal(len(reqs))
	}
	if err := assertPrefixInvariant(t, reqs); err != nil {
		t.Fatal(err)
	}
}

func TestPrefixInvariantApprovalSwitch(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"a"}`),
		callStep("search_songs", `{"query":"b"}`),
	}}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfgPath := ConfigPath(filepath.Join(dir, "config.toml"))
	cs, _ := LoadConfig(cfgPath)
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", Approval: ApprovalAsk})
	rtAsk := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rtAsk.SetModelFactory(func(Config) Model { return m })
	sess, _ := rtAsk.CreateSession("")
	drainTurn(t, mustSend(t, rtAsk, sess.ID, "ask"))
	toolsAsk := jsonTools(m.requests()[0].Tools)
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", Approval: ApprovalReadonly})
	m.steps = []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		callStep("search_songs", `{"query":"c"}`),
	}
	rtRO := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rtRO.SetModelFactory(func(Config) Model { return m })
	drainTurn(t, mustSend(t, rtRO, sess.ID, "ro"))
	toolsRO := jsonTools(m.requests()[len(m.requests())-2].Tools)
	if !bytes.Equal(toolsAsk, toolsRO) {
		t.Fatal("tools differ across approval modes")
	}
}
