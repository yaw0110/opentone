package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type cacheKeyFake struct {
	mu      sync.Mutex
	n       int
	withKey int
}

func (f *cacheKeyFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	key, _ := body["prompt_cache_key"].(string)
	f.mu.Lock()
	f.n++
	if key != "" {
		f.withKey++
	}
	n := f.n
	f.mu.Unlock()
	if key != "" && n == 1 {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"unknown parameter prompt_cache_key"}}`))
		return
	}
	u, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "ok"}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	})
	_, _ = w.Write([]byte("data: " + string(u) + "\n\ndata: [DONE]\n\n"))
}

func TestPromptCacheKeyRetry(t *testing.T) {
	noPromptCacheKey = sync.Map{}
	f := &cacheKeyFake{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	cli := &Client{BaseURL: ts.URL, Model: "m"}
	res, err := cli.Chat(context.Background(), Request{
		Messages:       []Message{{Role: "user", Content: Str("hi")}},
		PromptCacheKey: "sess123",
	}, nil)
	if err != nil || res == nil || res.Content != "ok" {
		t.Fatalf("%v %+v", err, res)
	}
	f.mu.Lock()
	if f.n != 2 || f.withKey != 1 {
		t.Fatalf("requests %d withKey %d", f.n, f.withKey)
	}
	f.mu.Unlock()
	_, err = cli.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: Str("again")}}, PromptCacheKey: "sess123"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if f.withKey != 1 {
		t.Fatalf("remembered disable: withKey %d", f.withKey)
	}
	f.mu.Unlock()
}
