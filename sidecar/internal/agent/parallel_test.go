package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

func slowRegistry(delay time.Duration) *tools.Registry {
	r := tools.NewRegistry()
	schema := map[string]any{"type": "object", "properties": map[string]any{"tag": map[string]any{"type": "string"}}}
	slow := func(ctx context.Context, args map[string]any) (any, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
			tag, _ := args["tag"].(string)
			return map[string]any{"tag": tag}, nil
		}
	}
	echo := func(_ context.Context, args map[string]any) (any, error) {
		return args, nil
	}
	r.MustRegister(
		tools.Tool{Name: "slow_read", Risk: tools.RiskRead, Schema: schema, Call: slow, Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "search_songs", Risk: tools.RiskRead, Schema: schema, Call: echo, Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "create_playlist", Risk: tools.RiskWrite, Schema: schema, Call: echo, Sources: []tools.Source{tools.SourceApp}},
	)
	return r
}

func newParallelRuntime(t *testing.T, reg *tools.Registry, model *recordingModel) (*Runtime, string) {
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
	if err := cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", Approval: ApprovalAuto}); err != nil {
		t.Fatal(err)
	}
	rt := New(Options{Registry: reg, DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return model })
	return rt, mustCreateSession(t, rt)
}

func mustCreateSession(t *testing.T, rt *Runtime) string {
	t.Helper()
	s, err := rt.CreateSession("")
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func multiCallStep(calls []provider.ToolCall) func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
	return func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		return &provider.Response{FinishReason: "tool_calls", ToolCalls: calls}, nil
	}
}

func TestParallelReadTiming(t *testing.T) {
	reg := slowRegistry(time.Second)
	calls := []provider.ToolCall{
		{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{"tag":"a"}`}},
		{ID: "c2", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{"tag":"b"}`}},
		{ID: "c3", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{"tag":"c"}`}},
	}
	m := &recordingModel{
		steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
			multiCallStep(calls),
		},
	}
	rt, sid := newParallelRuntime(t, reg, m)
	start := time.Now()
	turn, err := rt.Send(sid, "并行读")
	if err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	if d := time.Since(start); d >= 1500*time.Millisecond {
		t.Fatalf("expected <1.5s, got %v", d)
	}
}

func TestReadWriteReadSegments(t *testing.T) {
	var order []string
	var mu sync.Mutex
	track := func(name string) func(context.Context, map[string]any) (any, error) {
		return func(ctx context.Context, args map[string]any) (any, error) {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			if name == "create_playlist" {
				time.Sleep(30 * time.Millisecond)
			}
			return map[string]any{"name": name}, nil
		}
	}
	reg := tools.NewRegistry()
	schema := map[string]any{"type": "object"}
	reg.MustRegister(
		tools.Tool{Name: "search_songs", Risk: tools.RiskRead, Schema: schema, Call: track("search_songs"), Sources: []tools.Source{tools.SourceApp}},
		tools.Tool{Name: "create_playlist", Risk: tools.RiskWrite, Schema: schema, Call: track("create_playlist"), Sources: []tools.Source{tools.SourceApp}},
	)
	calls := []provider.ToolCall{
		{ID: "r1", Type: "function", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{}`}},
		{ID: "w1", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{}`}},
		{ID: "r2", Type: "function", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{}`}},
	}
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){multiCallStep(calls)}}
	rt, sid := newParallelRuntime(t, reg, m)
	turn, err := rt.Send(sid, "组合")
	if err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	if len(order) != 3 || order[0] != "search_songs" || order[1] != "create_playlist" || order[2] != "search_songs" {
		t.Fatalf("exec order %v", order)
	}
	rows, err := rt.db.AgentMessages(sid)
	if err != nil {
		t.Fatal(err)
	}
	var toolIDs []string
	for _, row := range rows {
		if row.Role != "tool" {
			continue
		}
		var rec record
		if err := json.Unmarshal(row.Payload, &rec); err != nil {
			t.Fatal(err)
		}
		toolIDs = append(toolIDs, rec.Message.ToolCallID)
	}
	if len(toolIDs) != 3 || toolIDs[0] != "r1" || toolIDs[1] != "w1" || toolIDs[2] != "r2" {
		t.Fatalf("db order %v", toolIDs)
	}
}

func serialPlanOutcomesRef(ctx context.Context, calls []provider.ToolCall, phase int, lim Limits, used int, spent *tools.ToolError) []callOutcome {
	ran := 0
	out := make([]callOutcome, len(calls))
	for i, call := range calls {
		switch {
		case ctx.Err() != nil:
			out[i] = outcomeCancel
		case phase == phaseWrapUp && call.Function.Name != WrapUpTool:
			out[i] = outcomeWrapDeny
		case ran >= lim.PerRound:
			out[i] = outcomePerRound
		case phase == phaseTools && used >= lim.Calls:
			out[i] = outcomeCallsUsed
		default:
			ran++
			used++
			out[i] = outcomeRun
		}
	}
	return out
}

func TestQuotaPlanMatchesSerial(t *testing.T) {
	lim := Limits{Rounds: 8, PerRound: 2, Calls: 4}
	calls := make([]provider.ToolCall, 5)
	for i := range calls {
		calls[i] = provider.ToolCall{ID: fmt.Sprintf("c%d", i), Function: provider.FunctionCall{Name: "search_songs", Arguments: "{}"}}
	}
	plans, ran, used := planToolCalls(context.Background(), calls, phaseTools, lim, 3, nil)
	got := make([]callOutcome, len(plans))
	for i, p := range plans {
		got[i] = p.outcome
	}
	want := serialPlanOutcomesRef(context.Background(), calls, phaseTools, lim, 3, nil)
	if ran != 1 || used != 4 {
		t.Fatalf("ran=%d used=%d", ran, used)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: got %v want %v", i, got[i], want[i])
		}
	}
}

func TestParallelCancel(t *testing.T) {
	reg := slowRegistry(2 * time.Second)
	calls := []provider.ToolCall{
		{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{}`}},
		{ID: "c2", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{}`}},
	}
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){multiCallStep(calls)}}
	rt, sid := newParallelRuntime(t, reg, m)
	turn, err := rt.Send(sid, "取消")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := rt.Cancel(sid); err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	rows, err := rt.db.AgentMessages(sid)
	if err != nil {
		t.Fatal(err)
	}
	var cancelled int
	for _, row := range rows {
		if row.Role != "tool" {
			continue
		}
		var rec record
		_ = json.Unmarshal(row.Payload, &rec)
		if rec.UI != nil && rec.UI.Cancelled {
			cancelled++
		}
	}
	if cancelled != 2 {
		t.Fatalf("expected 2 cancelled tool rows, got %d", cancelled)
	}
}

func TestReplayEventOrder(t *testing.T) {
	reg := slowRegistry(50 * time.Millisecond)
	calls := []provider.ToolCall{
		{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{"tag":"1"}`}},
		{ID: "c2", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{"tag":"2"}`}},
	}
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){multiCallStep(calls)}}
	rt, sid := newParallelRuntime(t, reg, m)
	turn, err := rt.Send(sid, "重放")
	if err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	evs, _, _ := turn.Since(0)
	var callOrder, resultOrder []string
	for _, ev := range evs {
		if ev.Type == EvToolCall {
			callOrder = append(callOrder, ev.ID)
		}
		if ev.Type == EvToolResult {
			resultOrder = append(resultOrder, ev.ID)
		}
	}
	if len(callOrder) != 2 || callOrder[0] != "c1" || callOrder[1] != "c2" {
		t.Fatalf("call events %v", callOrder)
	}
	if len(resultOrder) != 2 {
		t.Fatalf("results %v", resultOrder)
	}
	view, err := rt.Session(sid)
	if err != nil {
		t.Fatal(err)
	}
	var dbIDs []string
	for _, msg := range view.Messages {
		if msg.ID != "" && msg.Role == "tool" {
			dbIDs = append(dbIDs, msg.ID)
		}
	}
	if len(dbIDs) == 2 && dbIDs[0] == "c1" && dbIDs[1] == "c2" {
		return
	}
	t.Fatalf("db ui order %v", dbIDs)
}

func TestMaxParallelReadCap(t *testing.T) {
	var running int32
	var peak int32
	reg := tools.NewRegistry()
	schema := map[string]any{"type": "object"}
	reg.MustRegister(tools.Tool{Name: "slow_read", Risk: tools.RiskRead, Schema: schema, Call: func(ctx context.Context, _ map[string]any) (any, error) {
		n := atomic.AddInt32(&running, 1)
		for {
			cur := atomic.LoadInt32(&peak)
			if n <= cur || atomic.CompareAndSwapInt32(&peak, cur, n) {
				break
			}
		}
		defer atomic.AddInt32(&running, -1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
			return map[string]any{}, nil
		}
	}, Sources: []tools.Source{tools.SourceApp}})
	var calls []provider.ToolCall
	for i := 0; i < 6; i++ {
		calls = append(calls, provider.ToolCall{ID: fmt.Sprintf("c%d", i), Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: "{}"}})
	}
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){multiCallStep(calls)}}
	rt, sid := newParallelRuntime(t, reg, m)
	turn, err := rt.Send(sid, "cap")
	if err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	if p := atomic.LoadInt32(&peak); p > maxParallelRead {
		t.Fatalf("peak concurrency %d > %d", p, maxParallelRead)
	}
}

// Cancelling while a read segment runs must not let a later write in the same round start (auto approval
// would otherwise run it with no one asked).
func TestCancelSkipsLaterWrite(t *testing.T) {
	var wrote atomic.Int32
	reg := tools.NewRegistry()
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	reg.MustRegister(
		tools.Tool{Name: "slow_read", Risk: tools.RiskRead, Schema: schema, Sources: []tools.Source{tools.SourceApp},
			Call: func(ctx context.Context, _ map[string]any) (any, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(2 * time.Second):
					return map[string]any{}, nil
				}
			}},
		tools.Tool{Name: "create_playlist", Risk: tools.RiskWrite, Schema: schema, Sources: []tools.Source{tools.SourceApp},
			Call: func(context.Context, map[string]any) (any, error) {
				wrote.Add(1)
				return map[string]any{"ok": true}, nil
			}},
	)
	calls := []provider.ToolCall{
		{ID: "r1", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{}`}},
		{ID: "r2", Type: "function", Function: provider.FunctionCall{Name: "slow_read", Arguments: `{}`}},
		{ID: "w1", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{}`}},
	}
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){multiCallStep(calls)}}
	rt, sid := newParallelRuntime(t, reg, m)
	turn, err := rt.Send(sid, "取消")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := rt.Cancel(sid); err != nil {
		t.Fatal(err)
	}
	drainTurn(t, turn)
	if n := wrote.Load(); n != 0 {
		t.Fatalf("write ran %d time(s) after the turn was cancelled", n)
	}
}
