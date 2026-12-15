package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "sk-secret-TEST-KEY-123456"

// fakeModel serves scripted SSE lines and records the last request.
type fakeModel struct {
	mu      sync.Mutex
	status  int
	body    string   // non-2xx body
	lines   []string // data payloads, written as "data: X\n\n"
	noDone  bool
	hang    time.Duration // sleep before headers
	stall   bool          // after lines, block until the client goes away
	lastReq map[string]any
	auth    string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	_ = json.Unmarshal(raw, &f.lastReq)
	f.auth = r.Header.Get("Authorization")
	f.mu.Unlock()
	if r.URL.Path != "/v1/chat/completions" {
		http.NotFound(w, r)
		return
	}
	if f.hang > 0 {
		select {
		case <-time.After(f.hang):
		case <-r.Context().Done():
			return
		}
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fl := w.(http.Flusher)
	for _, l := range f.lines {
		fmt.Fprintf(w, "data: %s\n\n", l)
		fl.Flush()
	}
	if f.stall {
		<-r.Context().Done()
		return
	}
	if !f.noDone {
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
}

func newClient(t *testing.T, f *fakeModel) (*Client, *bytes.Buffer) {
	t.Helper()
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	var logs bytes.Buffer
	var mu sync.Mutex
	c := &Client{BaseURL: ts.URL + "/v1/", APIKey: testKey, Model: "m1", Idle: 2 * time.Second,
		Logf: func(format string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprintf(&logs, format+"\n", args...)
		}}
	return c, &logs
}

func chunk(delta string, finish string) string {
	fr := "null"
	if finish != "" {
		fr = `"` + finish + `"`
	}
	return `{"choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + fr + `}]}`
}

func assertNoKey(t *testing.T, logs *bytes.Buffer, err error) {
	t.Helper()
	if strings.Contains(logs.String(), testKey) {
		t.Fatalf("key in logs: %s", logs.String())
	}
	if err != nil && strings.Contains(err.Error(), testKey) {
		t.Fatalf("key in error: %v", err)
	}
}

func TestChatText(t *testing.T) {
	f := &fakeModel{lines: []string{
		chunk(`{"role":"assistant","content":""}`, ""),
		chunk(`{"content":"你"}`, ""),
		chunk(`{"reasoning_content":"想一想"}`, ""),
		chunk(`{"content":"好"}`, "stop"),
		`{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
	}}
	c, logs := newClient(t, f)
	var deltas []string
	res, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: Str("hi")}}}, func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "你好" || strings.Join(deltas, "|") != "你|好" || res.FinishReason != "stop" {
		t.Fatalf("%+v %v", res, deltas)
	}
	if strings.Contains(res.Content, "想") {
		t.Fatal("reasoning leaked")
	}
	if res.Usage == nil || res.Usage.TotalTokens != 7 {
		t.Fatalf("usage %+v", res.Usage)
	}
	if f.auth != "Bearer "+testKey {
		t.Fatalf("auth %q", f.auth)
	}
	req := f.lastReq
	if req["stream"] != true || req["model"] != "m1" {
		t.Fatalf("req %v", req)
	}
	for _, k := range []string{"tools", "tool_choice", "parallel_tool_calls"} {
		if _, ok := req[k]; ok {
			t.Fatalf("%s sent: %v", k, req)
		}
	}
	assertNoKey(t, logs, nil)
}

func TestChatToolCallFragments(t *testing.T) {
	f := &fakeModel{lines: []string{
		chunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"search_songs","arguments":""}}]}`, ""),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"query\""}}]}`, ""),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":":\"晴天\"}"}}]}`, ""),
		chunk(`{}`, "tool_calls"),
	}}
	c, _ := newClient(t, f)
	tools := []ToolDef{{Name: "search_songs", Description: "d", Parameters: map[string]any{"type": "object"}}}
	res, err := c.Chat(context.Background(), Request{Tools: tools}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].Function.Name != "search_songs" ||
		res.ToolCalls[0].Function.Arguments != `{"query":"晴天"}` || res.FinishReason != "tool_calls" {
		t.Fatalf("%+v", res)
	}
	sent := f.lastReq["tools"].([]any)[0].(map[string]any)
	if sent["type"] != "function" || sent["function"].(map[string]any)["name"] != "search_songs" {
		t.Fatalf("tools wire %v", sent)
	}
}

func TestChatParallelCallsAndMissingID(t *testing.T) {
	f := &fakeModel{lines: []string{
		chunk(`{"tool_calls":[{"index":0,"function":{"name":"a","arguments":"{\"x\":"}},{"index":1,"function":{"name":"b"}}]}`, ""),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}`, ""),
		chunk(`{}`, "tool_calls"),
	}, noDone: true}
	c, _ := newClient(t, f)
	res, err := c.Chat(context.Background(), Request{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("%+v", res.ToolCalls)
	}
	a, b := res.ToolCalls[0], res.ToolCalls[1]
	if a.Function.Name != "a" || a.Function.Arguments != `{"x":1}` || b.Function.Name != "b" || b.Function.Arguments != "{}" {
		t.Fatalf("%+v", res.ToolCalls)
	}
	if !strings.HasPrefix(a.ID, "call_") || !strings.HasPrefix(b.ID, "call_") || a.ID == b.ID {
		t.Fatalf("ids %q %q", a.ID, b.ID)
	}
}

func TestChatNoIndexFragments(t *testing.T) {
	f := &fakeModel{lines: []string{
		chunk(`{"tool_calls":[{"id":"x1","function":{"name":"a","arguments":"{}"}}]}`, ""),
		chunk(`{"tool_calls":[{"id":"x2","function":{"name":"b","arguments":"{}"}}]}`, "tool_calls"),
	}}
	c, _ := newClient(t, f)
	res, err := c.Chat(context.Background(), Request{}, nil)
	if err != nil || len(res.ToolCalls) != 2 || res.ToolCalls[1].ID != "x2" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestChatHTTPErrors(t *testing.T) {
	cases := map[int]string{
		401: CodeAuth, 403: CodeAuth, 404: CodeNotFound, 429: CodeRateLimited,
		500: CodeServer, 503: CodeServer, 400: CodeBadRequest,
	}
	for status, code := range cases {
		f := &fakeModel{status: status, body: `{"error":{"message":"bad key ` + testKey + `"}}`}
		c, logs := newClient(t, f)
		_, err := c.Chat(context.Background(), Request{}, nil)
		var me *Error
		if !errors.As(err, &me) || me.Code != code || me.Message == "" {
			t.Fatalf("%d: %v", status, err)
		}
		if strings.Contains(me.Message, "bad key") {
			t.Fatalf("raw text in message: %v", me)
		}
		if !strings.Contains(logs.String(), "bad key ***") {
			t.Fatalf("%d: log %q", status, logs.String())
		}
		assertNoKey(t, logs, err)
	}
	// wrong path is a 404 as well
	f := &fakeModel{}
	c, _ := newClient(t, f)
	c.BaseURL = strings.TrimSuffix(c.BaseURL, "/v1/") + "/nope"
	_, err := c.Chat(context.Background(), Request{}, nil)
	var me *Error
	if !errors.As(err, &me) || me.Code != CodeNotFound || me.Message != "接口地址或模型名不对" {
		t.Fatal(err)
	}
}

func TestChatBrokenStream(t *testing.T) {
	f := &fakeModel{lines: []string{chunk(`{"content":"半"}`, "")}, noDone: true}
	c, logs := newClient(t, f)
	got := ""
	_, err := c.Chat(context.Background(), Request{}, func(s string) { got += s })
	var me *Error
	if !errors.As(err, &me) || me.Code != CodeBadResponse || got != "半" {
		t.Fatalf("%v %q", err, got)
	}
	assertNoKey(t, logs, err)

	f = &fakeModel{lines: []string{`<html>`}}
	c, _ = newClient(t, f)
	if _, err := c.Chat(context.Background(), Request{}, nil); !errors.As(err, &me) || me.Code != CodeBadResponse {
		t.Fatal(err)
	}
	f = &fakeModel{lines: []string{`{"error":{"message":"overloaded"}}`}}
	c, _ = newClient(t, f)
	if _, err := c.Chat(context.Background(), Request{}, nil); !errors.As(err, &me) || me.Code != CodeServer {
		t.Fatal(err)
	}
}

func TestChatTimeouts(t *testing.T) {
	f := &fakeModel{hang: 2 * time.Second}
	c, logs := newClient(t, f)
	c.Idle = 150 * time.Millisecond
	start := time.Now()
	_, err := c.Chat(context.Background(), Request{}, nil)
	var me *Error
	if !errors.As(err, &me) || me.Code != CodeUnreachable || me.Message != "连不上模型服务" {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("header timeout too slow")
	}
	assertNoKey(t, logs, err)

	f = &fakeModel{lines: []string{chunk(`{"content":"a"}`, "")}, stall: true}
	c, _ = newClient(t, f)
	c.Idle = 150 * time.Millisecond
	if _, err := c.Chat(context.Background(), Request{}, nil); !errors.As(err, &me) || me.Code != CodeUnreachable {
		t.Fatalf("idle: %v", err)
	}
}

func TestChatUnreachableAndCancel(t *testing.T) {
	c := &Client{BaseURL: "http://127.0.0.1:1/v1", APIKey: testKey, Model: "m", Logf: func(string, ...any) {}}
	_, err := c.Chat(context.Background(), Request{}, nil)
	var me *Error
	if !errors.As(err, &me) || me.Code != CodeUnreachable {
		t.Fatal(err)
	}
	f := &fakeModel{lines: []string{chunk(`{"content":"a"}`, "")}, stall: true}
	c2, _ := newClient(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, err := c2.Chat(ctx, Request{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := (&Client{}).Chat(context.Background(), Request{}, nil); !errors.As(err, &me) || me.Code != CodeNotConfig {
		t.Fatal(err)
	}
}

func TestNoKeyHeaderWhenEmpty(t *testing.T) {
	f := &fakeModel{lines: []string{chunk(`{"content":"ok"}`, "stop")}}
	c, _ := newClient(t, f)
	c.APIKey = ""
	if _, err := c.Chat(context.Background(), Request{}, nil); err != nil {
		t.Fatal(err)
	}
	if f.auth != "" {
		t.Fatalf("auth %q", f.auth)
	}
}

// F2: an absurd index must not grow the call list (memory) or panic (negative).
func TestChatToolCallIndexBounds(t *testing.T) {
	f := &fakeModel{lines: []string{
		chunk(`{"tool_calls":[{"index":0,"id":"ok1","function":{"name":"a","arguments":"{}"}}]}`, ""),
		chunk(`{"tool_calls":[{"index":100000000,"id":"big","function":{"name":"b","arguments":"{}"}}]}`, ""),
		chunk(`{"tool_calls":[{"index":100000000,"function":{"arguments":"x"}}]}`, ""),
		chunk(`{"tool_calls":[{"index":-1,"id":"neg","function":{"name":"c","arguments":"{}"}}]}`, ""),
		chunk(`{"tool_calls":[{"index":64,"id":"edge","function":{"name":"d","arguments":"{}"}}]}`, "tool_calls"),
	}}
	c, logs := newClient(t, f)
	res, err := c.Chat(context.Background(), Request{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 2 || res.ToolCalls[0].ID != "ok1" || res.ToolCalls[1].ID != "edge" {
		t.Fatalf("%+v", res.ToolCalls)
	}
	if n := strings.Count(logs.String(), "tool_call index"); n != 2 {
		t.Fatalf("want one log line per bad index, got %d: %s", n, logs.String())
	}
}
