package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/mcpbridge"
)

func TestMergeArgs(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []any{"query"},
		"properties": map[string]any{
			"query":     map[string]any{"type": "string"},
			"limit":     map[string]any{"type": "integer"},
			"ok":        map[string]any{"type": "boolean"},
			"song_refs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}
	base := map[string]any{"query": "a", "limit": float64(1), "song_refs": []any{"old"}}
	got, err := mergeArgs(schema, base, []string{"query=晴天", "limit=3", "ok=true", "song_refs=s_a, s_b"})
	if err != nil {
		t.Fatal(err)
	}
	if got["query"] != "晴天" || got["limit"] != int64(3) || got["ok"] != true {
		t.Fatalf("override %+v", got)
	}
	refs, _ := got["song_refs"].([]any)
	if len(refs) != 2 || refs[0] != "s_a" || refs[1] != "s_b" {
		t.Fatalf("refs %#v", got["song_refs"])
	}
	if base["query"] != "a" {
		t.Fatal("base mutated")
	}
	if _, err := mergeArgs(schema, nil, []string{"limit=3.5"}); err == nil || !strings.Contains(err.Error(), "不是整数") {
		t.Fatalf("float %v", err)
	}
	if _, err := mergeArgs(schema, nil, []string{"ok=yes"}); err == nil || !strings.Contains(err.Error(), "布尔") {
		t.Fatalf("bool %v", err)
	}
	if _, err := mergeArgs(schema, nil, []string{"query"}); err == nil {
		t.Fatal("missing equals")
	}
	if _, err := parseArgsJSON("[]"); err == nil {
		t.Fatal("array args")
	}
	if _, err := parseArgsJSON("{"); err == nil {
		t.Fatal("bad json")
	}
}

func TestFormatTableWidth(t *testing.T) {
	if displayWidth("晴天") != 4 || displayWidth("AB") != 2 || displayWidth("晴a") != 3 {
		t.Fatalf("width 晴天=%d AB=%d 晴a=%d", displayWidth("晴天"), displayWidth("AB"), displayWidth("晴a"))
	}
	table := formatTable([]string{"歌名", "song_ref"}, [][]string{{"晴天", "s_1"}, {"AB", "s_22"}})
	lines := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatal(table)
	}
	a, b, c := colStart(lines[0], "song_ref"), colStart(lines[1], "s_1"), colStart(lines[2], "s_22")
	if a < 0 || a != b || b != c {
		t.Fatalf("columns %d %d %d\n%s", a, b, c, table)
	}
}

func TestFormatSongsAndPlaylists(t *testing.T) {
	search := map[string]any{
		"songs": []any{
			map[string]any{
				"name": "晴天", "artist": "周杰伦", "album": "叶惠美", "duration": float64(269),
				"versions":       []any{map[string]any{"song_ref": "s_aaa", "platform": "qq"}},
				"versions_total": float64(1),
			},
			map[string]any{
				"name": "AB", "artist": "Z", "album": "x", "duration": float64(180),
				"versions": []any{map[string]any{"song_ref": "s_bbb", "name": "AB"}},
			},
		},
		"note": "共 12 组，这里只返回前 2 组",
	}
	text := formatResult(search)
	if !strings.Contains(text, "4:29") || !strings.Contains(text, "s_aaa") || !strings.Contains(text, "周杰伦") {
		t.Fatalf("search\n%s", text)
	}
	if !strings.Contains(text, "共 12 组") {
		t.Fatalf("note\n%s", text)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	// header, two rows, note
	var data []string
	for _, line := range lines {
		if strings.Contains(line, "s_") || strings.HasPrefix(line, "歌名") {
			data = append(data, line)
		}
	}
	if len(data) != 3 || colStart(data[0], "song_ref") != colStart(data[1], "s_aaa") || colStart(data[1], "s_aaa") != colStart(data[2], "s_bbb") {
		t.Fatalf("align\n%s", text)
	}

	mine := map[string]any{
		"id": "p1", "name": "深夜", "total": float64(1),
		"songs": []any{map[string]any{"song_ref": "s_1", "name": "晴天", "artist": "周杰伦", "duration": float64(269)}},
	}
	got := formatResult(mine)
	if !strings.HasPrefix(got, "深夜\n") || !strings.Contains(got, "s_1") {
		t.Fatalf("playlist songs\n%s", got)
	}

	lists := map[string]any{"playlists": []any{
		map[string]any{"id": "p1", "name": "深夜", "count": float64(3)},
		map[string]any{"id": "p2", "name": "AB", "count": float64(1), "creator": "周杰伦"},
	}}
	pt := formatResult(lists)
	if !strings.Contains(pt, "创建者") || !strings.Contains(pt, "深夜") || strings.Contains(pt, "song_ref") {
		t.Fatalf("playlists\n%s", pt)
	}
	plines := strings.Split(strings.TrimSuffix(pt, "\n"), "\n")
	if colStart(plines[0], "名称") != colStart(plines[1], "深夜") {
		t.Fatalf("playlist align\n%s", pt)
	}

	lyrics := map[string]any{"song_ref": "s_1", "text": "歌词一行"}
	js := formatResult(lyrics)
	if strings.Contains(js, "歌名") || !strings.Contains(js, "歌词一行") || !strings.Contains(js, "\n  ") {
		t.Fatalf("lyrics json\n%s", js)
	}

	now := map[string]any{
		"playing": true, "position_sec": float64(12), "queue_total": float64(1),
		"song": map[string]any{"song_ref": "s_now", "name": "晴天", "artist": "周杰伦"},
	}
	nt := formatResult(now)
	if !strings.Contains(nt, "正在播放") || !strings.Contains(nt, "s_now") {
		t.Fatalf("now\n%s", nt)
	}
}

func TestFormatHelp(t *testing.T) {
	text := formatHelp(toolInfo{
		Name: "search_songs", Risk: "read", Description: "搜索歌曲",
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"query"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "搜索词"},
				"mode":  map[string]any{"type": "string", "enum": []any{"now", "next", "append"}, "description": "怎么放"},
				"limit": map[string]any{"type": "integer", "description": "条数"},
			},
		},
	})
	if !strings.Contains(text, "query") || !strings.Contains(text, "必填") || !strings.Contains(text, "可选") {
		t.Fatalf("help\n%s", text)
	}
	if !strings.Contains(text, "now、next、append") || !strings.Contains(text, "integer") {
		t.Fatalf("enum\n%s", text)
	}
	empty := formatHelp(toolInfo{Name: "list_platforms", Risk: "read", Description: "平台", Schema: map[string]any{"type": "object"}})
	if !strings.Contains(empty, "（无参数）") {
		t.Fatalf("empty\n%s", empty)
	}
}

func TestRunExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"tool"}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "请指定工具名") {
		t.Fatalf("usage %d %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"tools", "--nope"}, &stdout, &stderr); code != exitUsage || stdout.Len() != 0 {
		t.Fatalf("bad flag %d %q %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"tools", "--help"}, &stdout, &stderr); code != exitOK || !strings.Contains(stdout.String(), "用法") {
		t.Fatalf("help %d %q", code, stdout.String())
	}

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	stdout.Reset()
	stderr.Reset()
	code := Run([]string{"tools", "--config", cfg}, &stdout, &stderr)
	if code != exitDown || strings.TrimSpace(stderr.String()) != mcpbridge.NotRunningText || stdout.Len() != 0 {
		t.Fatalf("down %d %q %q", code, stderr.String(), stdout.String())
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("dead pid still dialed %s", r.URL.Path)
	}))
	defer srv.Close()
	dead := os.Getpid()
	for dead += 1000; mcpbridge.PidAlive(dead) && dead < os.Getpid()+200000; dead += 1000 {
	}
	writeRuntime(t, dir, srv.URL, dead)
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tools", "--config", cfg}, &stdout, &stderr)
	if code != exitDown || strings.TrimSpace(stderr.String()) != mcpbridge.NotRunningText {
		t.Fatalf("dead %d %q", code, stderr.String())
	}
}

func TestRunAgainstFake(t *testing.T) {
	var hits []string
	var posted []byte
	schema := map[string]any{
		"type":     "object",
		"required": []any{"query"},
		"properties": map[string]any{
			"query":     map[string]any{"type": "string", "description": "搜索词"},
			"limit":     map[string]any{"type": "integer", "description": "条数"},
			"ok":        map[string]any{"type": "boolean", "description": "开关"},
			"song_refs": map[string]any{"type": "array", "description": "歌曲", "items": map[string]any{"type": "string"}},
		},
	}
	tools := []map[string]any{
		{"name": "search_songs", "risk": "read", "description": "搜索歌曲", "schema": schema},
		{"name": "list_platforms", "risk": "read", "description": "列出平台", "schema": map[string]any{"type": "object"}},
	}
	listBody, _ := json.Marshal(map[string]any{"ok": true, "tools": tools})
	errBody, _ := json.Marshal(map[string]any{"ok": false, "error": map[string]string{
		"code": "ref_expired", "message": "song_ref 已失效", "hint": "请重新搜索",
	}})
	songBody, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{
		"songs": []any{map[string]any{
			"name": "晴天", "artist": "周杰伦", "album": "叶惠美", "duration": 269,
			"versions": []any{map[string]any{"song_ref": "s_abc"}},
		}},
	}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Method+" "+r.URL.RequestURI())
		if r.Header.Get("Origin") != "" {
			t.Errorf("origin %q", r.Header.Get("Origin"))
		}
		if r.Header.Get("X-Token") != "sekret" {
			t.Errorf("token %q", r.Header.Get("X-Token"))
		}
		if r.URL.Query().Get("source") == "cli" || r.URL.Path == "/api/tools" {
			if r.URL.Path == "/api/tools" && r.URL.Query().Get("source") != "cli" {
				t.Errorf("source %q", r.URL.RawQuery)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/tools":
			_, _ = w.Write(listBody)
		case r.URL.Path == "/api/tools/call":
			posted, _ = io.ReadAll(r.Body)
			var head struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(posted, &head)
			if head.Name == "missing" {
				_, _ = w.Write(errBody)
				return
			}
			_, _ = w.Write(songBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	writeRuntime(t, dir, srv.URL, os.Getpid())

	var stdout, stderr bytes.Buffer
	code := Run([]string{"tools", "--config", cfg}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "search_songs") || !strings.Contains(stdout.String(), "read") {
		t.Fatalf("list %d %q %q", code, stdout.String(), stderr.String())
	}
	if colStart(lineWith(stdout.String(), "search_songs"), "read") != colStart(lineWith(stdout.String(), "list_platforms"), "read") {
		t.Fatalf("list align\n%s", stdout.String())
	}

	stdout.Reset()
	code = Run([]string{"tools", "--json", "--config", cfg}, &stdout, &stderr)
	if code != 0 || strings.TrimSpace(stdout.String()) != string(listBody) {
		t.Fatalf("json list %d %s", code, stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tool", "search_songs", "--config", cfg, "query=晴天"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "s_abc") || !strings.Contains(stdout.String(), "4:29") || stderr.Len() != 0 {
		t.Fatalf("call %d\n%s\n%s", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tool", "missing", "--config", cfg}, &stdout, &stderr)
	if code != exitTool || stdout.Len() != 0 || strings.TrimSpace(stderr.String()) != "song_ref 已失效，请重新搜索" {
		t.Fatalf("tool err %d %q %q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tool", "missing", "--json", "--config", cfg}, &stdout, &stderr)
	if code != exitTool || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"ok":false`) {
		t.Fatalf("json err %d %q %q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tool", "search_songs", "--help", "--config", cfg}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "必填") || !strings.Contains(stdout.String(), "integer") {
		t.Fatalf("schema help %d\n%s", code, stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	posted = nil
	code = Run([]string{"tool", "search_songs", "--config", cfg, "--args", `{"query":"a","limit":1,"song_refs":["old"]}`, "query=晴天", "limit=3", "ok=false", "song_refs=s_a,s_b"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("merge call %d %s", code, stderr.String())
	}
	var body struct {
		Source    string         `json:"source"`
		Arguments map[string]any `json:"arguments"`
	}
	if json.Unmarshal(posted, &body) != nil || body.Source != "cli" {
		t.Fatalf("posted %s", posted)
	}
	if body.Arguments["query"] != "晴天" || body.Arguments["limit"].(float64) != 3 || body.Arguments["ok"] != false {
		t.Fatalf("args %#v", body.Arguments)
	}
	refs, _ := body.Arguments["song_refs"].([]any)
	if len(refs) != 2 || refs[0] != "s_a" || refs[1] != "s_b" {
		t.Fatalf("refs %#v", body.Arguments["song_refs"])
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"tool", "search_songs", "--config", cfg, "limit=no"}, &stdout, &stderr)
	if code != exitUsage || !strings.Contains(stderr.String(), "不是整数") {
		t.Fatalf("bad int %d %q", code, stderr.String())
	}

	if len(hits) == 0 {
		t.Fatal("no hits")
	}
}

func colStart(line, needle string) int {
	i := strings.Index(line, needle)
	if i < 0 {
		return -1
	}
	return displayWidth(line[:i])
}

func lineWith(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func writeRuntime(t *testing.T, dir, url string, pid int) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"url": url, "token": "sekret", "pid": pid})
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(filepath.Join(dir, "mcp-runtime.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFormatFindSongs(t *testing.T) {
	res := map[string]any{"found": 1.0, "not_found": 2.0, "results": []any{
		map[string]any{"query": "晴天 周杰伦", "song": map[string]any{"song_ref": "s_aaaaaaaaaaaa", "name": "晴天", "artist": "周杰伦", "album": "叶惠美", "duration": 269.0, "platform": "netease"}},
		map[string]any{"query": "没有 谁", "not_found": true},
		map[string]any{"query": "坏 谁", "not_found": true, "reason": "平台暂时无法访问"},
	}}
	text := formatResult(res)
	for _, want := range []string{"要找的", "晴天 周杰伦", "s_aaaaaaaaaaaa", "4:29", "（没找到）", "（平台暂时无法访问）"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
}
