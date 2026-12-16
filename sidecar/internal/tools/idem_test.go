package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// idemClock is a clock the test moves by hand.
type idemClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *idemClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *idemClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// idemServer is a registry with one idempotent counting tool.
func idemServer(t *testing.T, fn func(args map[string]any, n int) (any, error)) (*Registry, *idemClock, *atomic.Int64) {
	t.Helper()
	clk := &idemClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	var calls atomic.Int64
	r := NewRegistry()
	r.SetReplays(NewReplays(clk.Now))
	r.MustRegister(Tool{
		Name: "create_thing", Risk: RiskWrite, Idempotent: true,
		Description: "make one thing",
		Schema:      objSchemaOf([]string{"name"}, map[string]any{"name": strPropOf("the name")}),
		Call: func(_ context.Context, args map[string]any) (any, error) {
			n := calls.Add(1)
			return fn(args, int(n))
		},
	})
	return r, clk, &calls
}

func objSchemaOf(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func strPropOf(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func inv(t *testing.T, r *Registry, src Source, name string, args map[string]any) (any, *ToolError) {
	t.Helper()
	return r.Invoke(context.Background(), Caller{Source: src}, name, args)
}

func TestIdemSameKeyRunsOnce(t *testing.T) {
	r, _, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": fmt.Sprintf("p%d", n), "name": args["name"]}, nil
	})
	first, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k-1"})
	if terr != nil {
		t.Fatal(terr.Text())
	}
	if m := first.(map[string]any); m["id"] != "p1" || m["replayed"] != nil {
		t.Fatalf("first %v", m)
	}
	second, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k-1"})
	if terr != nil {
		t.Fatal(terr.Text())
	}
	m := second.(map[string]any)
	if m["id"] != "p1" || m["name"] != "跑步" || m["replayed"] != true {
		t.Fatalf("replay %v", m)
	}
	if calls.Load() != 1 {
		t.Fatalf("ran %d times", calls.Load())
	}
	// The stored result is not shared with the replay: writing to one leaves the other.
	m["id"] = "tampered"
	third, _ := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k-1"})
	if third.(map[string]any)["id"] != "p1" {
		t.Fatalf("stored result was mutated: %v", third)
	}
}

func TestIdemDifferentKeysRunEach(t *testing.T) {
	r, _, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": fmt.Sprintf("p%d", n)}, nil
	})
	a, _ := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k-1"})
	b, _ := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k-2"})
	if a.(map[string]any)["id"] != "p1" || b.(map[string]any)["id"] != "p2" {
		t.Fatalf("a=%v b=%v", a, b)
	}
	// The same key from another source is another operation.
	c, _ := inv(t, r, SourceApp, "create_thing", map[string]any{"name": "x", "idempotency_key": "k-1"})
	if c.(map[string]any)["id"] != "p3" || c.(map[string]any)["replayed"] != nil {
		t.Fatalf("app %v", c)
	}
	if calls.Load() != 3 {
		t.Fatalf("ran %d", calls.Load())
	}
}

func TestIdemNoKeyIsToday(t *testing.T) {
	r, _, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": fmt.Sprintf("p%d", n)}, nil
	})
	for i := 0; i < 3; i++ {
		res, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x"})
		if terr != nil {
			t.Fatal(terr.Text())
		}
		if _, has := res.(map[string]any)["replayed"]; has {
			t.Fatalf("unkeyed result marked: %v", res)
		}
	}
	// A blank key counts as none.
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "  "}); terr != nil {
		t.Fatal(terr.Text())
	}
	if calls.Load() != 4 {
		t.Fatalf("ran %d", calls.Load())
	}
	if n := r.Replays().Len(); n != 0 {
		t.Fatalf("keys remembered for unkeyed calls: %d", n)
	}
}

func TestIdemExpiresAfterWindow(t *testing.T) {
	r, clk, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": n}, nil
	})
	inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"})
	clk.Advance(KeyWindow - time.Second)
	again, _ := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"})
	if again.(map[string]any)["id"] != 1 || again.(map[string]any)["replayed"] != true {
		t.Fatalf("inside the window %v", again)
	}
	clk.Advance(2 * time.Second) // now past KeyWindow
	after, _ := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"})
	if after.(map[string]any)["id"] != 2 || after.(map[string]any)["replayed"] != nil {
		t.Fatalf("after the window %v", after)
	}
	if calls.Load() != 2 {
		t.Fatalf("ran %d", calls.Load())
	}
}

// A first call still waiting on its window keeps its key filed as in flight even
// after KeyWindow: the window command looks the check up and waits for it instead
// of sending a second one (D-48).
func TestIdemInFlightOutlivesWindow(t *testing.T) {
	clk := &idemClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	release := make(chan struct{})
	seen := make(chan func() bool, 1)
	r := NewRegistry()
	r.SetReplays(NewReplays(clk.Now))
	r.MustRegister(Tool{Name: "probe", Risk: RiskWrite, Idempotent: true,
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
		Call: func(ctx context.Context, _ map[string]any) (any, error) {
			inflight, ok := InFlightFrom(ctx)
			if !ok {
				seen <- nil
			} else {
				seen <- inflight
			}
			<-release
			return map[string]any{"ok": true}, nil
		}})
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Invoke(context.Background(), Caller{Source: SourceMCP}, "probe", map[string]any{"idempotency_key": "k"})
	}()
	inflight := <-seen
	if inflight == nil || !inflight() {
		t.Fatal("no in-flight check in the tool's context")
	}
	clk.Advance(KeyWindow + time.Minute)
	// Purged by a keyed call under another key; the first call is still running.
	if got, ok := r.Replays().InFlight(SourceMCP, "probe", "k"); !ok || !got() {
		t.Fatal("the running call lost its in-flight file")
	}
	close(release)
	<-done
	if inflight() {
		t.Fatal("still in flight after the call returned")
	}
}

func TestIdemKeyValidation(t *testing.T) {
	r, _, calls := idemServer(t, func(map[string]any, int) (any, error) { return map[string]any{"ok": true}, nil })
	long := strings.Repeat("a", 65)
	cases := map[string]string{
		"too long":     long,
		"space":        "a b",
		"newline":      "a\nb",
		"non-ascii":    "键-1",
		"tab":          "a\tb",
		"del/control":  "a\x7fb",
		"unicode dash": "a–b",
	}
	for what, key := range cases {
		_, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"idempotency_key": key})
		if terr == nil || terr.Code != CodeInvalidArgs {
			t.Fatalf("%s: want invalid_args, got %v", what, terr)
		}
	}
	// 64 visible ASCII characters are fine, and so is a blank key (none).
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": strings.Repeat("a", 64)}); terr != nil {
		t.Fatalf("64 chars: %v", terr.Text())
	}
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "~!@#$%^&*()-_=+[]{};:,.<>/?"}); terr != nil {
		t.Fatalf("punctuation: %v", terr.Text())
	}
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": 12}); terr == nil {
		t.Fatal("a number passed as a key")
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("rejected keys ran the tool: %d calls", n)
	}
}

func TestIdemConcurrentSameKeyRunsOnce(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	r, _, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		once.Do(func() { <-release }) // hold the first call so the others arrive while it runs
		return map[string]any{"id": n}, nil
	})
	const n = 8
	var (
		wg      sync.WaitGroup
		results = make([]any, n)
		start   = make(chan struct{})
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, terr := r.Invoke(context.Background(), Caller{Source: SourceMCP}, "create_thing",
				map[string]any{"name": "x", "idempotency_key": "same"})
			if terr != nil {
				t.Errorf("invoke %d: %v", i, terr.Text())
			}
			results[i] = res
		}(i)
	}
	close(start)
	time.Sleep(50 * time.Millisecond) // let everyone reach the key
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("ran %d times under one key", calls.Load())
	}
	for i, res := range results {
		if res.(map[string]any)["id"] != 1 {
			t.Fatalf("caller %d got %v", i, res)
		}
	}
}

func TestIdemExecutorNeverSeesKey(t *testing.T) {
	var seen map[string]any
	r, _, _ := idemServer(t, func(args map[string]any, _ int) (any, error) {
		seen = args
		return map[string]any{"ok": true}, nil
	})
	inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"})
	if _, has := seen["idempotency_key"]; has {
		t.Fatalf("executor saw the key: %v", seen)
	}
	if seen["name"] != "x" {
		t.Fatalf("executor args %v", seen)
	}
}

// The first outcome is kept even when it failed: it may have done its side effect
// before failing (D-48).
func TestIdemFailureIsTheFirstResult(t *testing.T) {
	r, _, calls := idemServer(t, func(map[string]any, int) (any, error) {
		return nil, New(CodeUITimeout, "OpenTone 没有响应", "操作可能已经执行")
	})
	for i := 0; i < 2; i++ {
		_, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"})
		if terr == nil || terr.Code != CodeUITimeout {
			t.Fatalf("call %d: %v", i, terr)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("the failed call ran again: %d", calls.Load())
	}
}

// A call refused before the tool ran (a bad argument, a switch) does not burn the
// key: fixing the call and retrying with the same key still runs.
func TestIdemRefusedCallKeepsKey(t *testing.T) {
	r, _, calls := idemServer(t, func(map[string]any, int) (any, error) { return map[string]any{"ok": true}, nil })
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"idempotency_key": "k"}); terr == nil {
		t.Fatal("missing name was accepted")
	}
	if res, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "k"}); terr != nil {
		t.Fatalf("retry with the fixed call: %v", terr.Text())
	} else if res.(map[string]any)["ok"] != true {
		t.Fatalf("res %v", res)
	}
	if calls.Load() != 1 {
		t.Fatalf("ran %d", calls.Load())
	}
}

func TestIdemCapAndPurge(t *testing.T) {
	r, clk, _ := idemServer(t, func(map[string]any, int) (any, error) { return map[string]any{"ok": true}, nil })
	rp := r.Replays()
	for i := 0; i < IdemMaxKeys+50; i++ {
		inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": fmt.Sprintf("k-%d", i)})
	}
	if n := rp.Len(); n > IdemMaxKeys {
		t.Fatalf("table grew to %d", n)
	}
	clk.Advance(KeyWindow + time.Second)
	// The next keyed call purges everything expired.
	inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "x", "idempotency_key": "fresh"})
	if n := rp.Len(); n != 1 {
		t.Fatalf("expired keys kept: %d", n)
	}
}

// A replay of a result that is not an object still says it is a replay.
func TestIdemReplayMarksOtherShapes(t *testing.T) {
	if got := replayOf("plain"); got.(map[string]any)["replayed"] != true || got.(map[string]any)["result"] != "plain" {
		t.Fatalf("string %v", got)
	}
	if got := replayOf(nil).(map[string]any)["replayed"]; got != true {
		t.Fatalf("nil %v", got)
	}
	shown, ok := replayOf(Shown{Model: map[string]any{"a": 1}, UI: map[string]any{"a": 2}}).(Shown)
	if !ok || ForModel(shown).(map[string]any)["replayed"] != true || ForUI(shown).(map[string]any)["replayed"] != true {
		t.Fatalf("shown %+v", shown)
	}
}

// The schema grows the optional key only for idempotent tools.
func TestIdemSchema(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(
		Tool{Name: "write_one", Risk: RiskWrite, Idempotent: true, Description: "d",
			Schema: emptySchemaOf(), Call: func(context.Context, map[string]any) (any, error) { return nil, nil }},
		Tool{Name: "read_one", Risk: RiskRead, Description: "d",
			Schema: emptySchemaOf(), Call: func(context.Context, map[string]any) (any, error) { return nil, nil }},
	)
	w, found := r.Lookup("write_one")
	if !found {
		t.Fatal("write_one not registered")
	}
	props, _ := w.Schema["properties"].(map[string]any)
	if props == nil {
		t.Fatalf("no properties: %v", w.Schema)
	}
	key, ok := props["idempotency_key"].(map[string]any)
	if !ok || key["type"] != "string" || key["maxLength"] != 64 {
		t.Fatalf("key prop %v", props)
	}
	if !strings.Contains(key["description"].(string), "重试同一次操作请带同一个 key") {
		t.Fatalf("description does not say it: %s", key["description"])
	}
	rd, _ := r.Lookup("read_one")
	if props, _ := rd.Schema["properties"].(map[string]any); props != nil {
		if _, has := props["idempotency_key"]; has {
			t.Fatal("read tool got a key")
		}
	}
	for _, name := range []string{"write_one", "read_one"} {
		tool, _ := r.Lookup(name)
		if req := requiredOf(tool.Schema); len(req) != 0 {
			t.Fatalf("%s: key became required: %v", name, req)
		}
	}
}

func emptySchemaOf() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false}
}
