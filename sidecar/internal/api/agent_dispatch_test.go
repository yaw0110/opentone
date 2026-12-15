package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// nextCommand returns the next "command" event. The hub also carries "local" and "plugins"
// status events (a scan or plugin load can land at any moment), which these tests ignore.
func nextCommand(c <-chan sse.Event) sse.Event {
	for ev := range c {
		if ev.Name == "command" {
			return ev
		}
	}
	return sse.Event{}
}

func testAgentServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	s, err := New(Options{
		Token:    "t",
		Config:   filepath.Join(dir, "config.toml"),
		DataDir:  filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	return s
}

func TestAgentOpTimeout(t *testing.T) {
	if agentOpTimeout("playlist.delete") != 70*time.Second || agentOpTimeout("download.confirm") != 70*time.Second {
		t.Fatalf("confirm %s %s", agentOpTimeout("playlist.delete"), agentOpTimeout("download.confirm"))
	}
	if agentOpTimeout("playlist.add") != 10*time.Second || agentOpTimeout("player.play") != 10*time.Second {
		t.Fatal("default timeout")
	}
}

func TestDispatchNoSubscriber(t *testing.T) {
	s := testAgentServer(t)
	_, err := s.dispatchToUI(context.Background(), "player.state", map[string]any{}, time.Second)
	if err == nil || err.Error() != agentUIOffline {
		t.Fatalf("got %v", err)
	}
}

func TestDispatchAckTimeoutAndLate(t *testing.T) {
	s := testAgentServer(t)
	sub := s.agentHub.Subscribe()
	defer s.agentHub.Unsubscribe(sub)

	got := make(chan string, 1)
	go func() {
		ev := nextCommand(sub.C)
		var cmd struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(ev.Data, &cmd)
		got <- cmd.ID
		time.Sleep(80 * time.Millisecond)
		s.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{"late":true}`)})
	}()

	_, err := s.dispatchToUI(context.Background(), "player.state", map[string]any{}, 30*time.Millisecond)
	// D-39: the window got the command, so the error says it may have run.
	if err == nil || err.Error() != agentUITimeout+"，"+agentUIMaybeDone {
		t.Fatalf("timeout got %v", err)
	}
	id := <-got
	if id == "" {
		t.Fatal("no id")
	}
	// The late ack must not be delivered to a later call.
	time.Sleep(80 * time.Millisecond)
	done := make(chan struct{})
	go func() {
		ev := nextCommand(sub.C)
		var cmd struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(ev.Data, &cmd)
		s.finishAgent(cmd.ID, agentAck{OK: true, Result: json.RawMessage(`{"ok":1}`)})
		close(done)
	}()
	raw, err := s.dispatchToUI(context.Background(), "player.state", nil, time.Second)
	if err != nil || string(raw) != `{"ok":1}` {
		t.Fatalf("next call %s %v", raw, err)
	}
	<-done
}

func TestDispatchAckAndConcurrent(t *testing.T) {
	s := testAgentServer(t)
	sub := s.agentHub.Subscribe()
	defer s.agentHub.Unsubscribe(sub)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 2; i++ {
			ev := nextCommand(sub.C)
			if ev.Name != "command" {
				t.Errorf("event %s", ev.Name)
				return
			}
			var cmd struct {
				ID   string         `json:"id"`
				Op   string         `json:"op"`
				Args map[string]any `json:"args"`
			}
			if json.Unmarshal(ev.Data, &cmd) != nil || cmd.ID == "" {
				t.Errorf("cmd %s", ev.Data)
				return
			}
			body, _ := json.Marshal(map[string]any{"op": cmd.Op, "n": cmd.Args["n"]})
			s.finishAgent(cmd.ID, agentAck{OK: true, Result: body})
		}
	}()

	type result struct {
		raw string
		err error
	}
	out := make(chan result, 2)
	for _, n := range []int{1, 2} {
		n := n
		go func() {
			raw, err := s.dispatchToUI(context.Background(), "playlist.add", map[string]any{"n": n}, time.Second)
			out <- result{string(raw), err}
		}()
	}
	seen := map[float64]bool{}
	for i := 0; i < 2; i++ {
		r := <-out
		if r.err != nil {
			t.Fatal(r.err)
		}
		var body struct {
			Op string  `json:"op"`
			N  float64 `json:"n"`
		}
		if json.Unmarshal([]byte(r.raw), &body) != nil || body.Op != "playlist.add" {
			t.Fatalf("body %s", r.raw)
		}
		seen[body.N] = true
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("results %v", seen)
	}
	wg.Wait()
}

func TestDispatchCommandSource(t *testing.T) {
	s := testAgentServer(t)
	sub := s.agentHub.Subscribe()
	defer s.agentHub.Unsubscribe(sub)

	read := func() map[string]any {
		t.Helper()
		ev := nextCommand(sub.C)
		var cmd map[string]any
		if json.Unmarshal(ev.Data, &cmd) != nil || cmd["id"] == "" {
			t.Fatalf("cmd %s", ev.Data)
		}
		go s.finishAgent(cmd["id"].(string), agentAck{OK: true, Result: json.RawMessage(`{}`)})
		return cmd
	}
	dispatch := func(ctx context.Context) {
		go func() {
			_, _ = s.dispatchToUI(ctx, "player.state", map[string]any{}, time.Second)
		}()
	}

	dispatch(tools.WithCaller(context.Background(), tools.Caller{Source: tools.SourceApp}))
	if read()["source"] != "app" {
		t.Fatal("app")
	}
	dispatch(tools.WithCaller(context.Background(), tools.Caller{Source: tools.SourceMCP}))
	if read()["source"] != "mcp" {
		t.Fatal("mcp")
	}
	dispatch(tools.WithCaller(context.Background(), tools.Caller{Source: tools.SourceCLI}))
	if read()["source"] != "cli" {
		t.Fatal("cli")
	}
	dispatch(context.Background())
	if _, ok := read()["source"]; ok {
		t.Fatal("source without a caller")
	}
}

// Q1: an in-app agent call tells the window which conversation it belongs to, so what it
// queues is filed under that session. MCP and CLI calls have no session, even if one is set.
func TestDispatchCommandSession(t *testing.T) {
	s := testAgentServer(t)
	sub := s.agentHub.Subscribe()
	defer s.agentHub.Unsubscribe(sub)

	run := func(c tools.Caller) map[string]any {
		t.Helper()
		go func() {
			_, _ = s.dispatchToUI(tools.WithCaller(context.Background(), c), "player.play", map[string]any{}, time.Second)
		}()
		ev := nextCommand(sub.C)
		var cmd map[string]any
		if json.Unmarshal(ev.Data, &cmd) != nil || cmd["id"] == "" {
			t.Fatalf("cmd %s", ev.Data)
		}
		go s.finishAgent(cmd["id"].(string), agentAck{OK: true, Result: json.RawMessage(`{}`)})
		return cmd
	}

	if got := run(tools.Caller{Source: tools.SourceApp, SessionID: "sess-1"})["session"]; got != "sess-1" {
		t.Fatalf("app session = %v", got)
	}
	if _, ok := run(tools.Caller{Source: tools.SourceApp})["session"]; ok {
		t.Fatal("app without a session id must not send one")
	}
	if _, ok := run(tools.Caller{Source: tools.SourceMCP, SessionID: "sess-1"})["session"]; ok {
		t.Fatal("mcp must not carry a session")
	}
	if _, ok := run(tools.Caller{Source: tools.SourceCLI})["session"]; ok {
		t.Fatal("cli must not carry a session")
	}
}
