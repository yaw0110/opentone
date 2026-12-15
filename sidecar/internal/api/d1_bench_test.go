package api

// D1 token benchmark: replays a fixed tool-call script through the real
// provider client against a local fake OpenAI-compatible server, searching the
// real platforms, and measures every request body the model would receive.
// Skipped unless OPENTONE_D1_BENCH=1; scripts/d1-token-bench.sh drives it
// (also against the commit before D1, which is why it only uses names that
// existed there). No model key is used: the "model" is this file.

import (
	"bufio"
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
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	plat "github.com/yaw0110/opentone/sidecar/internal/provider"
)

var benchSongs = []string{
	"晴天 周杰伦", "稻香 周杰伦", "平凡之路 朴树", "成都 赵雷", "南山南 马頔", "理想三旬 陈鸿宇",
	"安河桥 宋冬野", "董小姐 宋冬野", "后来 刘若英", "小幸运 田馥甄", "起风了 买辣椒也用券", "夜空中最亮的星 逃跑计划",
}

type benchReq struct {
	Bytes, Runes, ToolDefBytes int
}

type benchModel struct {
	path string // "old": 12 × search_songs; "new": 1 × find_songs
	mu   sync.Mutex
	reqs []benchReq
	seen map[string]bool
	refs []string
	// picked: what find_songs chose, to judge the picks by eye.
	picked []string
}

type benchMsg struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"tool_call_id"`
	ToolCalls  []struct {
		ID string `json:"id"`
	} `json:"tool_calls"`
}

// collect takes the song_refs a script step would show: the first version of
// the first group of a search, or every found song of find_songs.
func (m *benchModel) collect(content string) {
	var r struct {
		Songs []struct {
			Versions []struct {
				Ref string `json:"song_ref"`
			} `json:"versions"`
		} `json:"songs"`
		Results []struct {
			Query string `json:"query"`
			Song  *struct {
				Ref    string `json:"song_ref"`
				Name   string `json:"name"`
				Artist string `json:"artist"`
				Album  string `json:"album"`
			} `json:"song"`
			Match string `json:"match"`
		} `json:"results"`
	}
	if json.Unmarshal([]byte(content), &r) != nil {
		return
	}
	if len(r.Songs) > 0 && len(r.Songs[0].Versions) > 0 {
		m.refs = append(m.refs, r.Songs[0].Versions[0].Ref)
	}
	for _, x := range r.Results {
		if x.Song != nil {
			m.refs = append(m.refs, x.Song.Ref)
			flag := ""
			if x.Match == matchUnsure {
				flag = "（待核对）"
			}
			m.picked = append(m.picked, fmt.Sprintf("%s → %s — %s《%s》%s", x.Query, x.Song.Name, x.Song.Artist, x.Song.Album, flag))
		} else {
			m.picked = append(m.picked, x.Query+" → 没找到")
		}
	}
}

func (m *benchModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Messages []benchMsg        `json:"messages"`
		Tools    []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(body, &req)
	toolBytes := 0
	for _, t := range req.Tools {
		toolBytes += len(t)
	}
	m.mu.Lock()
	m.reqs = append(m.reqs, benchReq{Bytes: len(body), Runes: utf8.RuneCount(body), ToolDefBytes: toolBytes})
	step := 0
	for _, msg := range req.Messages {
		switch {
		case msg.Role == "user":
			step = 0
		case msg.Role == "assistant" && len(msg.ToolCalls) > 0:
			step++
		case msg.Role == "tool" && !m.seen[msg.ToolCallID]:
			m.seen[msg.ToolCallID] = true
			var text string
			_ = json.Unmarshal(msg.Content, &text)
			m.collect(text)
		}
	}
	refs := append([]string(nil), m.refs...)
	m.mu.Unlock()

	call := func(name string, args any) string {
		raw, _ := json.Marshal(args)
		id := fmt.Sprintf("call_%s_%d", m.path, step)
		chunk := map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls", "delta": map[string]any{
			"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": string(raw)}}},
		}}}}
		out, _ := json.Marshal(chunk)
		return string(out)
	}
	half := len(refs) / 2
	show := func(part []string, title string) string {
		return call("show_songs", map[string]any{"song_refs": part, "title": title})
	}
	searches := len(benchSongs)
	if m.path == "new" {
		searches = 1
	}
	var line string
	switch {
	case step < searches && m.path == "new":
		line = call("find_songs", map[string]any{"queries": benchSongs})
	case step < searches:
		line = call("search_songs", map[string]any{"query": benchSongs[step]})
	case step == searches:
		line = show(refs[:half], "安静的民谣")
	case step == searches+1:
		line = show(refs[half:], "流行与抒情")
	default:
		line = `{"choices":[{"index":0,"delta":{"content":"这两张清单适合写代码时听。"},"finish_reason":"stop"}]}`
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = w.Write([]byte("data: " + line + "\n\ndata: [DONE]\n\n"))
}

func TestD1TokenBench(t *testing.T) {
	if os.Getenv("OPENTONE_D1_BENCH") != "1" {
		t.Skip("set OPENTONE_D1_BENCH=1 (scripts/d1-token-bench.sh); searches the real platforms")
	}
	paths := strings.Split(os.Getenv("OPENTONE_D1_PATHS"), ",")
	if paths[0] == "" {
		paths = []string{"old", "new"}
	}
	label := os.Getenv("OPENTONE_D1_LABEL")
	for _, path := range paths {
		dir := t.TempDir()
		srv, err := New(Options{Token: "t", Config: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data"),
			Registry: plat.NewRegistry()})
		if err != nil {
			t.Fatal(err)
		}
		model := &benchModel{path: path, seen: map[string]bool{}}
		fake := httptest.NewServer(model)
		if err := srv.agent.Config().Put(agent.Config{BaseURL: fake.URL + "/v1", Model: "bench", Approval: agent.ApprovalAuto}); err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(srv.Handler())
		e := &agentEnv{srv: srv, ts: ts}
		sid := e.newSession(t)
		evs := e.send(t, sid, "推荐几首适合写代码时听的中文歌", nil)
		okResults, toolResults := 0, 0
		for _, ev := range evs {
			if ev["type"] == "tool_result" {
				toolResults++
				if ev["ok"] == true {
					okResults++
				}
			}
		}
		ts.Close()
		fake.Close()
		_ = srv.Shutdown(t.Context())

		model.mu.Lock()
		total, runes, maxReq := 0, 0, 0
		steps := make([]int, 0, len(model.reqs))
		for _, r := range model.reqs {
			total += r.Bytes
			runes += r.Runes
			maxReq = max(maxReq, r.Bytes)
			steps = append(steps, r.Bytes)
		}
		row := map[string]any{
			"label": label, "path": path, "requests": len(model.reqs), "bytes": total, "chars": runes,
			"maxRequestBytes": maxReq, "toolDefBytes": model.reqs[0].ToolDefBytes, "steps": steps,
			"refs": len(model.refs), "toolResults": toolResults, "toolOK": okResults, "picked": model.picked,
		}
		model.mu.Unlock()
		raw, _ := json.Marshal(row)
		t.Logf("%s", raw)
		if out := os.Getenv("OPENTONE_D1_OUT"); out != "" {
			f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			w := bufio.NewWriter(f)
			_, _ = w.Write(append(raw, '\n'))
			_ = w.Flush()
			_ = f.Close()
		}
	}
}
