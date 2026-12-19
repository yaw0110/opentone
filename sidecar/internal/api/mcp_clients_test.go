package api

import (
	"encoding/json"
	"github.com/yaw0110/opentone/sidecar/internal/clientsetup"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// isolateHome points HOME at a temp dir so every client config write stays out of
// the developer's real files (~/Library/Application Support/Claude, ~/.cursor, …).
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home
}

func mcpClientsReq(t *testing.T, srv *Server) []map[string]any {
	t.Helper()
	rr := credReq(t, srv, "GET", "/api/mcp/clients", "t", false, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("clients: %d %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Clients []map[string]any `json:"clients"`
		Enabled bool             `json:"enabled"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Enabled {
		t.Fatalf("master switch should start off: %s", rr.Body.String())
	}
	return body.Clients
}

func clientState(list []map[string]any, id string) map[string]any {
	for _, c := range list {
		if c["id"] == id {
			return c
		}
	}
	return nil
}

func mcpConfig(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	rr := credReq(t, srv, "GET", "/api/config", "t", false, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("config: %d", rr.Code)
	}
	var cfg map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// GET /api/mcp/clients lists the three writable clients; installed = the config
// directory exists, written = the key holds an opentone entry. Everything is read
// inside the isolated HOME.
func TestMCPClientsList(t *testing.T) {
	home := isolateHome(t)
	srv := toolServer(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}

	list := mcpClientsReq(t, srv)
	var ids []string
	for _, c := range list {
		ids = append(ids, c["id"].(string))
	}
	if strings.Join(ids, ",") != "claude-desktop,cursor,workbuddy" {
		t.Fatalf("clients %v", ids)
	}
	for _, c := range list {
		if c["installed"] != false || c["written"] != false || c["writable"] != true {
			t.Fatalf("%v before: %#v", c["id"], c)
		}
	}

	// Cursor installed (directory exists) with a config that has other servers only.
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cursorDir, "mcp.json"), []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Claude Desktop installed with an opentone entry already in it.
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "claude_desktop_config.json"),
		[]byte(`{"mcpServers":{"team":{"command":"y"},"opentone":{"command":"/old","args":["mcp"]}},"globalShortcut":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	list = mcpClientsReq(t, srv)
	claude := clientState(list, "claude-desktop")
	if claude["installed"] != true || claude["written"] != true {
		t.Fatalf("claude %#v", claude)
	}
	cursor := clientState(list, "cursor")
	if cursor["installed"] != true || cursor["written"] != false {
		t.Fatalf("cursor %#v", cursor)
	}
	wb := clientState(list, "workbuddy")
	if wb["installed"] != false || wb["written"] != false || wb["note"] == "" {
		t.Fatalf("workbuddy %#v", wb)
	}
	if !strings.HasPrefix(cursor["path"].(string), home) {
		t.Fatalf("cursor path not under the isolated HOME: %v", cursor["path"])
	}
}

// The one-click install: merges into the client's file, keeps other entries, and
// with openMaster opens [mcp].enabled in the same call. allowDownload stays off.
func TestMCPInstallOpensMasterSwitchOnlyWhenAsked(t *testing.T) {
	home := isolateHome(t)
	srv := toolServer(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "claude_desktop_config.json")
	original := `{"mcpServers":{"team":{"command":"y","args":[]}},"globalShortcut":"Cmd+Shift+Space"}` + "\n"
	if err := os.WriteFile(claudePath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without openMaster nothing in config.toml changes.
	rr := credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{"client":"claude-desktop"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rr.Code, rr.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res["client"] != "claude-desktop" || res["status"] != "added" || res["backup"] == nil {
		t.Fatalf("result %#v", res)
	}
	if _, ok := res["mcpEnabled"]; ok {
		t.Fatalf("master switch touched without asking: %#v", res)
	}
	if cfg := mcpConfig(t, srv); cfg["mcp"].(map[string]any)["enabled"] != false {
		t.Fatalf("master switch on: %#v", cfg["mcp"])
	}
	raw, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	servers := saved["mcpServers"].(map[string]any)
	if _, ok := servers["team"]; !ok {
		t.Fatalf("other entry dropped: %s", raw)
	}
	if saved["globalShortcut"] != "Cmd+Shift+Space" {
		t.Fatalf("top-level field dropped: %s", raw)
	}
	entry := servers["opentone"].(map[string]any)
	if entry["command"] != sidecarCommandForTest() {
		t.Fatalf("command %v", entry["command"])
	}
	info, err := os.Stat(claudePath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info, err)
	}

	// With openMaster: the master switch opens in the same call, download stays off.
	rr = credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{"client":"claude-desktop","openMaster":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("install2: %d %s", rr.Code, rr.Body.String())
	}
	res = nil
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res["status"] != "unchanged" || res["mcpEnabled"] != true {
		t.Fatalf("second result %#v", res)
	}
	mcp := mcpConfig(t, srv)["mcp"].(map[string]any)
	if mcp["enabled"] != true || mcp["allowDownload"] != false || mcp["allowWrite"] != true {
		t.Fatalf("mcp switches %#v", mcp)
	}
	if st := credReq(t, srv, "GET", "/api/mcp/status", "t", false, ""); !strings.Contains(st.Body.String(), `"enabled":true`) {
		t.Fatalf("status %s", st.Body.String())
	}

	// Idempotent: a third call leaves the file byte-identical and makes no backup.
	before, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	rr = credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{"client":"claude-desktop","openMaster":true}`)
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "backup") {
		t.Fatalf("third install: %d %s", rr.Code, rr.Body.String())
	}
	after, err := os.ReadFile(claudePath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("file changed on unchanged install")
	}
}

// The guide's one button: every installed writable client gets the entry in one call, with the
// user's other entries and unknown keys kept, and the master switch opens only because a write
// succeeded. A client that is not installed is left alone.
func TestMCPInstallAllWritesEveryInstalledClient(t *testing.T) {
	home := isolateHome(t)
	srv := toolServer(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "claude_desktop_config.json")
	if err := os.WriteFile(claudePath, []byte(`{"mcpServers":{"team":{"command":"y"}},"globalShortcut":"Cmd+Shift+Space"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cursorPath := filepath.Join(cursorDir, "mcp.json")
	if err := os.WriteFile(cursorPath, []byte(`{"mcpServers":{"other":{"command":"x"}},"cursorUnknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rr := credReq(t, srv, "POST", "/api/mcp/install-all", "t", false, `{"openMaster":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("install-all: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		Results    []bulkInstallResult `json:"results"`
		MCPEnabled bool                `json:"mcpEnabled"`
		MasterErr  string              `json:"masterError"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Results) != 2 || res.MasterErr != "" || !res.MCPEnabled {
		t.Fatalf("results %+v", res)
	}
	for _, r := range res.Results {
		if r.Error != "" || r.Status != "added" || r.Backup == "" {
			t.Fatalf("%s: %+v", r.Client, r)
		}
	}

	for path, keep := range map[string]string{claudePath: "globalShortcut", cursorPath: "cursorUnknown"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var saved map[string]any
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if _, ok := saved["mcpServers"].(map[string]any)["opentone"]; !ok {
			t.Fatalf("%s has no opentone entry: %s", path, raw)
		}
		if _, ok := saved[keep]; !ok {
			t.Fatalf("%s lost %s: %s", path, keep, raw)
		}
	}
	// WorkBuddy was not installed: no file was created for it.
	if _, err := os.Stat(filepath.Join(home, ".workbuddy", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("workbuddy config created without the client: %v", err)
	}
	mcp := mcpConfig(t, srv)["mcp"].(map[string]any)
	if mcp["enabled"] != true || mcp["allowDownload"] != false {
		t.Fatalf("mcp switches %#v", mcp)
	}

	// Idempotent: everything is already current, the files stay as they are, the switch stays on.
	before, _ := os.ReadFile(claudePath)
	rr = credReq(t, srv, "POST", "/api/mcp/install-all", "t", false, `{"openMaster":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("second install-all: %d %s", rr.Code, rr.Body.String())
	}
	res = struct {
		Results    []bulkInstallResult `json:"results"`
		MCPEnabled bool                `json:"mcpEnabled"`
		MasterErr  string              `json:"masterError"`
	}{}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Results {
		if r.Error != "" || r.Status != "unchanged" || r.Backup != "" {
			t.Fatalf("second %s: %+v", r.Client, r)
		}
	}
	after, _ := os.ReadFile(claudePath)
	if string(before) != string(after) {
		t.Fatal("unchanged install rewrote the file")
	}
}

// One broken client config does not stop the other client from being written; the switch opens
// because at least one write succeeded.
func TestMCPInstallAllKeepsGoingAfterAFailure(t *testing.T) {
	home := isolateHome(t)
	srv := toolServer(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "claude_desktop_config.json"), []byte(`{"mcpServers":`), 0o600); err != nil {
		t.Fatal(err)
	}
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cursorDir, "mcp.json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rr := credReq(t, srv, "POST", "/api/mcp/install-all", "t", false, `{"openMaster":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("install-all: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		Results    []bulkInstallResult `json:"results"`
		MCPEnabled bool                `json:"mcpEnabled"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	byID := map[string]bulkInstallResult{}
	for _, r := range res.Results {
		byID[r.Client] = r
	}
	if byID["claude-desktop"].Error == "" || byID["claude-desktop"].Status != "" {
		t.Fatalf("bad claude config: %+v", byID["claude-desktop"])
	}
	if byID["cursor"].Error != "" || byID["cursor"].Status != "added" {
		t.Fatalf("cursor not written: %+v", byID["cursor"])
	}
	if !res.MCPEnabled {
		t.Fatalf("master switch not opened after a successful write: %s", rr.Body.String())
	}
	if cfg := mcpConfig(t, srv)["mcp"].(map[string]any); cfg["enabled"] != true {
		t.Fatalf("master switch off: %#v", cfg)
	}
}

// Nothing could be written: the master switch stays off and no error is invented per client.
func TestMCPInstallAllLeavesTheSwitchOffWhenAllFail(t *testing.T) {
	home := isolateHome(t)
	srv := toolServer(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "claude_desktop_config.json"), []byte(`[1,2]`), 0o600); err != nil {
		t.Fatal(err)
	}

	rr := credReq(t, srv, "POST", "/api/mcp/install-all", "t", false, `{"openMaster":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("install-all: %d %s", rr.Code, rr.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if _, ok := res["mcpEnabled"]; ok {
		t.Fatalf("master switch reported without a write: %#v", res)
	}
	if cfg := mcpConfig(t, srv)["mcp"].(map[string]any); cfg["enabled"] != false {
		t.Fatalf("master switch opened without a write: %#v", cfg)
	}
}

// A config.toml that cannot be rewritten: the entry is still written into the
// client's file, but the master switch stays off and the response says so instead of
// claiming it was opened.
func TestMCPInstallReportsMasterSwitchFailure(t *testing.T) {
	home := isolateHome(t)
	dir := t.TempDir()
	srv := toolServer(t, dir)
	if runtime.GOOS == "windows" {
		t.Skip("layout checked on unix")
	}
	claudeDir := claudeConfigDir(home)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "claude_desktop_config.json")
	// A directory where config.toml.tmp has to go: every save of config.toml fails.
	cfgPath := srv.cfg.Path()
	blocker := filepath.Join(filepath.Dir(cfgPath), "blocker")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	if backup, err := os.ReadFile(cfgPath); err == nil {
		_ = os.WriteFile(filepath.Join(blocker, "config.toml"), backup, 0o600)
	}
	// config.toml.tmp as a directory makes os.WriteFile fail even though the parent is writable.
	if err := os.MkdirAll(cfgPath+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}

	rr := credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{"client":"claude-desktop","openMaster":true}`)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("install with a broken config.toml: %d %s", rr.Code, rr.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res["error"] != "master_switch_failed" {
		t.Fatalf("result %#v", res)
	}
	msg, _ := res["message"].(string)
	if !strings.Contains(msg, "已写入") || !strings.Contains(msg, "总开关") {
		t.Fatalf("message should say the file was written and the switch is off: %q", msg)
	}
	if res["status"] != "created" || res["client"] != "claude-desktop" {
		t.Fatalf("result %#v", res)
	}
	if _, ok := res["mcpEnabled"]; ok {
		t.Fatalf("mcpEnabled must not be reported: %#v", res)
	}
	// The file is there, the switch is not.
	if raw, err := os.ReadFile(claudePath); err != nil || !strings.Contains(string(raw), `"opentone"`) {
		t.Fatalf("client config %s %v", raw, err)
	}
	if cfg := mcpConfig(t, srv); cfg["mcp"].(map[string]any)["enabled"] != false {
		t.Fatalf("master switch on: %#v", cfg["mcp"])
	}
}

// Claude Code and Codex are not written; unknown ids get a readable 400.
func TestMCPInstallRefusesUnwritableClients(t *testing.T) {
	isolateHome(t)
	srv := toolServer(t, t.TempDir())
	for _, c := range []struct{ client, want string }{
		{"claude-code", "不支持"},
		{"codex", "不支持"},
		{"vscode", "不支持"},
	} {
		rr := credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{"client":"`+c.client+`"}`)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), c.want) {
			t.Fatalf("%s: %d %s", c.client, rr.Code, rr.Body.String())
		}
	}
	rr := credReq(t, srv, "POST", "/api/mcp/install", "t", false, `{}`)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "缺少 client") {
		t.Fatalf("missing client: %d %s", rr.Code, rr.Body.String())
	}
	rr = credReq(t, srv, "GET", "/api/mcp/install", "t", false, "")
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("method: %d", rr.Code)
	}
}

func sidecarCommandForTest() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe
}

// claudeConfigDir is where clientsetup puts Claude Desktop's config under home on
// this platform (macOS Library, Linux XDG_CONFIG_HOME, Windows APPDATA).
func claudeConfigDir(home string) string {
	c, _ := clientsetup.Lookup(clientsetup.ClaudeDesktop)
	return filepath.Dir(c.PathIn(home))
}
