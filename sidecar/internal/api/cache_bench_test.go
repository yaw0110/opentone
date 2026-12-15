package api

// Cache benchmark against a real model (scripts/cache-bench.sh). Skipped unless
// OPENTONE_CACHE_BENCH=1 and OPENTONE_BENCH_BASE_URL / OPENTONE_BENCH_MODEL /
// OPENTONE_BENCH_API_KEY are set. The key is never printed or written.
//
// The runtime talks to a local recording proxy that forwards every request to
// the real endpoint and reads the usage of each answer itself, so the numbers do
// not depend on how the code under test parses usage — the same file measures an
// old baseline commit too. Searches hit the real platforms.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	plat "github.com/yaw0110/opentone/sidecar/internal/provider"
)

var cacheBenchTurns = []string{
	"帮我找几首周杰伦的代表作，展示给我看",
	"再找几首陈奕迅的经典歌，也展示出来",
	"把刚才两批歌建成一个歌单，叫「通勤」",
	"再找两首林俊杰的歌加到「通勤」里",
	"「通勤」现在有哪些歌？",
	"推荐几首适合跑步的中文歌，展示出来",
	"把跑步那几首也加到「通勤」",
}

type benchUsage struct {
	Prompt, Cached, Output, ReqBytes int
	Reported                         bool
}

type usageProxy struct {
	upstream string
	mu       sync.Mutex
	rows     []benchUsage
}

func (p *usageProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req, _ := http.NewRequestWithContext(r.Context(), r.Method, p.upstream+strings.TrimPrefix(r.URL.Path, "/v1"), bytes.NewReader(body))
	for _, h := range []string{"Authorization", "Content-Type", "Accept"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	row := benchUsage{ReqBytes: len(body)}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ch struct {
			Usage map[string]any `json:"usage"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ch) != nil || ch.Usage == nil {
			continue
		}
		num := func(v any) int { f, _ := v.(float64); return int(f) }
		row.Prompt = num(ch.Usage["prompt_tokens"])
		row.Output = num(ch.Usage["completion_tokens"])
		if d, ok := ch.Usage["prompt_tokens_details"].(map[string]any); ok {
			if v, ok := d["cached_tokens"]; ok {
				row.Cached, row.Reported = num(v), true
			}
		}
		if v, ok := ch.Usage["prompt_cache_hit_tokens"]; ok && !row.Reported {
			row.Cached, row.Reported = num(v), true
		}
	}
	if resp.StatusCode/100 == 2 {
		p.mu.Lock()
		p.rows = append(p.rows, row)
		p.mu.Unlock()
	}
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

func TestCacheBench(t *testing.T) {
	base, model, key := os.Getenv("OPENTONE_BENCH_BASE_URL"), os.Getenv("OPENTONE_BENCH_MODEL"), os.Getenv("OPENTONE_BENCH_API_KEY")
	if os.Getenv("OPENTONE_CACHE_BENCH") != "1" || base == "" || model == "" || key == "" {
		t.Skip("set OPENTONE_CACHE_BENCH=1 and OPENTONE_BENCH_BASE_URL/MODEL/API_KEY (scripts/cache-bench.sh)")
	}
	label := os.Getenv("OPENTONE_CACHE_BENCH_LABEL")
	dir := t.TempDir()
	srv, err := New(Options{Token: "t", Config: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data"),
		Registry: plat.NewRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	proxy := &usageProxy{upstream: strings.TrimRight(base, "/")}
	ps := httptest.NewServer(proxy)
	t.Cleanup(ps.Close)
	if err := srv.agent.Config().Put(agent.Config{BaseURL: ps.URL + "/v1", APIKey: key, Model: model, Approval: agent.ApprovalAuto}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	// Cleanups run last-in first-out: the window's event stream (registered by openWindow below) is closed
	// before ts.Close, which otherwise waits for that open connection forever.
	t.Cleanup(ts.Close)
	e := &agentEnv{srv: srv, ts: ts}
	e.openWindow(t)
	sid := e.newSession(t)

	var lines []string
	emit := func(s string) { lines = append(lines, s); fmt.Println(s) }
	// lost = what the previous request already sent (so could have been cached) but was not hit:
	// min(previous prompt, this prompt) - cached. New content (tool results, the user's message) can never hit.
	totalP, totalC, n, prevPrompt, lost := 0, 0, 0, 0, 0
	for i, text := range cacheBenchTurns {
		before := len(proxy.rows)
		evs := e.send(t, sid, text, nil)
		if last := evs[len(evs)-1]; last["type"] == "error" {
			emit(fmt.Sprintf("[%s] turn %d error: %v", label, i+1, last))
		}
		proxy.mu.Lock()
		rows := append([]benchUsage(nil), proxy.rows[before:]...)
		proxy.mu.Unlock()
		for j, r := range rows {
			n++
			pct := 0
			if r.Prompt > 0 {
				pct = r.Cached * 100 / r.Prompt
			}
			rep := ""
			if !r.Reported {
				rep = " (未报告)"
			}
			emit(fmt.Sprintf("[%s] turn=%d req=%d prompt=%d cached=%d hit=%d%% out=%d body=%dB%s", label, i+1, j+1, r.Prompt, r.Cached, pct, r.Output, r.ReqBytes, rep))
			if n > 1 {
				totalP += r.Prompt
				totalC += r.Cached
				if l := min(prevPrompt, r.Prompt) - r.Cached; l > 0 {
					lost += l
				}
			}
			prevPrompt = r.Prompt
		}
	}
	pct := 0
	if totalP > 0 {
		pct = totalC * 100 / totalP
	}
	emit(fmt.Sprintf("[%s] SUMMARY requests=%d prompt=%d cached=%d overall_hit=%d%% lost=%d (excludes first request; lost = already-sent prefix that missed)", label, n, totalP, totalC, pct, lost))
	if out := os.Getenv("OPENTONE_CACHE_BENCH_OUT"); out != "" {
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(strings.Join(lines, "\n") + "\n")
		_ = f.Close()
	}
}
