package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// D-50: a retried write call carrying the same idempotency_key runs once.

// fakeWindow is a fake OpenTone window: it acks every command with ack and counts
// the commands it saw. It answers on a goroutine until stop is closed.
type fakeWindow struct {
	t    *testing.T
	s    *Server
	mu   sync.Mutex
	seen []map[string]any
	stop chan struct{}
}

func openWindow(t *testing.T, s *Server, ack func(id string, cmd map[string]any) agentAck) *fakeWindow {
	t.Helper()
	w := &fakeWindow{t: t, s: s, stop: make(chan struct{})}
	sub := s.agentHub.Subscribe()
	t.Cleanup(func() {
		close(w.stop)
		s.agentHub.Unsubscribe(sub)
	})
	go func() {
		for {
			select {
			case <-w.stop:
				return
			case ev, ok := <-sub.C:
				if !ok || ev.Name != "command" {
					continue
				}
				var cmd map[string]any
				if err := json.Unmarshal(ev.Data, &cmd); err != nil {
					continue
				}
				w.mu.Lock()
				w.seen = append(w.seen, cmd)
				w.mu.Unlock()
				id, _ := cmd["id"].(string)
				// Off the subscriber goroutine: finishAgent hands the ack to the
				// waiting caller, which may reach for the hub again.
				go s.finishAgent(id, ack(id, cmd))
			}
		}
	}()
	return w
}

func (w *fakeWindow) commands() []map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]map[string]any(nil), w.seen...)
}

// mcpCallWindow is mcpCall for a server built by testAgentServer (no token gate).
func mcpCallWindow(t *testing.T, s *Server, name string, args map[string]any) (text string, isErr bool, structured map[string]any) {
	t.Helper()
	rr := gateDo(t, s, http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if rr.Code != 200 {
		t.Fatalf("mcp %s %d %s", name, rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	result, _ := body["result"].(map[string]any)
	if result == nil {
		t.Fatalf("no result %s", rr.Body.String())
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no content %s", rr.Body.String())
	}
	text, _ = content[0].(map[string]any)["text"].(string)
	isErr, _ = result["isError"].(bool)
	structured, _ = result["structuredContent"].(map[string]any)
	return text, isErr, structured
}

func idemPlaylistServer(t *testing.T) (*Server, string) {
	t.Helper()
	s := testAgentServer(t)
	enableMCPWrite(t, s)
	enableDownloadMCP(t, s, true)
	return s, seedRef(s, "done", true)
}

func TestIdempotencySameKeyRunsOnce(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	w := openWindow(t, s, func(id string, cmd map[string]any) agentAck {
		args := cmd["args"].(map[string]any)
		name, _ := args["name"].(string)
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-1","name":"` + name + `"}`)}
	})
	args := map[string]any{"name": "深夜", "song_refs": []any{ref}, "idempotency_key": "run-1"}
	_, isErr, first := mcpCallWindow(t, s, "create_playlist", args)
	if isErr || first["id"] != "pl-1" || first["replayed"] != nil {
		t.Fatalf("first %v err=%v", first, isErr)
	}
	text, isErr, second := mcpCallWindow(t, s, "create_playlist", args)
	if isErr || second["id"] != "pl-1" || second["replayed"] != true {
		t.Fatalf("second %v err=%v", second, isErr)
	}
	if !strings.Contains(text, `"replayed":true`) {
		t.Fatalf("the model's text does not say it is a replay: %s", text)
	}
	if n := len(w.commands()); n != 1 {
		t.Fatalf("the window got %d commands", n)
	}
}

func TestIdempotencyDifferentKeysRunEach(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	seq := 0
	var mu sync.Mutex
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		mu.Lock()
		defer mu.Unlock()
		seq++
		return agentAck{OK: true, Result: json.RawMessage(fmt.Sprintf(`{"id":"pl-%d"}`, seq))}
	})
	for _, key := range []string{"a", "b"} {
		_, isErr, res := mcpCallWindow(t, s, "create_playlist", map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": key})
		if isErr || res["replayed"] != nil {
			t.Fatalf("key %s: %v err=%v", key, res, isErr)
		}
	}
	if n := len(w.commands()); n != 2 {
		t.Fatalf("two keys made %d commands", n)
	}
	// One key under another source (cli through /api/tools/call) is another operation.
	rr := gateDo(t, s, http.MethodPost, "/api/tools/call", map[string]any{
		"source": "cli", "name": "create_playlist",
		"arguments": map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "a"},
	})
	// A replay would carry replayed: true; running is a new, unmarked result.
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"ok":true`) || strings.Contains(rr.Body.String(), "replayed") {
		t.Fatalf("cli key was treated as the mcp one: %d %s", rr.Code, rr.Body.String())
	}
}

// D-50: the same key with other arguments is refused, not answered with the first
// result. The external caller's route is the one that could still send this.
func TestIdempotencySameKeyOtherArgsConflicts(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	w := openWindow(t, s, func(id string, cmd map[string]any) agentAck {
		name, _ := cmd["args"].(map[string]any)["name"].(string)
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-1","name":"` + name + `"}`)}
	})
	first := map[string]any{"name": "深夜", "song_refs": []any{ref}, "idempotency_key": "run-1"}
	if _, isErr, res := mcpCallWindow(t, s, "create_playlist", first); isErr || res["id"] != "pl-1" {
		t.Fatalf("first %v err=%v", res, isErr)
	}
	other := map[string]any{"name": "通勤", "song_refs": []any{ref}, "idempotency_key": "run-1"}
	text, isErr, _ := mcpCallWindow(t, s, "create_playlist", other)
	if !isErr {
		t.Fatalf("the different arguments were not refused: %v", text)
	}
	if !strings.Contains(text, "参数不同") || !strings.Contains(text, "换一个新的 key") {
		t.Fatalf("the model's text does not say what to do: %s", text)
	}
	if n := len(w.commands()); n != 1 {
		t.Fatalf("the refused call reached the window: %d commands", n)
	}
	// The first result is intact: the same call again still replays it.
	_, isErr, again := mcpCallWindow(t, s, "create_playlist", first)
	if isErr || again["id"] != "pl-1" || again["name"] != "深夜" || again["replayed"] != true {
		t.Fatalf("replay after a conflict %v err=%v", again, isErr)
	}
	if n := len(w.commands()); n != 1 {
		t.Fatalf("a replay published a command: %d", n)
	}
}

// The same arguments written in another key order are the same call, and an array
// in another order is not (D-50). The order has to come from the request body: a
// Go map has none.
func TestIdempotencyConflictKeyOrder(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-1"}`)}
	})
	call := func(raw string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/tools/call", strings.NewReader(raw))
		req.Header.Set("X-Token", "t")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != 200 {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}
	// The same call, its keys written in another order: a replay.
	sent1 := `{"source":"cli","name":"create_playlist","arguments":{"name":"深夜","song_refs":["` + ref + `"],"idempotency_key":"order-1"}}`
	if body := call(sent1); strings.Contains(body, "replayed") {
		t.Fatalf("first: %s", body)
	}
	sent2 := `{"source":"cli","name":"create_playlist","arguments":{"idempotency_key":"order-1","song_refs":["` + ref + `"],"name":"深夜"}}`
	if body := call(sent2); !strings.Contains(body, `"replayed":true`) {
		t.Fatalf("another key order was not a replay: %s", body)
	}
	// The same songs in another array order: another call, and under this key a conflict.
	sent3 := `{"source":"cli","name":"create_playlist","arguments":{"name":"深夜","song_refs":["` + ref + `","x"],"idempotency_key":"order-2"}}`
	if body := call(sent3); strings.Contains(body, "replayed") || strings.Contains(body, "idempotency_conflict") {
		t.Fatalf("first array order: %s", body)
	}
	sent4 := `{"source":"cli","name":"create_playlist","arguments":{"name":"深夜","song_refs":["x","` + ref + `"],"idempotency_key":"order-2"}}`
	if body := call(sent4); !strings.Contains(body, `"code":"idempotency_conflict"`) {
		t.Fatalf("another array order was not refused: %s", body)
	}
	// One command for all four: the replay, and the refusal, changed nothing.
	if n := len(w.commands()); n != 1 {
		t.Fatalf("the window saw %d commands, want 1", n)
	}
}

func TestIdempotencyNoKeyIsToday(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl"}`)}
	})
	for i := 0; i < 2; i++ {
		text, isErr, res := mcpCallWindow(t, s, "create_playlist", map[string]any{"name": "x", "song_refs": []any{ref}})
		if isErr || res["replayed"] != nil || strings.Contains(text, "replayed") {
			t.Fatalf("call %d: %v err=%v", i, res, isErr)
		}
	}
	if n := len(w.commands()); n != 2 {
		t.Fatalf("unkeyed calls made %d commands", n)
	}
	// Nor does the command carry a key the window did not send.
	for _, cmd := range w.commands() {
		if _, has := cmd["idempotency_key"]; has {
			t.Fatalf("unkeyed command carried one: %v", cmd)
		}
	}
}

func TestIdempotencyExpires(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var clkMu sync.Mutex
	s.SetNowFunc(func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		clkMu.Lock()
		now = now.Add(d)
		clkMu.Unlock()
		commandGrace = tools.KeyWindow - d // the window commands' grace, same clock
	}
	t.Cleanup(func() { commandGrace = tools.KeyWindow })
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl"}`)}
	})
	args := map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "k"}
	mcpCallWindow(t, s, "create_playlist", args)
	advance(tools.KeyWindow + time.Minute)
	_, isErr, res := mcpCallWindow(t, s, "create_playlist", args)
	if isErr || res["replayed"] != nil {
		t.Fatalf("after the window %v err=%v", res, isErr)
	}
	if n := len(w.commands()); n != 2 {
		t.Fatalf("expired key did not run again: %d commands", n)
	}
}

func TestIdempotencyBadKeyRefused(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl"}`)}
	})
	for _, key := range []string{strings.Repeat("k", 65), "has space", "中文", "a\tb"} {
		text, isErr, _ := mcpCallWindow(t, s, "create_playlist", map[string]any{
			"name": "x", "song_refs": []any{ref}, "idempotency_key": key,
		})
		if !isErr || !strings.Contains(text, "idempotency_key") {
			t.Fatalf("key %q: %q err=%v", key, text, isErr)
		}
	}
	if n := len(w.commands()); n != 0 {
		t.Fatalf("a refused key reached the window %d times", n)
	}
}

func TestIdempotencyConcurrentSameKey(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	release := make(chan struct{})
	var once sync.Once
	w := openWindow(t, s, func(string, map[string]any) agentAck {
		once.Do(func() { <-release })
		return agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-only"}`)}
	})
	args := map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "race"}
	const n = 6
	var wg sync.WaitGroup
	results := make([]map[string]any, n)
	errs := make([]bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, isErr, res := mcpCallWindow(t, s, "create_playlist", args)
			results[i], errs[i] = res, isErr
		}(i)
	}
	waitFor(t, func() bool { return len(w.commands()) >= 1 })
	time.Sleep(100 * time.Millisecond) // the other requests reach the key and wait
	close(release)
	wg.Wait()
	if n := len(w.commands()); n != 1 {
		t.Fatalf("%d commands under one key", n)
	}
	for i := range results {
		if errs[i] || results[i]["id"] != "pl-only" {
			t.Fatalf("caller %d: %v err=%v", i, results[i], errs[i])
		}
	}
}

// The case the key is for: the window confirms the first command too late, the
// tool answers ui_timeout, and the retry under the same key must not publish a
// second command even while the first one is still pending.
func TestIdempotencyAfterTimeoutNoSecondCommand(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	var firstID string
	var mu sync.Mutex
	waiting := make(chan struct{}, 4)
	sub := s.agentHub.Subscribe()
	t.Cleanup(func() { s.agentHub.Unsubscribe(sub) })
	go func() {
		for ev := range sub.C {
			if ev.Name != "command" {
				continue
			}
			var cmd struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(ev.Data, &cmd)
			mu.Lock()
			if firstID == "" {
				firstID = cmd.ID
			}
			mu.Unlock()
			// Hold the first, like a user who has not answered yet.
			waiting <- struct{}{}
		}
	}()
	args := map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "slow"}
	// First call: the window holds its command past the tool's timeout. It is expected to
	// end with ui_timeout; if it has not returned by the time this test does, it must still
	// not reach t after the test is done (testing.T panics once its test has returned).
	first := make(chan struct{})
	go func() {
		defer close(first)
		defer func() { _ = recover() }()
		_, _, _ = mcpCallWindow(t, s, "create_playlist", args)
	}()
	t.Cleanup(func() { <-first })
	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		t.Fatal("no command")
	}
	// Second call, same key: it cannot run (the first is in flight) and must not
	// publish. It ends with ui_timeout once the first command's answer comes.
	done := make(chan struct{}, 1)
	var text string
	go func() {
		defer func() { _ = recover() }()
		text, _, _ = mcpCallWindow(t, s, "create_playlist", args)
		done <- struct{}{}
	}()
	select {
	case <-waiting:
		t.Fatalf("the retry published a second command")
	case <-time.After(300 * time.Millisecond):
	}
	mu.Lock()
	id := firstID
	mu.Unlock()
	s.finishAgent(id, agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-slow"}`)})
	<-done
	if !strings.Contains(text, "pl-slow") {
		t.Fatalf("the retry got %q", text)
	}
	select {
	case <-waiting:
		t.Fatalf("a command was published after the ack")
	default:
	}
}

// The user that the whole thing is for: the window never answers the first
// command within the tool's timeout, the user takes longer than KeyWindow to
// click, and only then the model retries under the same key. The key is gone from
// the replay table by then, but the first command is still waiting: the repeat
// must wait for it, not send a second one.
func TestIdempotencyRetryAfterWindowWhileCommandWaits(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	var clkMu sync.Mutex
	s.SetNowFunc(func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		clkMu.Lock()
		now = now.Add(d)
		clkMu.Unlock()
		commandGrace = tools.KeyWindow - d
	}
	t.Cleanup(func() { commandGrace = tools.KeyWindow })

	var mu sync.Mutex
	var firstID string
	got := make(chan string, 4)
	sub := s.agentHub.Subscribe()
	t.Cleanup(func() { s.agentHub.Unsubscribe(sub) })
	go func() {
		for ev := range sub.C {
			if ev.Name != "command" {
				continue
			}
			var cmd struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(ev.Data, &cmd)
			mu.Lock()
			if firstID == "" {
				firstID = cmd.ID
			}
			mu.Unlock()
			got <- cmd.ID
		}
	}()
	args := map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "waited"}
	callsDone := make(chan struct{}, 2)
	go func() {
		defer func() { _ = recover(); callsDone <- struct{}{} }()
		_, _, _ = mcpCallWindow(t, s, "create_playlist", args)
	}()
	t.Cleanup(func() { <-callsDone; <-callsDone }) // both calls have returned: neither reaches t after the test
	var id string
	select {
	case id = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("no command")
	}
	advance(tools.KeyWindow + time.Minute) // the user takes ages to click
	done := make(chan struct{})
	var (
		text   string
		retErr bool
	)
	go func() {
		defer close(done)
		defer func() { _ = recover(); callsDone <- struct{}{} }()
		text, retErr, _ = mcpCallWindow(t, s, "create_playlist", args)
	}()
	select {
	case <-got:
		t.Fatal("the retry sent a second command")
	case <-time.After(200 * time.Millisecond):
	}
	s.finishAgent(id, agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-waited"}`)})
	<-done
	if retErr || !strings.Contains(text, "pl-waited") {
		t.Fatalf("the retry got %q err=%v", text, retErr)
	}
	select {
	case <-got:
		t.Fatal("a command was sent after the answer")
	default:
	}
}

// A joined call whose request is cancelled while it waits gets ui_timeout (the
// command may have run) and does not keep the entry or the wait alive.
func TestIdempotencyJoinCancelled(t *testing.T) {
	s, ref := idemPlaylistServer(t)
	var mu sync.Mutex
	var firstID string
	command := make(chan struct{}, 4)
	sub := s.agentHub.Subscribe()
	t.Cleanup(func() { s.agentHub.Unsubscribe(sub) })
	go func() {
		for ev := range sub.C {
			if ev.Name != "command" {
				continue
			}
			var cmd struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(ev.Data, &cmd)
			mu.Lock()
			if firstID == "" {
				firstID = cmd.ID
			}
			mu.Unlock()
			command <- struct{}{}
		}
	}()
	args := map[string]any{"name": "x", "song_refs": []any{ref}, "idempotency_key": "cancel"}
	go func() { _, _, _ = mcpCallWindow(t, s, "create_playlist", args) }()
	select {
	case <-command:
	case <-time.After(2 * time.Second):
		t.Fatal("no command")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, terr := s.toolReg.Invoke(ctx, tools.Caller{Source: tools.SourceMCP}, "create_playlist", args)
	if terr == nil || terr.Code != tools.CodeUITimeout {
		t.Fatalf("got %v", terr)
	}
	select {
	case <-command:
		t.Fatal("the cancelled call sent a command")
	default:
	}
	mu.Lock()
	id := firstID
	mu.Unlock()
	s.finishAgent(id, agentAck{OK: true, Result: json.RawMessage(`{"id":"pl-c"}`)})
}

func TestIdempotencyDownloadSameKeyQueuesOnce(t *testing.T) {
	s := testAgentServer(t)
	enableDownloadMCP(t, s, true)
	ref := seedRef(s, "done", true)
	args := map[string]any{"song_refs": []any{ref}, "idempotency_key": "dl-1"}
	_, isErr, first := mcpCallWindow(t, s, "download_songs", args)
	if isErr {
		t.Fatalf("first: %v", first)
	}
	before := len(s.downloads.List())
	_, isErr, second := mcpCallWindow(t, s, "download_songs", args)
	if isErr || second["replayed"] != true {
		t.Fatalf("second: %v err=%v", second, isErr)
	}
	if after := len(s.downloads.List()); after != before {
		t.Fatalf("the retry queued again: %d -> %d", before, after)
	}
}

// The in-app conversation (D-50). The runtime keys every changing call itself: the
// session plus a fingerprint of the call, whatever the model sent. A model-chosen
// key must not be what decides, or two different intents under one key would share
// one result.
func TestIdempotencyAppKeyIsTheRuntime(t *testing.T) {
	e := newAgentEnv(t, "auto")
	win := e.openWindow(t)
	sid := e.newSession(t)
	e.model.steps = []step{
		modelCalls("create_playlist", fixed(`{"name":"深夜","idempotency_key":"model-1"}`)),
		say("建好了"),
		// Two calls with the same arguments in one turn: one operation, one command.
		func(context.Context, provider.Request, func(string)) (*provider.Response, error) {
			return &provider.Response{FinishReason: "tool_calls", ToolCalls: []provider.ToolCall{
				{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{"name":"同名"}`}},
				{ID: "c2", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{"name":"同名"}`}},
			}}, nil
		},
		say("又建好了"),
	}
	e.send(t, sid, "建个歌单", nil)
	cmds := win.ops()
	if len(cmds) != 1 || cmds[0].Op != "playlist.create" {
		t.Fatalf("cmds %v", cmds)
	}
	key, _ := cmds[0].Keys["idempotency_key"].(string)
	if !strings.HasPrefix(key, "conv-"+sid+"-") || strings.Contains(key, "model-1") {
		t.Fatalf("the window got a key that is not the runtime's: %q", key)
	}
	e.send(t, sid, "再建一次同名的", nil)
	if n := len(win.ops()); n != 2 {
		t.Fatalf("a repeated call sent a second command: %d commands in all", n)
	}
}

// The model sees no idempotency_key: the runtime decides it.
func TestIdempotencyAppSchemaHasNoKey(t *testing.T) {
	e := newAgentEnv(t, "auto")
	e.model.steps = []step{say("好")}
	e.send(t, e.newSession(t), "你好", nil)
	reqs := e.model.requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	for _, def := range reqs[0].Tools {
		props, _ := def.Parameters["properties"].(map[string]any)
		if _, has := props["idempotency_key"]; has {
			t.Fatalf("%s offers idempotency_key to the model", def.Name)
		}
	}
}

func TestIdempotencyAppKeyFilledIn(t *testing.T) {
	e := newAgentEnv(t, "auto")
	win := e.openWindow(t)
	sid := e.newSession(t)
	e.model.steps = []step{
		modelCalls("create_playlist", fixed(`{"name":"深夜"}`)),
		say("建好了"),
	}
	e.send(t, sid, "建个歌单", nil)
	key, _ := win.ops()[0].Keys["idempotency_key"].(string)
	if !strings.HasPrefix(key, "conv-"+sid+"-") || len(key) > 64 {
		t.Fatalf("runtime key %q", key)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
