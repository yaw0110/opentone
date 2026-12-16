package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// H1f: the assistant reads earlier conversations.

func sayIn(t *testing.T, srv *Server, sid, user, reply string) {
	t.Helper()
	for _, m := range []struct{ role, text string }{{"user", user}, {"assistant", reply}} {
		raw, _ := json.Marshal(map[string]any{"role": m.role, "content": m.text})
		if _, err := srv.db.AppendAgentMessage(sid, m.role, raw); err != nil {
			t.Fatal(err)
		}
	}
}

func appCall(t *testing.T, srv *Server, session, name string, args map[string]any) (map[string]any, *tools.ToolError) {
	t.Helper()
	res, terr := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceApp, SessionID: session}, name, args)
	if terr != nil {
		return nil, terr
	}
	raw, err := json.Marshal(tools.ForModel(res))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func sessionIDs(m map[string]any) string {
	var out []string
	for _, s := range m["sessions"].([]any) {
		out = append(out, s.(map[string]any)["id"].(string))
	}
	return strings.Join(out, ",")
}

func TestSessionToolsAreOnlyForTheInAppAssistant(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	has := func(names []string, tool string) bool {
		return strings.Contains(","+strings.Join(names, ",")+",", ","+tool+",")
	}
	app := listNames(t, srv, "app", "")
	for _, tool := range []string{"list_sessions", "read_session"} {
		if !has(app, tool) {
			t.Fatalf("app does not list %s: %v", tool, app)
		}
		for _, src := range []string{"mcp", "cli"} {
			if has(listNames(t, srv, src, ""), tool) {
				t.Fatalf("%s lists %s", src, tool)
			}
			_, m := callTool(t, srv, "", map[string]any{"name": tool, "source": src, "arguments": map[string]any{"session_id": "x"}})
			if code, _, _ := errOf(t, m); code != tools.CodeUnknownTool {
				t.Fatalf("%s %s: %s", src, tool, code)
			}
		}
		for _, line := range s2(srv.mcpToolList(false)) {
			if line == tool {
				t.Fatalf("tools/list shows %s", tool)
			}
		}
		if _, ok := srv.toolReg.LookupFor(tools.SourceMCP, tool); ok {
			t.Fatalf("LookupFor mcp finds %s", tool)
		}
		def, _ := srv.toolReg.Lookup(tool)
		if def.Risk != tools.RiskRead || def.Perm() != tools.PermRead {
			t.Fatalf("%s is %s / %s", tool, def.Risk, def.Perm())
		}
	}
}

func TestListSessionsToolSkipsTheCurrentAndTheDeletedAndCapsTheLimit(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	for _, id := range []string{"old", "cur", "gone"} {
		if _, err := srv.db.CreateAgentSession(id, "会话"+id); err != nil {
			t.Fatal(err)
		}
		sayIn(t, srv, id, "夜跑的歌", "好")
	}
	if _, err := srv.db.DeleteAgentSession("gone"); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{{}, {"query": "夜跑"}} {
		m, terr := appCall(t, srv, "cur", "list_sessions", args)
		if terr != nil || sessionIDs(m) != "old" {
			t.Fatalf("%v: %v %v", args, m, terr)
		}
	}
	m, _ := appCall(t, srv, "cur", "list_sessions", map[string]any{"query": "没有这个词"})
	if len(m["sessions"].([]any)) != 0 || m["note"] == nil {
		t.Fatalf("empty: %v", m)
	}
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("many%02d", i)
		if _, err := srv.db.CreateAgentSession(id, ""); err != nil {
			t.Fatal(err)
		}
		sayIn(t, srv, id, "你好", "你好")
	}
	for _, c := range []struct {
		limit any
		want  int
	}{{nil, 20}, {500, 50}, {3, 3}} {
		args := map[string]any{}
		if c.limit != nil {
			args["limit"] = c.limit
		}
		m, terr := appCall(t, srv, "cur", "list_sessions", args)
		if terr != nil || len(m["sessions"].([]any)) != c.want {
			t.Fatalf("limit %v: %d %v", c.limit, len(m["sessions"].([]any)), terr)
		}
	}
}

func TestListSessionsToolSince(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	if _, err := srv.db.CreateAgentSession("a", "近"); err != nil {
		t.Fatal(err)
	}
	sayIn(t, srv, "a", "x", "y")
	for since, want := range map[string]string{"7": "a", "1d": "a", "2000-01-01": "a", "2999-01-01": ""} {
		m, terr := appCall(t, srv, "", "list_sessions", map[string]any{"since": since})
		if terr != nil || sessionIDs(m) != want {
			t.Fatalf("since %s: %v %v", since, m, terr)
		}
	}
	for _, bad := range []string{"昨天", "-3", "2026-13-40", "99999"} {
		if _, terr := appCall(t, srv, "", "list_sessions", map[string]any{"since": bad}); terr == nil || terr.Code != tools.CodeInvalidArgs {
			t.Fatalf("since %q: %v", bad, terr)
		}
	}
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	if ms, ok := parseSince("3", now); !ok || ms != now.AddDate(0, 0, -3).UnixMilli() {
		t.Fatalf("3 days: %d %v", ms, ok)
	}
	if ms, ok := parseSince("2026-12-01", now); !ok || ms != time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local).UnixMilli() {
		t.Fatalf("date: %d %v", ms, ok)
	}
}

func TestReadSessionToolPagesAndAnswersNotFound(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	if _, err := srv.db.CreateAgentSession("s1", "夜跑歌单"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		sayIn(t, srv, "s1", fmt.Sprintf("问题%d", i), fmt.Sprintf("回答%d", i))
	}
	m, terr := appCall(t, srv, "cur", "read_session", map[string]any{"session_id": "s1", "limit": 4})
	if terr != nil {
		t.Fatal(terr)
	}
	if m["title"] != "夜跑歌单" || m["total"] != float64(10) || m["next_from"] != float64(5) || len(m["messages"].([]any)) != 4 || m["note"] != nil {
		t.Fatalf("page 1: %v", m)
	}
	m, _ = appCall(t, srv, "cur", "read_session", map[string]any{"session_id": "s1", "from": 5, "limit": 100})
	if len(m["messages"].([]any)) != 6 || m["next_from"] != nil || m["messages"].([]any)[0].(map[string]any)["seq"] != float64(5) {
		t.Fatalf("page 2: %v", m)
	}
	// the interface gets a one-line summary, the model the messages
	res, _ := srv.toolReg.Invoke(context.Background(), tools.Caller{Source: tools.SourceApp, SessionID: "cur"}, "read_session", map[string]any{"session_id": "s1", "from": 3, "limit": 4})
	ui, _ := tools.ForUI(res).(map[string]any)
	if ui["title"] != "夜跑歌单" || ui["first"] != 3 || ui["last"] != 6 || ui["count"] != 4 || ui["total"] != 10 || ui["messages"] != nil {
		t.Fatalf("ui: %v", ui)
	}
	// reading the session you are in is allowed, with a pointer that it is pointless
	m, _ = appCall(t, srv, "s1", "read_session", map[string]any{"session_id": "s1"})
	if m["note"] == nil {
		t.Fatalf("no note: %v", m)
	}
	// deleted, unknown, missing argument
	if _, err := srv.db.DeleteAgentSession("s1"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s1", "nope"} {
		if _, terr := appCall(t, srv, "cur", "read_session", map[string]any{"session_id": id}); terr == nil || terr.Code != tools.CodeNotFound || terr.Hint == "" {
			t.Fatalf("%s: %v", id, terr)
		}
	}
	if _, terr := appCall(t, srv, "cur", "read_session", map[string]any{}); terr == nil || terr.Code != tools.CodeInvalidArgs {
		t.Fatalf("missing: %v", terr)
	}
}

// The chain H1b built for the model: a playlist names the session that made it (created_by), and
// read_session opens that session.
func TestASessionIdFromAPlaylistCanBeRead(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	if _, err := srv.db.CreateAgentSession("sess_a", "夜跑歌单"); err != nil {
		t.Fatal(err)
	}
	sayIn(t, srv, "sess_a", "帮我做一张夜跑的歌单", "好，已经建好了「夜跑」")
	if code, b := doAs(t, srv, "POST", "/api/library/playlists", map[string]string{headerSession: "sess_a"}, map[string]any{"id": "u1", "name": "夜跑", "songs": []any{hSong("1")}}); code != 200 {
		t.Fatalf("create: %d %s", code, b)
	}
	m, terr := appCall(t, srv, "sess_b", "get_my_playlist", map[string]any{"playlist_id": "u1"})
	if terr != nil {
		t.Fatal(terr)
	}
	by, _ := m["created_by"].(string)
	if by != "sess_a" || m["created_by_title"] != "夜跑歌单" {
		t.Fatalf("get_my_playlist: %v", m)
	}
	read, terr := appCall(t, srv, "sess_b", "read_session", map[string]any{"session_id": by})
	if terr != nil {
		t.Fatal(terr)
	}
	msgs := read["messages"].([]any)
	if read["title"] != "夜跑歌单" || len(msgs) != 2 || !strings.Contains(msgs[0].(map[string]any)["text"].(string), "夜跑的歌单") {
		t.Fatalf("read_session: %v", read)
	}
	// and list_sessions finds the same session by what was said
	found, _ := appCall(t, srv, "sess_b", "list_sessions", map[string]any{"query": "夜跑"})
	if sessionIDs(found) != "sess_a" {
		t.Fatalf("list_sessions: %v", found)
	}
}
