package tools

import (
	"context"
	"encoding/json"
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
// of sending a second one (D-50).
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
// before failing (D-50).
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

// A key used with other arguments is a conflict, not a replay (D-50): the second
// call is refused rather than answered with the first result, and the first result
// is left whole for a retry that matches it again.
func TestIdemSameKeyOtherArgsConflicts(t *testing.T) {
	r, _, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": fmt.Sprintf("p%d", n), "name": args["name"]}, nil
	})
	first, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k-1"})
	if terr != nil {
		t.Fatal(terr.Text())
	}
	if id := first.(map[string]any)["id"]; id != "p1" {
		t.Fatalf("first %v", first)
	}
	second, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "通勤", "idempotency_key": "k-1"})
	if terr == nil || terr.Code != CodeIdemConflict {
		t.Fatalf("want idempotency_conflict, got res=%v err=%v", second, terr)
	}
	if second != nil {
		t.Fatalf("a refused call returned a result: %v", second)
	}
	if !strings.Contains(terr.Message, "这个 idempotency_key 上一次调用") || !strings.Contains(terr.Message, "参数不同") {
		t.Fatalf("message %q", terr.Message)
	}
	if !strings.Contains(terr.Hint, "换一个新的 key") || !strings.Contains(terr.Hint, "参数要和上次完全相同") {
		t.Fatalf("hint %q", terr.Hint)
	}
	if calls.Load() != 1 {
		t.Fatalf("the conflicting call ran the tool: %d calls", calls.Load())
	}
	// The first result survived it: an exact retry still replays.
	third, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k-1"})
	if terr != nil {
		t.Fatalf("retry with the first arguments: %v", terr.Text())
	}
	if m := third.(map[string]any); m["id"] != "p1" || m["name"] != "跑步" || m["replayed"] != true {
		t.Fatalf("third %v", m)
	}
	// And the different arguments are not burnt either: they run under a new key.
	fourth, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "通勤", "idempotency_key": "k-2"})
	if terr != nil || fourth.(map[string]any)["id"] != "p2" {
		t.Fatalf("new key %v %v", fourth, terr)
	}
}

// A key remembers its arguments for the window only: once it has expired, the same
// key with other arguments is a new call, as before.
func TestIdemConflictOnlyInsideWindow(t *testing.T) {
	r, clk, calls := idemServer(t, func(args map[string]any, n int) (any, error) {
		return map[string]any{"id": n}, nil
	})
	inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "a", "idempotency_key": "k"})
	clk.Advance(KeyWindow + time.Second)
	res, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "b", "idempotency_key": "k"})
	if terr != nil || res.(map[string]any)["id"] != 2 {
		t.Fatalf("after the window %v %v", res, terr)
	}
	if calls.Load() != 2 {
		t.Fatalf("ran %d", calls.Load())
	}
}

// The fingerprint: object key order is not part of the call, array order is (D-50).
func TestIdemFingerprint(t *testing.T) {
	same := [][2]map[string]any{
		{{"a": 1, "b": 2}, {"b": 2, "a": 1}},
		{{"a": map[string]any{"x": 1, "y": 2}, "b": []any{1, 2}}, {"b": []any{1, 2}, "a": map[string]any{"y": 2, "x": 1}}},
		{{"a": 1}, {"a": float64(1)}},
		{{"a": 1}, {"a": json.Number("1")}},
		{map[string]any{}, nil},
		{{"a": []string{"s1", "s2"}}, {"a": []any{"s1", "s2"}}},
		{{"a": map[string]string{"x": "y"}}, {"a": map[string]any{"x": "y"}}},
	}
	for i, pair := range same {
		if fp, want := argFingerprint(pair[0]), argFingerprint(pair[1]); fp != want {
			t.Fatalf("%d: %v and %v should be one call: %s != %s", i, pair[0], pair[1], fp, want)
		}
	}
	differ := [][2]map[string]any{
		{{"a": []any{1, 2}}, {"a": []any{2, 1}}},
		{{"a": []any{"深夜", "通勤"}}, {"a": []any{"通勤", "深夜"}}},
		{{"a": 1}, {"a": 2}},
		{{"a": "1"}, {"a": 1}},
		{{"a": nil}, {}},
		{{"a": ""}, {}},
		{{"a": "跑步"}, {"a": "跑步 "}},
		{{"a": true}, {"a": "true"}},
	}
	for i, pair := range differ {
		if fp, other := argFingerprint(pair[0]), argFingerprint(pair[1]); fp == other {
			t.Fatalf("%d: %v and %v should differ", i, pair[0], pair[1])
		}
	}
}

// The store keeps only the hash: the arguments (playlist names, searches) never
// land in it, and neither does anything that would let them be read back.
func TestIdemStoresOnlyTheHash(t *testing.T) {
	var kept []any
	var walk func(v any)
	walk = func(v any) {
		kept = append(kept, v)
		switch x := v.(type) {
		case map[string]any:
			for _, val := range x {
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	r, _, _ := idemServer(t, func(map[string]any, int) (any, error) { return map[string]any{"ok": true}, nil })
	secret := "跑步歌单-别记我"
	inv(t, r, SourceMCP, "create_thing", map[string]any{"name": secret, "idempotency_key": "k"})
	rp := r.Replays()
	rp.mu.Lock()
	fps := make([]string, 0, len(rp.calls))
	for _, c := range rp.calls {
		fps = append(fps, c.fp)
		walk(c.fp)
	}
	rp.mu.Unlock()
	for _, v := range kept {
		if s, ok := v.(string); ok && strings.Contains(s, secret) {
			t.Fatalf("the store kept an argument value: %q", s)
		}
	}
	for _, fp := range fps {
		if len(fp) != 64 {
			t.Fatalf("a stored fingerprint is not a bare sha256: %q", fp)
		}
	}
}

// A conflict is decided before the first call's result: a repeat racing a call that
// is still waiting on the window with other arguments is refused at once, and the
// first call still gets its result.
func TestIdemConflictWhileFirstRuns(t *testing.T) {
	clk := &idemClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	release := make(chan struct{})
	running := make(chan struct{}, 4)
	var calls atomic.Int64
	r := NewRegistry()
	r.SetReplays(NewReplays(clk.Now))
	r.MustRegister(Tool{
		Name: "create_thing", Risk: RiskWrite, Idempotent: true, Description: "d",
		Schema: objSchemaOf([]string{"name"}, map[string]any{"name": strPropOf("the name")}),
		Call: func(context.Context, map[string]any) (any, error) {
			n := calls.Add(1)
			running <- struct{}{}
			<-release
			return map[string]any{"id": n}, nil
		},
	})
	type outcome struct {
		res  any
		terr *ToolError
	}
	done := make(chan outcome, 4)
	first := map[string]any{"name": "跑步", "idempotency_key": "k"}
	go func() {
		res, terr := inv(t, r, SourceMCP, "create_thing", first)
		done <- outcome{res, terr}
	}()
	<-running // the first call holds the key
	if _, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "通勤", "idempotency_key": "k"}); terr == nil || terr.Code != CodeIdemConflict {
		t.Fatalf("a conflicting repeat while the first runs: %v", terr)
	}
	// Same arguments while it runs: waits for it and shares its result.
	go func() {
		res, terr := inv(t, r, SourceMCP, "create_thing", map[string]any{"name": "跑步", "idempotency_key": "k"})
		done <- outcome{res, terr}
	}()
	close(release)
	for i := 0; i < 2; i++ {
		o := <-done
		if o.terr != nil {
			t.Fatalf("%v", o.terr.Text())
		}
		if m := o.res.(map[string]any); m["id"] != int64(1) {
			t.Fatalf("result %v", m)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("ran %d times", calls.Load())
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

// A call the user declined in the window (or that had no window) did nothing: the
// same request asked again runs again — the user may have changed their mind —
// instead of getting the stored "declined" back (found by e2e plugins P07: the
// assistant's second "install it" in the same conversation never showed the dialog).
func TestReplaysForgetWhatDidNotRun(t *testing.T) {
	for _, code := range []string{CodeRejected, CodeUIOffline} {
		r := NewReplays(nil)
		runs := 0
		fn := func() (any, *ToolError) { runs++; return nil, New(code, "no", "") }
		ok := func() *ToolError { return nil }
		r.Do(SourceApp, "install_plugin", "k1", "fp", ok, fn)
		r.Do(SourceApp, "install_plugin", "k1", "fp", ok, fn)
		if runs != 2 {
			t.Fatalf("%s: a declined call was replayed instead of asked again (runs=%d)", code, runs)
		}
	}
	// any other failure is still the answer for a repeat: it may have done its side effect
	r := NewReplays(nil)
	runs := 0
	fn := func() (any, *ToolError) { runs++; return nil, New(CodeUITimeout, "late", "") }
	ok := func() *ToolError { return nil }
	r.Do(SourceApp, "play", "k2", "fp", ok, fn)
	r.Do(SourceApp, "play", "k2", "fp", ok, fn)
	if runs != 1 {
		t.Fatalf("a timed-out call ran twice (runs=%d)", runs)
	}
}
