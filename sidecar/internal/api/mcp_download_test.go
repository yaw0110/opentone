package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func enableDownloadMCP(t *testing.T, srv *Server, on bool) {
	t.Helper()
	rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{
		"mcp": map[string]any{"enabled": true, "allowDownload": on},
	})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
}

func seedRef(srv *Server, id string, playable bool) string {
	song := util.Song{Playable: playable}
	song.ID = id
	song.Name = id
	song.Artist = "A"
	song.Source = "qq"
	song.Normalize()
	song.Playable = playable
	ref := songRef(song)
	srv.songRefs.Set(ref, song)
	return ref
}

func mcpCall(t *testing.T, srv *Server, name string, args map[string]any) (text string, isErr bool, structured map[string]any) {
	t.Helper()
	rr := gateDo(t, srv, http.MethodPost, "/mcp", map[string]any{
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

func toolNames(t *testing.T, srv *Server) map[string]map[string]any {
	t.Helper()
	rr := gateDo(t, srv, http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list",
	})
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	tools := body["result"].(map[string]any)["tools"].([]any)
	out := map[string]map[string]any{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		out[tool["name"].(string)] = tool
	}
	return out
}

func resultRows(t *testing.T, structured map[string]any) []map[string]any {
	t.Helper()
	raw, _ := structured["results"].([]any)
	if raw == nil {
		t.Fatalf("no results %+v", structured)
	}
	out := make([]map[string]any, len(raw))
	for i, row := range raw {
		out[i] = row.(map[string]any)
	}
	return out
}

// watchAgent connects a window and answers every download.confirm.
func watchAgent(t *testing.T, srv *Server, ok bool) {
	t.Helper()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/agent/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var name, data string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && name == "command":
				var cmd struct {
					ID string `json:"id"`
					Op string `json:"op"`
				}
				_ = json.Unmarshal([]byte(data), &cmd)
				body := map[string]any{"id": cmd.ID, "ok": ok}
				if ok {
					body["result"] = map[string]any{"confirmed": true}
				} else {
					body["error"] = "用户没有确认下载"
				}
				gateDo(t, srv, http.MethodPost, "/api/agent/ack", body)
				name, data = "", ""
			case line == "":
				name, data = "", ""
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if srv.agentHub.Subscribers() > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("agent window did not connect")
}

func TestMCPRetryAllowed(t *testing.T) {
	if mcpRetryAllowed(download.Task{Kind: "download", Status: download.StatusQueued}) ||
		mcpRetryAllowed(download.Task{Kind: "download", Status: download.StatusRunning}) ||
		mcpRetryAllowed(download.Task{Kind: "download", Status: download.StatusDone}) ||
		mcpRetryAllowed(download.Task{Kind: "export", Status: download.StatusError}) {
		t.Fatal("retryable")
	}
	if !mcpRetryAllowed(download.Task{Kind: "download", Status: download.StatusError}) ||
		!mcpRetryAllowed(download.Task{Kind: "download", Status: download.StatusError, ErrorCode: download.CodeInterrupted}) {
		t.Fatal("failed and interrupted must retry")
	}
}

func TestMCPDownloadGate(t *testing.T) {
	srv := gateServer(t)
	enableDownloadMCP(t, srv, false)
	names := toolNames(t, srv)
	if _, ok := names["download_songs"]; ok {
		t.Fatal("download_songs listed while off")
	}
	if _, ok := names["retry_download"]; ok {
		t.Fatal("retry_download listed while off")
	}
	text, isErr, _ := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{"s_x"}})
	if !isErr || text != agentDownloadOff {
		t.Fatalf("off %q err=%v", text, isErr)
	}
	text, isErr, _ = mcpCall(t, srv, "retry_download", map[string]any{"task_id": "1"})
	if !isErr || text != agentDownloadOff {
		t.Fatalf("retry off %q err=%v", text, isErr)
	}

	enableDownloadMCP(t, srv, true)
	names = toolNames(t, srv)
	for _, name := range []string{"download_songs", "retry_download"} {
		tool := names[name]
		if tool == nil {
			t.Fatalf("missing %s", name)
		}
		ann := tool["annotations"].(map[string]any)
		if ann["readOnlyHint"] != false || ann["destructiveHint"] != false || ann["openWorldHint"] != true {
			t.Fatalf("%s ann %v", name, ann)
		}
	}

}

func TestMCPDownloadSongs(t *testing.T) {
	srv := gateServer(t)
	enableDownloadMCP(t, srv, true)
	a := seedRef(srv, "play", true)
	b := seedRef(srv, "vip", false)
	_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{a, a, b}})
	if isErr {
		t.Fatal(structured)
	}
	rows := resultRows(t, structured)
	if len(rows) != 3 {
		t.Fatal(len(rows))
	}
	if rows[0]["status"] != "queued" || rows[0]["id"] == "" {
		t.Fatalf("queued %+v", rows[0])
	}
	if rows[1]["status"] != "queued" || rows[1]["id"] != rows[0]["id"] {
		t.Fatalf("duplicate %+v", rows[1])
	}
	if rows[2]["status"] != "mapping_required" || rows[2]["message"] != mappingRequiredText {
		t.Fatalf("map %+v", rows[2])
	}
	if !has(pendingKeys(t, srv), "qq:vip") {
		t.Fatalf("pending %v", pendingKeys(t, srv))
	}
	if has(downloadIDs(t, srv), "vip") {
		t.Fatal("unplayable was queued")
	}

	refs := make([]any, 101)
	for i := range refs {
		refs[i] = "s_x"
	}
	text, isErr, _ := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": refs})
	if !isErr || text != downloadTooManyText {
		t.Fatalf("too many %q err=%v", text, isErr)
	}
	text, isErr, _ = mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{}})
	if !isErr || text != "请提供 song_ref" {
		t.Fatalf("empty %q", text)
	}
}

func TestMCPDownloadConfirm(t *testing.T) {
	t.Run("ten does not ask", func(t *testing.T) {
		srv := gateServer(t)
		enableDownloadMCP(t, srv, true)
		refs := make([]any, 10)
		for i := range refs {
			refs[i] = seedRef(srv, "t"+string(rune('a'+i)), true)
		}
		_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": refs})
		if isErr {
			t.Fatal(structured)
		}
		if len(downloadIDs(t, srv)) != 10 {
			t.Fatalf("ids %v", downloadIDs(t, srv))
		}
	})
	t.Run("eleven without a window", func(t *testing.T) {
		srv := gateServer(t)
		enableDownloadMCP(t, srv, true)
		refs := make([]any, 11)
		for i := range refs {
			refs[i] = seedRef(srv, "e"+itoa(i), true)
		}
		text, isErr, _ := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": refs})
		if !isErr || text != agentUIOffline {
			t.Fatalf("offline %q err=%v", text, isErr)
		}
		if len(downloadIDs(t, srv)) != 0 {
			t.Fatal(downloadIDs(t, srv))
		}
	})
	t.Run("reject downloads nothing", func(t *testing.T) {
		srv := gateServer(t)
		enableDownloadMCP(t, srv, true)
		watchAgent(t, srv, false)
		refs := make([]any, 12)
		for i := range refs {
			refs[i] = seedRef(srv, "r"+itoa(i), true)
		}
		text, isErr, _ := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": refs})
		if !isErr || text != "用户没有确认下载" {
			t.Fatalf("reject %q err=%v", text, isErr)
		}
		if len(downloadIDs(t, srv)) != 0 {
			t.Fatal(downloadIDs(t, srv))
		}
	})
	t.Run("accept downloads the batch", func(t *testing.T) {
		srv := gateServer(t)
		enableDownloadMCP(t, srv, true)
		watchAgent(t, srv, true)
		refs := make([]any, 12)
		for i := range refs {
			refs[i] = seedRef(srv, "k"+itoa(i), true)
		}
		_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": refs})
		if isErr {
			t.Fatal(structured)
		}
		if len(downloadIDs(t, srv)) != 12 {
			t.Fatalf("ids %v", downloadIDs(t, srv))
		}
	})
}

func TestMCPDownloadRate(t *testing.T) {
	srv := gateServer(t)
	enableDownloadMCP(t, srv, true)
	watchAgent(t, srv, true)
	unplayable := make([]any, 100)
	for i := range unplayable {
		unplayable[i] = seedRef(srv, "u"+itoa(i), false)
	}
	_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": unplayable})
	if isErr {
		t.Fatal(structured)
	}
	for _, row := range resultRows(t, structured) {
		if row["status"] != "mapping_required" {
			t.Fatalf("row %+v", row)
		}
	}
	playable := make([]any, 100)
	for i := range playable {
		playable[i] = seedRef(srv, "p"+itoa(i), true)
	}
	_, isErr, structured = mcpCall(t, srv, "download_songs", map[string]any{"song_refs": playable})
	if isErr {
		t.Fatal(structured)
	}
	extra := seedRef(srv, "extra", true)
	text, isErr, _ := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{extra}})
	if !isErr || text != downloadRateText {
		t.Fatalf("rate %q err=%v", text, isErr)
	}
	if has(downloadIDs(t, srv), "extra") {
		t.Fatal("over-limit song was queued")
	}
}

func TestMCPRetryDownload(t *testing.T) {
	hold := make(chan struct{})
	dir := t.TempDir()
	srv, err := New(Options{
		Token:   "t",
		Config:  filepath.Join(dir, "config.toml"),
		DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{
			IDVal: "qq", NameVal: "QQ",
			URLFn: func(*model.Song) (*provider.URLResult, error) {
				<-hold
				return nil, errTool("no url")
			},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(func() {
		release()
		_ = srv.Shutdown(context.Background())
	})
	enableDownloadMCP(t, srv, true)
	ref := seedRef(srv, "block", true)
	_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{ref}})
	if isErr {
		t.Fatal(structured)
	}
	id := resultRows(t, structured)[0]["id"].(string)
	text, isErr, _ := mcpCall(t, srv, "retry_download", map[string]any{"task_id": id})
	if !isErr || text != "只能重试失败或中断的下载" {
		t.Fatalf("running %q err=%v", text, isErr)
	}
	text, isErr, _ = mcpCall(t, srv, "retry_download", map[string]any{"task_id": "missing"})
	if !isErr || text != "没有这个下载任务" {
		t.Fatalf("missing %q", text)
	}
	release()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := srv.downloads.Get(id)
		if ok && task.Status == download.StatusError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := srv.downloads.Get(id)
	if task.Status != download.StatusError {
		t.Fatalf("status %s", task.Status)
	}
	_, isErr, structured = mcpCall(t, srv, "retry_download", map[string]any{"task_id": id})
	if isErr {
		t.Fatalf("retry %v", structured)
	}
	if structured["id"] != id {
		t.Fatalf("id %+v", structured)
	}
}

func TestMCPDownloadExists(t *testing.T) {
	payload := make([]byte, 70*1024)
	copy(payload, []byte("ID3\x03\x00\x00"))
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)
	dir := t.TempDir()
	// The download directory comes from config.toml's default (~/Music/OpenTone): keep it in HOME.
	t.Setenv("HOME", dir)
	setupUserDirs(t, dir)
	srv, err := New(Options{
		Token: "t", Config: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{
			IDVal: "qq", NameVal: "QQ",
			URLFn: func(*model.Song) (*provider.URLResult, error) {
				return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
			},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	off := false
	rr := gateDo(t, srv, http.MethodPut, "/api/config", map[string]any{
		"downloadFormat": "original", "writeLrc": off, "embedLyrics": off,
		"mcp": map[string]any{"enabled": true, "allowDownload": true},
	})
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	ref := seedRef(srv, "done", true)
	_, isErr, structured := mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{ref}})
	if isErr {
		t.Fatal(structured)
	}
	id := resultRows(t, structured)[0]["id"].(string)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := srv.downloads.Get(id)
		if ok && (task.Status == download.StatusDone || task.Status == download.StatusError) {
			if task.Status != download.StatusDone {
				t.Fatalf("download failed %s %s", task.ErrorCode, task.Error)
			}
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	task, _ := srv.downloads.Get(id)
	if task.Status != download.StatusDone {
		t.Fatalf("not done %s", task.Status)
	}
	_, isErr, structured = mcpCall(t, srv, "download_songs", map[string]any{"song_refs": []any{ref}})
	if isErr {
		t.Fatal(structured)
	}
	row := resultRows(t, structured)[0]
	if row["status"] != "exists" || row["id"] != id {
		t.Fatalf("exists %+v", row)
	}
	text, isErr, _ := mcpCall(t, srv, "retry_download", map[string]any{"task_id": id})
	if !isErr || text != "只能重试失败或中断的下载" {
		t.Fatalf("done retry %q err=%v", text, isErr)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
