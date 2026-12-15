package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// H1b: soft delete, one-operation playlist writes, and who-did-it on every row.

func doAs(t *testing.T, srv *Server, method, path string, headers map[string]string, body any) (int, []byte) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("X-Token", "t")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr.Code, rr.Body.Bytes()
}

// rawRows opens the server's database file next to the server and returns the first column
// of every row of q as text ("<nil>" for NULL).
func rawRows(t *testing.T, dir, q string, args ...any) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "data", "opentone.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v sql.NullString
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v.Valid {
			out = append(out, v.String)
		} else {
			out = append(out, "<nil>")
		}
	}
	return out
}

func one(t *testing.T, dir, q string, args ...any) string {
	t.Helper()
	got := rawRows(t, dir, q, args...)
	if len(got) != 1 {
		t.Fatalf("%s: %d rows %v", q, len(got), got)
	}
	return got[0]
}

func hSong(id string) map[string]any {
	return map[string]any{"id": id, "source": "qq", "name": "s" + id, "artist": "A"}
}

func TestPlaylistWritesRecordWhoDidIt(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	create := func(id string, h map[string]string) {
		t.Helper()
		if code, b := doAs(t, srv, "POST", "/api/library/playlists", h, map[string]any{"id": id, "name": "歌单" + id}); code != 200 {
			t.Fatalf("create %s: %d %s", id, code, b)
		}
	}
	createdBy := func(id string) string { return one(t, dir, `SELECT created_by FROM playlists WHERE id=?`, id) }

	create("p1", nil)
	if got := createdBy("p1"); got != "user" {
		t.Fatalf("by hand: %q", got)
	}
	create("p2", map[string]string{headerSession: "sess_abc123"})
	if got := createdBy("p2"); got != "sess_abc123" {
		t.Fatalf("assistant: %q", got)
	}
	create("p3", map[string]string{headerActor: "mcp:" + url.PathEscape("Cursor 客户端")})
	if got := createdBy("p3"); got != "mcp:Cursor 客户端" {
		t.Fatalf("external agent: %q", got)
	}
	create("p4", map[string]string{headerActor: "cli"})
	if got := createdBy("p4"); got != "cli" {
		t.Fatalf("command line: %q", got)
	}
	create("p5", map[string]string{headerActor: "system"})
	if got := createdBy("p5"); got != "system" {
		t.Fatalf("system: %q", got)
	}
	// A session id beats an actor header; anything malformed is the user.
	create("p6", map[string]string{headerSession: "sess_win", headerActor: "cli"})
	if got := createdBy("p6"); got != "sess_win" {
		t.Fatalf("session wins: %q", got)
	}
	create("p7", map[string]string{headerSession: "not a session id!", headerActor: "root"})
	if got := createdBy("p7"); got != "user" {
		t.Fatalf("malformed headers: %q", got)
	}
	create("p8", map[string]string{headerActor: "mcp:%zz"})
	if got := createdBy("p8"); got != "mcp" {
		t.Fatalf("bad escape: %q", got)
	}

	// Song rows and the playlist's updated_by follow whoever made each change.
	who := map[string]string{headerSession: "sess_add"}
	if code, b := doAs(t, srv, "POST", "/api/library/playlists/p1/songs", who, map[string]any{"songs": []any{hSong("1"), hSong("2")}}); code != 200 {
		t.Fatalf("add: %d %s", code, b)
	}
	if got := one(t, dir, `SELECT created_by FROM playlist_songs WHERE song_key='qq:1'`); got != "sess_add" {
		t.Fatalf("song created_by %q", got)
	}
	if got := one(t, dir, `SELECT updated_by FROM playlists WHERE id='p1'`); got != "sess_add" {
		t.Fatalf("playlist updated_by %q", got)
	}
	mcp := map[string]string{headerActor: "mcp:Claude"}
	if code, b := doAs(t, srv, "POST", "/api/library/playlists/p1/songs/remove", mcp, map[string]any{"keys": []string{"qq:1"}}); code != 200 {
		t.Fatalf("remove: %d %s", code, b)
	}
	if got := one(t, dir, `SELECT deleted_by FROM playlist_songs WHERE song_key='qq:1'`); got != "mcp:Claude" {
		t.Fatalf("song deleted_by %q", got)
	}
	if code, _ := doAs(t, srv, "PUT", "/api/library/playlists/p1/order", map[string]string{headerSession: "sess_ord"}, map[string]any{"keys": []string{"qq:2"}}); code != 204 {
		t.Fatal("order")
	}
	if got := one(t, dir, `SELECT updated_by FROM playlists WHERE id='p1'`); got != "sess_ord" {
		t.Fatalf("after reorder updated_by %q", got)
	}
	if code, _ := doAs(t, srv, "PUT", "/api/library/playlists/p1", map[string]string{headerActor: "cli"}, map[string]any{"name": "改名"}); code != 204 {
		t.Fatal("rename")
	}
	if got := one(t, dir, `SELECT updated_by FROM playlists WHERE id='p1'`); got != "cli" {
		t.Fatalf("after rename updated_by %q", got)
	}
	if code, _ := doAs(t, srv, "DELETE", "/api/library/playlists/p1", map[string]string{headerSession: "sess_del"}, nil); code != 204 {
		t.Fatal("delete")
	}
	if got := one(t, dir, `SELECT deleted_by FROM playlists WHERE id='p1'`); got != "sess_del" {
		t.Fatalf("playlist deleted_by %q", got)
	}
	if got := one(t, dir, `SELECT deleted_by FROM playlist_songs WHERE song_key='qq:2'`); got != "sess_del" {
		t.Fatalf("cascaded song deleted_by %q", got)
	}
	// The removal made earlier stays attributed to its own actor.
	if got := one(t, dir, `SELECT deleted_by FROM playlist_songs WHERE song_key='qq:1'`); got != "mcp:Claude" {
		t.Fatalf("earlier removal re-attributed: %q", got)
	}
	if code, b := doAs(t, srv, "GET", "/api/library", nil, nil); code != 200 || strings.Contains(string(b), `"id":"p1"`) {
		t.Fatalf("library still lists the deleted playlist: %s", b)
	}
}

func TestPlaylistEndpointErrors(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	for _, c := range []struct {
		method, path string
		body         any
		want         int
	}{
		{"POST", "/api/library/playlists", map[string]any{"id": "a", "name": ""}, 400},
		{"POST", "/api/library/playlists", map[string]any{"id": "", "name": "x"}, 400},
		{"POST", "/api/library/playlists", map[string]any{"id": "a", "name": "x", "songs": []any{map[string]any{"name": "no id"}}}, 400},
		{"POST", "/api/library/playlists", map[string]any{"id": "a", "name": "x"}, 200},
		{"POST", "/api/library/playlists", map[string]any{"id": "a", "name": "y"}, 409},
		{"POST", "/api/library/playlists/a/songs", map[string]any{"songs": []any{}}, 400},
		{"POST", "/api/library/playlists/zzz/songs", map[string]any{"songs": []any{hSong("1")}}, 404},
		{"POST", "/api/library/playlists/zzz/songs/remove", map[string]any{"keys": []string{"qq:1"}}, 404},
		{"PUT", "/api/library/playlists/zzz/order", map[string]any{"keys": []string{}}, 404},
		{"PUT", "/api/library/playlists/zzz", map[string]any{"name": "n"}, 404},
		{"PUT", "/api/library/playlists/a", map[string]any{"name": " "}, 400},
		{"DELETE", "/api/library/playlists/zzz", nil, 404},
		{"DELETE", "/api/library/playlists/default", nil, 409},
		{"PUT", "/api/library", []any{}, 405},
	} {
		if code, b := doAs(t, srv, c.method, c.path, nil, c.body); code != c.want {
			t.Errorf("%s %s %v: %d, want %d (%s)", c.method, c.path, c.body, code, c.want, b)
		}
	}
}

func TestDeleteSessionOverHTTPIsSoftAndCascades(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	sid := e.newSession(t)
	for _, row := range []struct{ role, payload string }{
		{"user", `{"role":"user","content":"找歌"}`},
		{"assistant", `{"role":"assistant","content":"好","ui":{"model":"m"}}`},
	} {
		if _, err := e.srv.db.AppendAgentMessage(sid, row.role, []byte(row.payload)); err != nil {
			t.Fatal(err)
		}
	}
	other := e.newSession(t)
	if code, _ := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid, nil); code != 200 && code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid, nil); code != 404 {
		t.Fatalf("deleted session readable: %d", code)
	}
	if code, _ := e.do(t, http.MethodGet, "/api/agent/sessions/"+sid+"/export", nil); code != 404 {
		t.Fatalf("deleted session exportable: %d", code)
	}
	if code, _ := e.do(t, http.MethodDelete, "/api/agent/sessions/"+sid, nil); code != 404 {
		t.Fatalf("second delete: %d", code)
	}
	list, _ := e.srv.agent.Sessions()
	if len(list) != 1 || list[0].ID != other {
		t.Fatalf("list after delete: %+v", list)
	}
	dir := filepath.Dir(e.srv.dataDir)
	if got := rawRows(t, dir, `SELECT deleted_by FROM agent_messages WHERE session_id=?`, sid); len(got) != 2 || got[0] != "user" {
		t.Fatalf("messages must stay, deleted: %v", got)
	}
	if one(t, dir, `SELECT COUNT(*) FROM agent_messages WHERE session_id=? AND deleted_at = (SELECT deleted_at FROM agent_sessions WHERE id=?)`, sid, sid) != "2" {
		t.Fatal("messages must share the session's deleted_at")
	}
}

func TestSessionExportHasEveryRecordAndNoKey(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto) // the configured key is "sk-test"
	sid := e.newSession(t)
	rows := []string{
		`{"role":"user","content":"找点跑步的歌"}`,
		`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"search_songs","arguments":"{\"query\":\"跑步\"}"}}],"ui":{"model":"m","usage":{"prompt_tokens":5}}}`,
		`{"role":"tool","tool_call_id":"c1","content":"{}","ui":{"name":"search_songs","ok":true}}`,
	}
	for i, p := range rows {
		role := []string{"user", "assistant", "tool"}[i]
		if _, err := e.srv.db.AppendAgentMessage(sid, role, []byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	e.do(t, http.MethodPut, "/api/agent/sessions/"+sid, map[string]any{"title": "跑步歌单"})
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/agent/sessions/"+sid+"/export", nil)
	req.Header.Set("X-Token", "t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("export: %d %s", resp.StatusCode, buf.String())
	}
	if strings.Contains(buf.String(), "sk-test") || strings.Contains(strings.ToLower(buf.String()), "apikey") {
		t.Fatalf("export leaks the key: %s", buf.String())
	}
	var out struct {
		Format   string `json:"format"`
		Version  int    `json:"version"`
		Session  struct{ ID, Title string }
		Messages []struct {
			Seq       int             `json:"seq"`
			Role      string          `json:"role"`
			CreatedBy string          `json:"createdBy"`
			Payload   json.RawMessage `json:"payload"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Format != "opentone-session" || out.Version != 1 || out.Session.ID != sid || out.Session.Title != "跑步歌单" || len(out.Messages) != 3 {
		t.Fatalf("export shape: %+v", out)
	}
	if out.Messages[1].CreatedBy != sid || out.Messages[0].CreatedBy != "user" || !bytes.Contains(out.Messages[1].Payload, []byte(`"usage"`)) {
		t.Fatalf("records must be whole, UI part included: %+v", out.Messages)
	}
}

func TestCommandToTheWindowCarriesWhoAsked(t *testing.T) {
	s := testAgentServer(t)
	s.rememberClient("Cursor", "1.0")
	sub := s.agentHub.Subscribe()
	defer s.agentHub.Unsubscribe(sub)
	ask := func(c tools.Caller) map[string]any {
		t.Helper()
		ctx := tools.WithCaller(t.Context(), c)
		go func() {
			_, _ = s.dispatchToUI(ctx, "playlist.create", map[string]any{"name": "x"}, 50*time.Millisecond)
		}()
		ev := <-sub.C
		var cmd map[string]any
		if err := json.Unmarshal(ev.Data, &cmd); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	if cmd := ask(tools.Caller{Source: tools.SourceMCP}); cmd["by"] != "mcp:Cursor" || cmd["session"] != nil {
		t.Fatalf("mcp: %v", cmd)
	}
	if cmd := ask(tools.Caller{Source: tools.SourceCLI}); cmd["by"] != "cli" {
		t.Fatalf("cli: %v", cmd)
	}
	// The assistant is identified by its session, which the window sends as X-OpenTone-Session.
	if cmd := ask(tools.Caller{Source: tools.SourceApp, SessionID: "sess_1"}); cmd["session"] != "sess_1" || cmd["by"] != nil {
		t.Fatalf("app: %v", cmd)
	}
	if got := actorHeaderValue("mcp:Cursor 客户端"); got != "mcp:Cursor%20%E5%AE%A2%E6%88%B7%E7%AB%AF" {
		t.Fatalf("escaped header: %q", got)
	}
}

func TestActorForCaller(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	for _, c := range []struct {
		caller tools.Caller
		want   string
	}{
		{tools.Caller{Source: tools.SourceApp, SessionID: "sess_dl"}, "sess_dl"},
		{tools.Caller{Source: tools.SourceCLI}, "cli"},
		{tools.Caller{Source: tools.SourceMCP}, "mcp"},
	} {
		if got := srv.actorFor(c.caller); got != c.want {
			t.Errorf("%v: %q, want %q", c.caller, got, c.want)
		}
	}
}

func TestToolResultsNameTheSessionThatChangedAPlaylist(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	if _, err := srv.db.CreateAgentSession("sess_a", "夜跑歌单"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.db.CreateAgentSession("sess_b", "补几首"); err != nil {
		t.Fatal(err)
	}
	h := func(id string) map[string]string { return map[string]string{headerSession: id} }
	if code, b := doAs(t, srv, "POST", "/api/library/playlists", h("sess_a"), map[string]any{"id": "u1", "name": "夜跑", "songs": []any{hSong("1")}}); code != 200 {
		t.Fatalf("create: %d %s", code, b)
	}
	if code, b := doAs(t, srv, "POST", "/api/library/playlists/u1/songs", h("sess_b"), map[string]any{"songs": []any{hSong("2")}}); code != 200 {
		t.Fatalf("add: %d %s", code, b)
	}
	if code, b := doAs(t, srv, "POST", "/api/library/playlists/u1/songs", nil, map[string]any{"songs": []any{hSong("3")}}); code != 200 {
		t.Fatalf("add by hand: %d %s", code, b)
	}

	_, m := callTool(t, srv, "", map[string]any{"name": "list_my_playlists", "source": "app", "arguments": map[string]any{}})
	rows := m["result"].(map[string]any)["playlists"].([]any)
	row := rows[0].(map[string]any)
	if row["created_by"] != "sess_a" || row["created_by_title"] != "夜跑歌单" || row["updated_by"] != "user" || row["updated_by_title"] != nil {
		t.Fatalf("list_my_playlists: %v", row)
	}
	_, m = callTool(t, srv, "", map[string]any{"name": "get_my_playlist", "source": "app", "arguments": map[string]any{"playlist_id": "u1"}})
	res := m["result"].(map[string]any)
	if res["created_by"] != "sess_a" || res["created_by_title"] != "夜跑歌单" {
		t.Fatalf("get_my_playlist: %v", res)
	}
	byName := map[string]map[string]any{}
	for _, raw := range res["songs"].([]any) {
		sg := raw.(map[string]any)
		byName[sg["name"].(string)] = sg
	}
	if byName["s1"]["added_by"] != nil {
		t.Fatalf("a song added by the playlist's creator needs no mark: %v", byName["s1"])
	}
	if byName["s2"]["added_by"] != "sess_b" || byName["s2"]["added_by_title"] != "补几首" || byName["s3"]["added_by"] != "user" {
		t.Fatalf("songs: %v", byName)
	}
	// A session that was deleted keeps its id on the row but has no title to show.
	if _, err := srv.db.DeleteAgentSession("sess_b"); err != nil {
		t.Fatal(err)
	}
	_, m = callTool(t, srv, "", map[string]any{"name": "get_my_playlist", "source": "app", "arguments": map[string]any{"playlist_id": "u1"}})
	for _, raw := range m["result"].(map[string]any)["songs"].([]any) {
		sg := raw.(map[string]any)
		if sg["name"] == "s2" && (sg["added_by"] != "sess_b" || sg["added_by_title"] != nil) {
			t.Fatalf("deleted session: %v", sg)
		}
	}
}

func TestOtherBusinessDeletesOverHTTPAreSoft(t *testing.T) {
	dir := t.TempDir()
	srv := toolServer(t, dir)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/blacklist/keywords", map[string]any{"keyword": "live"}},
		{"DELETE", "/api/blacklist/keywords?k=live", nil},
		{"POST", "/api/history", map[string]any{"song": hSong("1")}},
		{"DELETE", "/api/history", nil},
	} {
		if code, b := doAs(t, srv, c.method, c.path, map[string]string{headerSession: "sess_x"}, c.body); code != 200 && code != 204 {
			t.Fatalf("%s %s: %d %s", c.method, c.path, code, b)
		}
	}
	if got := one(t, dir, `SELECT deleted_by FROM blacklist_keywords WHERE keyword='live'`); got != "user" {
		t.Fatalf("blacklist deleted_by %q (keywords are only changed by the user)", got)
	}
	if got := one(t, dir, `SELECT deleted_by FROM play_history`); got != "sess_x" {
		t.Fatalf("history cleared by %q", got)
	}
}

func TestSessionExportCanBeSavedToAChosenFile(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	sid := e.newSession(t)
	if _, err := e.srv.db.AppendAgentMessage(sid, "user", []byte(`{"role":"user","content":"嗨"}`)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "对话.json")
	if code, m := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/export", map[string]any{"path": good}); code != 200 || m["path"] != good {
		t.Fatalf("save: %d %v", code, m)
	}
	raw, err := os.ReadFile(good)
	if err != nil || !bytes.Contains(raw, []byte(`"opentone-session"`)) || !bytes.Contains(raw, []byte("嗨")) {
		t.Fatalf("file: %v %s", err, raw)
	}
	if st, _ := os.Stat(good); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	for name, path := range map[string]string{
		"relative":   "export.json",
		"not json":   filepath.Join(dir, "x.txt"),
		"no folder":  filepath.Join(dir, "nope", "x.json"),
		"a folder":   dir + ".json",
		"empty path": "",
	} {
		if name == "a folder" {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if code, _ := e.do(t, http.MethodPost, "/api/agent/sessions/"+sid+"/export", map[string]any{"path": path}); code != 400 {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, _ := e.do(t, http.MethodPost, "/api/agent/sessions/nope/export", map[string]any{"path": filepath.Join(dir, "y.json")}); code != 404 {
		t.Fatalf("missing session: %d", code)
	}
}
