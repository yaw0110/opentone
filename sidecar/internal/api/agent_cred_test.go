package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// credReq sends one request with the given X-Token (or ?token= when query is true).
func credReq(t *testing.T, srv *Server, method, path, token string, query bool, body string) *httptest.ResponseRecorder {
	t.Helper()
	if query {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "token=" + token
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if !query && token != "" {
		req.Header.Set("X-Token", token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr
}

func setMCP(t *testing.T, srv *Server, on bool) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"mcp": map[string]any{"enabled": on}})
	if rr := credReq(t, srv, "PUT", "/api/config", "t", false, string(b)); rr.Code != 200 {
		t.Fatalf("set mcp %v: %d %s", on, rr.Code, rr.Body.String())
	}
}

// D-31: the external agent credential is not the app's token and is only good
// for /mcp and /api/tools*, never as source app.
func TestAgentCredentialMatrix(t *testing.T) {
	home := t.TempDir() // /api/mcp/install would write under HOME
	t.Setenv("HOME", home)
	setupUserDirs(t, home) // the default config's download dir must land under HOME too, not ~/Music
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	srv := toolServer(t, t.TempDir())
	agentTok := srv.AgentToken()
	if agentTok == "" || agentTok == "t" {
		t.Fatalf("agent token %q", agentTok)
	}
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`

	// Switch off: the agent credential is refused everywhere.
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/tools?source=cli", ""},
		{"POST", "/api/tools/call", `{"name":"list_platforms","source":"cli"}`},
		{"POST", "/mcp", initBody},
	} {
		rr := credReq(t, srv, c.method, c.path, agentTok, false, c.body)
		if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "mcp_disabled") {
			t.Fatalf("off %s %s: %d %s", c.method, c.path, rr.Code, rr.Body.String())
		}
	}

	setMCP(t, srv, true)

	// The runtime file carries the agent credential, never the app token.
	srv.mu.Lock()
	srv.publicURL = "http://127.0.0.1:1"
	srv.mu.Unlock()
	srv.syncMCPFile()
	raw, err := os.ReadFile(srv.runtimePath())
	if err != nil {
		t.Fatal(err)
	}
	var rt struct{ Token string }
	_ = json.Unmarshal(raw, &rt)
	if rt.Token != agentTok || strings.Contains(string(raw), `"t"`) {
		t.Fatalf("runtime file has wrong token")
	}

	ok := []struct{ method, path, body string }{
		{"GET", "/api/tools?source=cli", ""},
		{"GET", "/api/tools?source=mcp", ""},
		{"POST", "/api/tools/call", `{"name":"list_platforms","source":"cli"}`},
		{"POST", "/api/tools/call", `{"name":"list_platforms","source":"mcp"}`},
		{"POST", "/mcp", initBody},
	}
	for _, c := range ok {
		if rr := credReq(t, srv, c.method, c.path, agentTok, false, c.body); rr.Code != 200 {
			t.Fatalf("allowed %s %s: %d %s", c.method, c.path, rr.Code, rr.Body.String())
		}
	}

	// Declaring app with the agent credential is refused.
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/tools?source=app", ""},
		{"POST", "/api/tools/call", `{"name":"list_platforms","source":"app"}`},
		{"POST", "/api/tools/call", `{"name":"download_songs","source":"app","arguments":{"song_refs":["s_zzzzzzzzzzzz"]}}`},
	} {
		rr := credReq(t, srv, c.method, c.path, agentTok, false, c.body)
		if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "source_denied") {
			t.Fatalf("app %s %s: %d %s", c.method, c.path, rr.Code, rr.Body.String())
		}
	}

	// Every other route is 401 for the agent credential, header or query.
	denied := []struct{ method, path, body string }{
		{"GET", "/api/platforms", ""},
		{"GET", "/api/agent/events", ""},
		{"POST", "/api/agent/ack", `{"id":"x","ok":true}`},
		{"GET", "/api/downloads", ""},
		{"POST", "/api/downloads", `{"song":{"id":"1","name":"a","source":"qq"}}`},
		{"GET", "/api/config", ""},
		{"PUT", "/api/config", `{"mcp":{"allowDownload":true}}`},
		{"GET", "/api/state/x", ""},
		{"GET", "/api/mcp/status", ""},
		{"POST", "/api/mcp/install", `{"client":"workbuddy"}`},
		{"POST", "/api/mcp/install", `{"client":"claude-desktop","openMaster":true}`},
		{"POST", "/api/mcp/install-all", `{"openMaster":true}`},
		{"GET", "/api/mcp/clients", ""},
		{"GET", "/api/events", ""},
		{"POST", "/api/tools/songs", `{"song_refs":[]}`},
		{"GET", "/api/agent/sessions", ""},
		{"GET", "/api/agent/config", ""},
	}
	for _, q := range []bool{false, true} {
		for _, c := range denied {
			rr := credReq(t, srv, c.method, c.path, agentTok, q, c.body)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("denied(query=%v) %s %s: %d %s", q, c.method, c.path, rr.Code, rr.Body.String())
			}
		}
	}
	// The agent credential is not accepted as a query parameter on tool routes either.
	if rr := credReq(t, srv, "GET", "/api/tools?source=cli", agentTok, true, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("query on tools: %d", rr.Code)
	}

	// The app token still acts as app on /api/tools/call (no Origin).
	if rr := credReq(t, srv, "POST", "/api/tools/call", "t", false, `{"name":"list_platforms","source":"app"}`); rr.Code != 200 {
		t.Fatalf("main app call: %d %s", rr.Code, rr.Body.String())
	}

	// Switch off again: old credential dead, a fresh one replaces it.
	setMCP(t, srv, false)
	for _, c := range ok {
		rr := credReq(t, srv, c.method, c.path, agentTok, false, c.body)
		if rr.Code == 200 {
			t.Fatalf("after off %s %s still 200", c.method, c.path)
		}
	}
	if srv.AgentToken() == agentTok {
		t.Fatalf("agent token not rotated after switch off")
	}
}

// F6: clientInfo is shown in settings; keep it short and printable.
func TestRememberClientSanitized(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	long := strings.Repeat("名", 100)
	srv.rememberClient("Claude\x1b[31m Code\n\t"+long, "2.1\u0000.0‮")
	c := srv.lastMCPClient()
	if c == nil {
		t.Fatal("not remembered")
	}
	if strings.ContainsAny(c.Name, "\x1b\n\t") || strings.ContainsAny(c.Version, "\x00‮") {
		t.Fatalf("control chars kept %q %q", c.Name, c.Version)
	}
	if n := len([]rune(c.Name)); n != 64 || !strings.HasPrefix(c.Name, "Claude[31m Code") {
		t.Fatalf("name %d %q", n, c.Name)
	}
	if c.Version != "2.1.0" {
		t.Fatalf("version %q", c.Version)
	}
	// Only control characters: treated as no name.
	srv2 := toolServer(t, t.TempDir())
	srv2.rememberClient("\x00\x01", "1")
	if srv2.lastMCPClient() != nil {
		t.Fatal("blank name remembered")
	}
}
