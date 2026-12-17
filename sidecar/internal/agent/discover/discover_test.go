package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// localModel is a fake OpenAI-compatible service on one of the ports the detector looks at. A port
// already taken (the developer runs Ollama) skips the test: what it listens on is not ours to keep.
func localModel(t *testing.T, port int, models ...string) (*httptest.Server, *int32) {
	t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Skipf("port %d is in use: %v", port, err)
	}
	t.Cleanup(func() { ln.Close() })
	hits := new(int32)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		for _, m := range models {
			out.Data = append(out.Data, struct {
				ID string `json:"id"`
			}{m})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, hits
}

func TestDetectFindsLocalServices(t *testing.T) {
	old := Timeout
	Timeout = 2 * time.Second
	t.Cleanup(func() { Timeout = old })
	_, ollamaHits := localModel(t, OllamaPort, "qwen3:8b", "llama3.2")
	_, lmHits := localModel(t, LMStudioPort, "qwen/qwen3-30b")
	res, err := New("").Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(ollamaHits) != 1 || atomic.LoadInt32(lmHits) != 1 {
		t.Fatalf("each /v1/models must be asked exactly once: %d %d", *ollamaHits, *lmHits)
	}
	if len(res.Found) != 2 {
		t.Fatalf("found %+v", res.Found)
	}
	for _, f := range res.Found {
		switch f.ID {
		case "ollama":
			// the name is the catalog's (「Ollama（本机）」), the models are sorted
			if f.Name == "" || f.Models[0] != "llama3.2" || f.Models[1] != "qwen3:8b" {
				t.Errorf("ollama: %+v (models must be sorted)", f)
			}
		case "lmstudio":
			if f.Models[0] != "qwen/qwen3-30b" {
				t.Errorf("lmstudio: %+v", f)
			}
		default:
			t.Errorf("unexpected %+v", f)
		}
		if !strings.HasPrefix(f.BaseURL, "http://127.0.0.1:") || !strings.HasSuffix(f.BaseURL, "/v1") {
			t.Errorf("%s: baseURL %q", f.ID, f.BaseURL)
		}
	}
	// nothing listening on the two ports: no error, empty
	_ = res
}

func TestDetectNothing(t *testing.T) {
	res, err := New("").Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Found) != 0 || res.Found == nil {
		t.Fatalf("found %+v", res.Found)
	}
}

// A program that never answers is given up on after the per-port timeout; the other port is still
// asked (in parallel), and the slow one is not reported.
func TestDetectTimesOutPerPort(t *testing.T) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", OllamaPort))
	if err != nil {
		t.Skipf("port %d is in use: %v", OllamaPort, err)
	}
	defer ln.Close()
	go func() { // accept and say nothing
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	localModel(t, LMStudioPort, "m1")
	old := Timeout
	Timeout = 300 * time.Millisecond
	t.Cleanup(func() { Timeout = old })
	start := time.Now()
	res, err := New("").Detect(context.Background())
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("detect took %v: the ports are not asked in parallel", took)
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Found) != 1 || res.Found[0].ID != "lmstudio" {
		t.Fatalf("found %+v", res.Found)
	}
}

// A model list that is not OpenAI's, or has no model, is not a model service.
func TestDetectIgnoresJunk(t *testing.T) {
	old := Timeout
	Timeout = 2 * time.Second
	t.Cleanup(func() { Timeout = old })
	for _, body := range []string{`{"hello":"world"}`, `{"data":[]}`, `<html>no</html>`} {
		body := body
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", OllamaPort))
		if err != nil {
			t.Skipf("port %d is in use: %v", OllamaPort, err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		})}
		done := make(chan struct{})
		go func() { _ = srv.Serve(ln); close(done) }()
		res, err := New("").Detect(context.Background())
		srv.Close()
		<-done
		if err != nil || len(res.Found) != 0 {
			t.Fatalf("%s: %+v %v", body, res, err)
		}
	}
}

// The addresses the detector asks are the two local services of the catalog (Ollama 11434, LM Studio
// 1234), each with /v1 appended; the test-only override replaces them, nothing else.
func TestTargets(t *testing.T) {
	got := New("").targets()
	if len(got) != 2 || got[0].ID != "ollama" || got[1].ID != "lmstudio" {
		t.Fatalf("targets %+v", got)
	}
	if got[0].Base != "http://127.0.0.1:11434/v1" || got[1].Base != "http://127.0.0.1:1234/v1" {
		t.Fatalf("targets %+v", got)
	}
	over := New("http://127.0.0.1:9/custom/")
	got = over.targets()
	if len(got) != 2 || got[0].Base != "http://127.0.0.1:9/custom" || got[1].Base != "http://127.0.0.1:9/custom" {
		t.Fatalf("override targets %+v", got)
	}
}

// Between calls nothing is kept and nothing runs in the background: detect is asked only when the
// caller asks.
func TestNoBackgroundPolling(t *testing.T) {
	_, hits := localModel(t, OllamaPort, "m")
	if _, err := New("").Detect(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := atomic.LoadInt32(hits)
	time.Sleep(300 * time.Millisecond)
	if after := atomic.LoadInt32(hits); after != n {
		t.Fatalf("asked again without a call: %d -> %d", n, after)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The two services are asked at the same time and each call gets its own Timeout, without binding a
// port (the httptest versions above skip where the machine does not allow one).
func TestDetectParallelAndTimeoutWithTransport(t *testing.T) {
	old := Timeout
	Timeout = 100 * time.Millisecond
	t.Cleanup(func() { Timeout = old })
	started := make(chan string, 2)
	release := make(chan struct{})
	d := New("")
	d.HTTP = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		started <- r.URL.Port()
		if r.URL.Port() == "11434" { // Ollama: never answers
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		select { // LM Studio: answers only once the other one was asked too
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"m"}]}`))}, nil
	})}
	done := make(chan *Result, 1)
	go func() {
		res, err := d.Detect(context.Background())
		if err != nil {
			t.Errorf("detect: %v", err)
		}
		done <- res
	}()
	ports := map[string]bool{}
	for len(ports) < 2 {
		select {
		case p := <-started:
			ports[p] = true
		case <-time.After(time.Second):
			t.Fatalf("only asked %v: the services are not asked in parallel", ports)
		}
	}
	close(release)
	res := <-done
	if res == nil || len(res.Found) != 1 || res.Found[0].ID != "lmstudio" {
		t.Fatalf("found %+v, want only lmstudio (ollama timed out)", res)
	}
}
