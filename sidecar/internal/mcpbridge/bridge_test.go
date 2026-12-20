package mcpbridge

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// The stdio fallback (no running app) builds initialize itself; its instructions must fork on the
// same session capability the bridge forwards, or a UI host that fell back would be told to use the
// OpenTone window.
func TestBridgeFallbackInitializeInstructions(t *testing.T) {
	line := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	for _, ui := range []bool{false, true} {
		var msg struct {
			Result struct {
				Instructions string `json:"instructions"`
			} `json:"result"`
		}
		if err := json.Unmarshal(fallback("initialize", json.RawMessage("1"), line, "app not running", ui), &msg); err != nil {
			t.Fatal(err)
		}
		if want := version.MCPInstructionsFor(ui); msg.Result.Instructions != want {
			t.Fatalf("ui=%v instructions = %q, want %q", ui, msg.Result.Instructions, want)
		}
	}
}

func TestBridgeForwardAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "sekret" {
			http.Error(w, "unauthorized", 401)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var head map[string]json.RawMessage
		if json.Unmarshal(body, &head) != nil {
			http.Error(w, "bad", 400)
			return
		}
		if _, ok := head["id"]; !ok {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var method string
		_ = json.Unmarshal(head["method"], &method)
		w.Header().Set("Content-Type", "application/json")
		switch method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(head["id"]) + `,"result":{"protocolVersion":"2025-11-25","serverInfo":{"name":"opentone","version":"0.2.1"}}}`))
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(head["id"]) + `,"result":{"tools":[{"name":"search_songs"}]}}`))
		case "tools/call":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(head["id"]) + `,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			http.Error(w, "nope", 500)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "mcp-runtime.json")
	writeRT := func(pid int, url string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"url": url, "token": "sekret", "pid": pid})
		if err := os.WriteFile(rt, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeRT(os.Getpid(), srv.URL)

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_songs","arguments":{"query":"晴天"}}}`,
	}, "\n") + "\n"
	var out, errw bytes.Buffer
	if code := Run(strings.NewReader(in), &out, &errw, cfg); code != 0 {
		t.Fatalf("exit %d stderr %s", code, errw.String())
	}
	lines := splitLines(out.String())
	if len(lines) != 3 {
		t.Fatalf("lines %d (notification must be silent)\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-11-25"`) || !strings.Contains(lines[1], "search_songs") || !strings.Contains(lines[2], `"text":"ok"`) {
		t.Fatalf("stdout %s", out.String())
	}
	for _, ln := range lines {
		if strings.Contains(ln, "\n") {
			t.Fatalf("embedded newline %q", ln)
		}
	}

	if err := os.Remove(rt); err != nil {
		t.Fatal(err)
	}
	var down bytes.Buffer
	missing := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"Cursor","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_songs"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/templates/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}, "\n") + "\n"
	if code := Run(strings.NewReader(missing), &down, &errw, cfg); code != 0 {
		t.Fatal(code)
	}
	ml := splitLines(down.String())
	if len(ml) != 5 {
		t.Fatalf("fallback lines %d\n%s", len(ml), down.String())
	}
	if !strings.Contains(ml[0], `"protocolVersion":"2025-06-18"`) || !strings.Contains(ml[0], `"name":"opentone"`) || !strings.Contains(ml[0], `"resources"`) {
		t.Fatalf("init fallback %s", ml[0])
	}
	if !strings.Contains(ml[1], `"tools":[]`) {
		t.Fatalf("list fallback %s", ml[1])
	}
	if !strings.Contains(ml[2], `"isError":true`) || !strings.Contains(ml[2], NotRunningText) {
		t.Fatalf("call fallback %s", ml[2])
	}
	if !strings.Contains(ml[3], `"resources":[]`) || !strings.Contains(ml[4], `"resourceTemplates":[]`) {
		t.Fatalf("resources fallback %s / %s", ml[3], ml[4])
	}

	disabled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"mcp_disabled"}`))
	}))
	defer disabled.Close()
	writeRT(os.Getpid(), disabled.URL)
	var off bytes.Buffer
	one := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"search_songs"}}` + "\n"
	if code := Run(strings.NewReader(one), &off, &errw, cfg); code != 0 {
		t.Fatal(code)
	}
	if !strings.Contains(off.String(), NotRunningText) {
		t.Fatalf("disabled %s", off.String())
	}

	if !pidAlive(1 << 30) {
		writeRT(1<<30, srv.URL)
		var dead bytes.Buffer
		if code := Run(strings.NewReader(one), &dead, &errw, cfg); code != 0 {
			t.Fatal(code)
		}
		if !strings.Contains(dead.String(), NotRunningText) {
			t.Fatalf("dead pid %s", dead.String())
		}
	}
}

func TestBridgeHTTPTimeoutCoversDelete(t *testing.T) {
	// playlist.delete's agentOpTimeout is 70s. The client has to outlast that wait.
	if HTTPTimeout < 100*time.Second || HTTPTimeout <= 70*time.Second {
		t.Fatalf("HTTPTimeout %s", HTTPTimeout)
	}
}

func TestBridgeTimeoutSaysNotResponding(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer slow.Close()

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "mcp-runtime.json")
	writeRT := func(url string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"url": url, "token": "sekret", "pid": os.Getpid()})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rt, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeRT(slow.URL)
	client := &http.Client{Timeout: 40 * time.Millisecond}
	line := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"delete_playlist"}}`)
	var out, errw bytes.Buffer
	handleLine(client, &out, &errw, cfg, &session{}, line)
	if !strings.Contains(out.String(), NotRespondingText) || strings.Contains(out.String(), "没有运行") {
		t.Fatalf("timeout stdout %s stderr %s", out.String(), errw.String())
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	writeRT("http://" + addr)
	out.Reset()
	errw.Reset()
	handleLine(client, &out, &errw, cfg, &session{}, line)
	if !strings.Contains(out.String(), NotRunningText) || strings.Contains(out.String(), NotRespondingText) {
		t.Fatalf("refused stdout %s stderr %s", out.String(), errw.String())
	}
}

func TestBridgeEOF(t *testing.T) {
	var out, errw bytes.Buffer
	if code := Run(strings.NewReader(""), &out, &errw, filepath.Join(t.TempDir(), "config.toml")); code != 0 || out.Len() != 0 {
		t.Fatalf("eof code %d out %q", code, out.String())
	}
}

func splitLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(strings.TrimSpace(s), "\n") {
		if ln != "" {
			out = append(out, ln)
		}
	}
	return out
}

// D-48: the bridge reads the MCP Apps UI extension out of initialize and remembers it for its
// own session only, marking every forwarded request with version.UIHeader. A new bridge process
// (a new session) starts again from no capability; a later initialize in the same session
// replaces the earlier answer.
func TestBridgeForwardsUICapabilityHeaderPerSession(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []string // version.UIHeader value of each forwarded request, in order
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var head map[string]json.RawMessage
		_ = json.Unmarshal(body, &head)
		mu.Lock()
		seen = append(seen, r.Header.Get(version.UIHeader))
		mu.Unlock()
		if _, ok := head["id"]; !ok {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(head["id"]) + `,"result":{"protocolVersion":"2025-11-25","tools":[]}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"url": srv.URL, "token": "sekret", "pid": os.Getpid()})
	if err := os.WriteFile(filepath.Join(dir, "mcp-runtime.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(lines ...string) []string {
		t.Helper()
		mu.Lock()
		seen = nil
		mu.Unlock()
		var out, errw bytes.Buffer
		if code := Run(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errw, cfg); code != 0 {
			t.Fatalf("exit %d stderr %s", code, errw.String())
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
	all := func(v string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = v
		}
		return out
	}

	initUI := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}}}}`
	initPlain := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"Claude Code","version":"1"}}}`
	initOtherMime := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/plain"]}}}}}`
	notify := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	call := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_songs","arguments":{"query":"晴天"}}}`

	// Declaring the extension marks the whole session, including the initialize itself.
	if got := run(initUI, notify, list, call); strings.Join(got, ",") != strings.Join(all("1", 4), ",") {
		t.Fatalf("UI session headers = %q, want all 1", got)
	}
	// Not declaring it sends no header at all.
	if got := run(initPlain, notify, list); strings.Join(got, ",") != strings.Join(all("", 3), ",") {
		t.Fatalf("plain session headers = %q, want all empty", got)
	}
	// Another mime type is not the UI extension.
	if got := run(initOtherMime, list); strings.Join(got, ",") != strings.Join(all("", 2), ",") {
		t.Fatalf("other mime headers = %q, want all empty", got)
	}
	// A bridge restart is a new session: it does not inherit the previous session's capability.
	if got := run(initUI, list); strings.Join(got, ",") != strings.Join(all("1", 2), ",") {
		t.Fatalf("first session headers = %q, want all 1", got)
	}
	if got := run(initPlain, list); strings.Join(got, ",") != strings.Join(all("", 2), ",") {
		t.Fatalf("restarted session inherited the capability: %q", got)
	}
	// A later initialize in the same session replaces the answer.
	if got := run(initUI, list, initPlain, list); strings.Join(got, ",") != "1,1,," {
		t.Fatalf("re-initialize headers = %q, want 1,1,,", got)
	}
}

func TestMCPSetupWorkBuddy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".workbuddy", "mcp.json")

	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errw bytes.Buffer
		code := runMain(args, strings.NewReader(""), &out, &errw)
		return code, out.String(), errw.String()
	}

	code, out, errw := run("--install", "workbuddy", "--config-path", path)
	if code != 0 || errw != "" {
		t.Fatalf("install: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "已新建") {
		t.Fatalf("install output %q", out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"opentone"`) || !strings.Contains(string(raw), `"mcp"`) {
		t.Fatalf("config %s", raw)
	}

	code, out, errw = run("--install", "workbuddy", "--config-path", path)
	if code != 0 || errw != "" || !strings.Contains(out, "内容已是最新") {
		t.Fatalf("second install: %d %s %s", code, out, errw)
	}

	code, out, errw = run("--print", "workbuddy")
	if code != 0 || errw != "" || !strings.Contains(out, `"opentone": { "command": "`) {
		t.Fatalf("print: %d %s %s", code, out, errw)
	}

	code, out, errw = run("--uninstall", "workbuddy", "--config-path", path)
	if code != 0 || errw != "" || !strings.Contains(out, "已移除") {
		t.Fatalf("uninstall: %d %s %s", code, out, errw)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"opentone"`) {
		t.Fatalf("opentone still in %s", raw)
	}

	code, _, errw = run("--install", "codex", "--config-path", path)
	if code != 2 || !strings.Contains(errw, "不支持") {
		t.Fatalf("unknown client: %d %s", code, errw)
	}
	code, _, errw = run("--install", "workbuddy", "--print", "workbuddy")
	if code != 2 || !strings.Contains(errw, "只能选一个") {
		t.Fatalf("two actions: %d %s", code, errw)
	}
}

func TestMCPSetupWorkBuddyDisabledHint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".workbuddy", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	existing := `{"mcpServers":{"opentone":{"command":"old","args":["mcp"],"disabled":true}}}`
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func() (int, string, string) {
		t.Helper()
		var out, errw bytes.Buffer
		code := runMain([]string{"--install", "workbuddy", "--config-path", path}, strings.NewReader(""), &out, &errw)
		return code, out.String(), errw.String()
	}

	code, out, errw := run()
	if code != 0 || errw != "" {
		t.Fatalf("install: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "已存在同名条目，已更新") || !strings.Contains(out, "停用状态") || !strings.Contains(out, "插件 → MCP 服务器") {
		t.Fatalf("disabled hint missing on update: %q", out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"disabled":true`) && !strings.Contains(string(raw), `"disabled": true`) {
		t.Fatalf("disabled flag must be kept: %s", raw)
	}

	code, out, errw = run()
	if code != 0 || errw != "" {
		t.Fatalf("second install: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "内容已是最新") || !strings.Contains(out, "停用状态") {
		t.Fatalf("disabled hint missing on unchanged: %q", out)
	}
}

// isolateConfigEnv points HOME, USERPROFILE, APPDATA and XDG_CONFIG_HOME at one temp
// dir, so no client config lookup can reach the developer's real files.
func isolateConfigEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home
}

// Claude Desktop and Cursor take the same entry into their own files; the
// isolated HOME keeps both writes inside the temp dir.
func TestMCPSetupOtherClients(t *testing.T) {
	home := isolateConfigEnv(t)
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errw bytes.Buffer
		code := runMain(args, strings.NewReader(""), &out, &errw)
		return code, out.String(), errw.String()
	}
	claudePath := filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	cursorPath := filepath.Join(home, ".cursor", "mcp.json")

	code, out, errw := run("--install", "claude-desktop", "--config-path", claudePath)
	if code != 0 || errw != "" || !strings.Contains(out, "已新建") {
		t.Fatalf("install claude-desktop: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "重启 Claude Desktop") {
		t.Fatalf("claude-desktop install must say it needs a restart: %q", out)
	}
	code, out, errw = run("--install", "cursor", "--config-path", cursorPath)
	if code != 0 || errw != "" || !strings.Contains(out, "已新建") {
		t.Fatalf("install cursor: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "在 Cursor 里重新连接") || strings.Contains(out, "Claude Desktop") || strings.Contains(out, "WorkBuddy") {
		t.Fatalf("cursor install talks about another client: %q", out)
	}
	raw, err := os.ReadFile(cursorPath)
	if err != nil || !strings.Contains(string(raw), `"mcpServers"`) || !strings.Contains(string(raw), `"opentone"`) {
		t.Fatalf("cursor config %s %v", raw, err)
	}
	code, out, errw = run("--print", "cursor")
	if code != 0 || errw != "" || !strings.Contains(out, `"opentone": { "command": "`) {
		t.Fatalf("print cursor: %d %s %s", code, out, errw)
	}
	code, out, errw = run("--uninstall", "claude-desktop", "--config-path", claudePath)
	if code != 0 || errw != "" || !strings.Contains(out, "已移除") {
		t.Fatalf("uninstall claude-desktop: %d %s %s", code, out, errw)
	}
}

// An entry left with "disabled": true in a client that has no enable switch gets that
// client's own wording: WorkBuddy's 插件 → MCP 服务器 hint is only for WorkBuddy.
func TestMCPSetupDisabledHintIsPerClient(t *testing.T) {
	home := isolateConfigEnv(t)
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errw bytes.Buffer
		code := runMain(args, strings.NewReader(""), &out, &errw)
		return code, out.String(), errw.String()
	}
	claudePath := filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte(`{"mcpServers":{"opentone":{"command":"old","args":["mcp"],"disabled":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errw := run("--install", "claude-desktop", "--config-path", claudePath)
	if code != 0 || errw != "" {
		t.Fatalf("install: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "Claude Desktop 的配置里带着 disabled") || strings.Contains(out, "WorkBuddy") || strings.Contains(out, "插件 → MCP 服务器") {
		t.Fatalf("claude-desktop disabled hint: %q", out)
	}
	if !strings.Contains(out, "重启 Claude Desktop") {
		t.Fatalf("restart hint missing: %q", out)
	}

	wbPath := filepath.Join(home, ".workbuddy", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(wbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wbPath, []byte(`{"mcpServers":{"opentone":{"command":"old","args":["mcp"],"disabled":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errw = run("--install", "workbuddy", "--config-path", wbPath)
	if code != 0 || errw != "" {
		t.Fatalf("install workbuddy: %d %s %s", code, out, errw)
	}
	if !strings.Contains(out, "插件 → MCP 服务器") || strings.Contains(out, "重启") {
		t.Fatalf("workbuddy disabled hint: %q", out)
	}
}
