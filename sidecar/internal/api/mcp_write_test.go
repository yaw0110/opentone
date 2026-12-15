package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

type sseEv struct{ name, data string }

func sseEvents(t *testing.T, url string) <-chan sseEv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan sseEv, 16)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var ev sseEv
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[len("data: "):]
			case line == "" && ev.name != "":
				out <- ev
				ev = sseEv{}
			}
		}
	}()
	return out
}

func waitEvent(t *testing.T, ch <-chan sseEv, name string) sseEv {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.name == name {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

func toolBody(t *testing.T, rr *httptest.ResponseRecorder) (text string, isErr bool, structured map[string]any) {
	t.Helper()
	body := asMap(t, rr)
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

func TestMCPWriteTools(t *testing.T) {
	fake := &provider.Fake{
		IDVal: "netease", NameVal: "网易云",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "n1", Name: "晴天", Artist: "周杰伦", Source: "netease"},
				{ID: "n2", Name: "七里香", Artist: "周杰伦", Source: "netease"},
			}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake))
	h := srv.Handler()
	enableMCP(t, h, token)
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"platforms": []string{"netease"}}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	search := asMap(t, postMCP(t, h, token, rpc("tools/call", 1, map[string]any{
		"name": "search_songs", "arguments": map[string]any{"query": "晴天", "limit": 5},
	}), ""))
	result := search["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("search %v", result)
	}
	groups := result["structuredContent"].(map[string]any)["songs"].([]any)
	ver := groups[0].(map[string]any)["versions"].([]any)
	ref := ver[0].(map[string]any)["song_ref"].(string)
	if ref == "" {
		t.Fatal("no ref")
	}

	// Valid ref, no window: resolved, then refused before a hang.
	text, isErr, _ := toolBody(t, postMCP(t, h, token, rpc("tools/call", 2, map[string]any{
		"name": "create_playlist", "arguments": map[string]any{"name": "深夜", "song_refs": []string{ref}},
	}), ""))
	if !isErr || text != "OpenTone 窗口未就绪，请打开 OpenTone 后重试" {
		t.Fatalf("offline %q err=%v", text, isErr)
	}

	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	events := sseEvents(t, ts.URL+"/api/agent/events?token="+token)
	snap := waitEvent(t, events, "snapshot")
	if snap.data != "{}" {
		t.Fatalf("snapshot %s", snap.data)
	}

	// A bad ref aborts the whole call and publishes nothing.
	text, isErr, _ = toolBody(t, postMCP(t, h, token, rpc("tools/call", 3, map[string]any{
		"name":      "add_to_playlist",
		"arguments": map[string]any{"playlist_id": "p1", "song_refs": []string{ref, "s_missing"}},
	}), ""))
	if !isErr || text != "song_ref 已失效，请重新搜索" {
		t.Fatalf("bad ref %q err=%v", text, isErr)
	}
	select {
	case ev := <-events:
		t.Fatalf("published %s %s", ev.name, ev.data)
	case <-time.After(150 * time.Millisecond):
	}

	ackDone := make(chan struct{})
	go func() {
		defer close(ackDone)
		ev := waitEvent(t, events, "command")
		var cmd struct {
			ID   string `json:"id"`
			Op   string `json:"op"`
			Args struct {
				Name  string `json:"name"`
				Songs []struct {
					Name string `json:"name"`
					ID   string `json:"id"`
				} `json:"songs"`
			} `json:"args"`
		}
		if json.Unmarshal([]byte(ev.data), &cmd) != nil || cmd.Op != "playlist.create" || cmd.Args.Name != "深夜" {
			t.Errorf("cmd %s", ev.data)
			return
		}
		if strings.Contains(ev.data, ref) || len(cmd.Args.Songs) != 1 || cmd.Args.Songs[0].Name == "" {
			t.Errorf("songs not resolved %s", ev.data)
			return
		}
		rr := doReq(t, h, "POST", "/api/agent/ack", token, map[string]any{
			"id": cmd.ID, "ok": true, "result": map[string]any{"id": "u1", "name": "深夜", "added": 1},
		})
		if rr.Code != 204 {
			t.Errorf("ack %d %s", rr.Code, rr.Body.String())
		}
	}()
	_, isErr, structured := toolBody(t, postMCP(t, h, token, rpc("tools/call", 4, map[string]any{
		"name": "create_playlist", "arguments": map[string]any{"name": "深夜", "song_refs": []string{ref}},
	}), ""))
	if isErr || structured["id"] != "u1" || structured["added"].(float64) != 1 {
		t.Fatalf("create %+v err=%v", structured, isErr)
	}
	<-ackDone

	// Late ack is a no-op.
	if rr := doReq(t, h, "POST", "/api/agent/ack", token, map[string]any{"id": "gone", "ok": true}); rr.Code != 204 {
		t.Fatalf("late %d", rr.Code)
	}

	list := asMap(t, postMCP(t, h, token, rpc("tools/list", 5, nil), ""))
	var desc string
	for _, raw := range list["result"].(map[string]any)["tools"].([]any) {
		tool := raw.(map[string]any)
		if tool["name"] == "create_playlist" {
			desc = tool["description"].(string)
		}
	}
	if !strings.Contains(desc, "list_my_playlists") || !strings.Contains(desc, "song_ref") {
		t.Fatalf("desc %s", desc)
	}

	rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"mcp": map[string]any{"allowWrite": false}})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var cfg struct {
		MCP struct {
			Enabled    bool `json:"enabled"`
			AllowWrite bool `json:"allowWrite"`
		} `json:"mcp"`
	}
	if json.Unmarshal(rr.Body.Bytes(), &cfg) != nil || !cfg.MCP.Enabled || cfg.MCP.AllowWrite {
		t.Fatalf("cfg %+v %s", cfg, rr.Body.String())
	}
	off := asMap(t, postMCP(t, h, token, rpc("tools/list", 6, nil), ""))
	tools := off["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 17 {
		t.Fatalf("hidden tools %d", len(tools))
	}
	for _, raw := range tools {
		name := raw.(map[string]any)["name"].(string)
		if name == "create_playlist" || name == "play" || name == "get_now_playing" {
			t.Fatalf("still listed %s", name)
		}
	}
	text, isErr, _ = toolBody(t, postMCP(t, h, token, rpc("tools/call", 7, map[string]any{
		"name": "get_now_playing",
	}), ""))
	if !isErr || text != "已在设置里关闭歌单与播放权限" {
		t.Fatalf("denied %q err=%v", text, isErr)
	}
}
