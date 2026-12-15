package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rowCount counts rows of a table matching where (all rows when empty), deleted ones included.
func rowCount(t *testing.T, db *DB, table, where string, args ...any) int {
	t.Helper()
	q := `SELECT COUNT(*) FROM ` + table
	if where != "" {
		q += ` WHERE ` + where
	}
	var n int
	if err := db.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func str(t *testing.T, db *DB, q string, args ...any) string {
	t.Helper()
	var v sql.NullString
	if err := db.db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v.String
}

func TestDeletedDownloadIsHiddenKeptAndStaysDeleted(t *testing.T) {
	db, _ := openTest(t)
	row := DownloadRow{ID: "d1", Kind: "download", Status: "done", Stage: "done", Progress: 1, CreatedAt: time.UnixMilli(5), Data: []byte(`{}`), CreatedBy: "mcp:Cursor"}
	if err := db.SaveDownloads([]DownloadRow{row}); err != nil {
		t.Fatal(err)
	}
	if got := str(t, db, `SELECT created_by FROM downloads WHERE id='d1'`); got != "mcp:Cursor" {
		t.Fatalf("created_by = %q", got)
	}
	if err := db.DeleteDownload("d1", "sess42"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Downloads(); len(got) != 0 {
		t.Fatalf("deleted download is visible: %+v", got)
	}
	if rowCount(t, db, "downloads", "id='d1' AND deleted_by='sess42' AND deleted_at IS NOT NULL") != 1 {
		t.Fatal("row must stay, marked deleted by sess42")
	}
	// A late snapshot of the removed task must not bring it back.
	if err := db.SaveDownloads([]DownloadRow{row}); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Downloads(); len(got) != 0 {
		t.Fatalf("snapshot resurrected the download: %+v", got)
	}
}

func TestDeletePlaylistCascadesWithOneTimestamp(t *testing.T) {
	db, _ := openTest(t)
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "u1", Name: "跑步", Index: -1,
		Songs: []json.RawMessage{song("a", "1"), song("a", "2"), song("a", "3")}}, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RemovePlaylistSongs("u1", []string{"a:3"}, "s2"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeletePlaylist("u1", "s3"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Playlists(); len(got) != 0 {
		t.Fatalf("deleted playlist is visible: %+v", got)
	}
	if rowCount(t, db, "playlists", "") != 1 || rowCount(t, db, "playlist_songs", "") != 3 {
		t.Fatal("rows must be kept")
	}
	// The two songs that were live go with the playlist: same deleted_at, same deleter.
	if n := rowCount(t, db, "playlist_songs", `deleted_by = 's3' AND deleted_at = (SELECT deleted_at FROM playlists WHERE id='u1')`); n != 2 {
		t.Fatalf("want 2 songs deleted together with the playlist, got %d", n)
	}
	// The one removed earlier keeps its own record.
	if got := str(t, db, `SELECT deleted_by FROM playlist_songs WHERE song_key='a:3'`); got != "s2" {
		t.Fatalf("earlier removal re-attributed to %q", got)
	}
	if err := db.DeletePlaylist("u1", "s3"); err != ErrPlaylistMissing {
		t.Fatalf("second delete: %v", err)
	}
}

func TestReAddingIsANewRowNeverARevival(t *testing.T) {
	db, _ := openTest(t)
	mk := func(by string, songs ...json.RawMessage) {
		t.Helper()
		if _, err := db.CreatePlaylist(NewPlaylist{ID: "default", Name: "我的歌单", Index: -1, Songs: songs}, by); err != nil {
			t.Fatal(err)
		}
	}
	mk("user", song("a", "1"))
	// Adding the same song again is refused while it is live, accepted as a new row once removed.
	if n, skipped, _ := db.AddPlaylistSongs("default", []json.RawMessage{song("a", "1")}, -1, "s1"); n != 0 || len(skipped) != 1 {
		t.Fatalf("duplicate: added=%d skipped=%v", n, skipped)
	}
	if _, err := db.RemovePlaylistSongs("default", []string{"a:1"}, "s1"); err != nil {
		t.Fatal(err)
	}
	if n, _, err := db.AddPlaylistSongs("default", []json.RawMessage{song("a", "1")}, -1, "s2"); err != nil || n != 1 {
		t.Fatalf("re-add: %d %v", n, err)
	}
	if rowCount(t, db, "playlist_songs", "song_key='a:1'") != 2 || rowCount(t, db, "playlist_songs", "song_key='a:1' AND deleted_at IS NULL") != 1 {
		t.Fatal("want 2 rows for the song, one live")
	}
	if got := str(t, db, `SELECT created_by FROM playlist_songs WHERE song_key='a:1' AND deleted_at IS NULL`); got != "s2" {
		t.Fatalf("new row created_by = %q", got)
	}
	// The same for a playlist: a deleted id cannot be reused, the undo path inserts a new id.
	if err := db.DeletePlaylist("default", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "default", Name: "我的歌单", Index: -1}, "user"); err != ErrPlaylistExists {
		t.Fatalf("reusing a deleted playlist id: %v", err)
	}
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "u9", Name: "我的歌单", Index: -1, Songs: []json.RawMessage{song("a", "1")}}, "user"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Playlists(); len(got) != 1 || got[0].ID != "u9" || len(got[0].Songs) != 1 {
		t.Fatalf("after re-create: %+v", got)
	}
}

func TestPlaylistOperations(t *testing.T) {
	db, _ := openTest(t)
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "a", Name: "A", Index: -1}, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "c", Name: "C", Index: -1}, "user"); err != nil {
		t.Fatal(err)
	}
	// Insert in the middle of the playlists.
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "b", Name: "B", Index: 1}, "user"); err != nil {
		t.Fatal(err)
	}
	ids := func() string {
		got, _ := db.Playlists()
		var out []string
		for _, p := range got {
			out = append(out, p.ID)
		}
		return strings.Join(out, ",")
	}
	if ids() != "a,b,c" {
		t.Fatalf("order: %s", ids())
	}
	if n, _, err := db.AddPlaylistSongs("a", []json.RawMessage{song("x", "1"), song("x", "2"), song("x", "3")}, -1, "user"); err != nil || n != 3 {
		t.Fatalf("add: %d %v", n, err)
	}
	keys := func() string {
		got, _ := db.Playlists()
		var out []string
		for _, s := range got[0].Songs {
			k, _ := songKey(s)
			out = append(out, k)
		}
		return strings.Join(out, ",")
	}
	// Insert at a position (undo of a removal): the others shift down.
	if _, err := db.RemovePlaylistSongs("a", []string{"x:2"}, "user"); err != nil {
		t.Fatal(err)
	}
	if keys() != "x:1,x:3" {
		t.Fatalf("after remove: %s", keys())
	}
	if _, _, err := db.AddPlaylistSongs("a", []json.RawMessage{song("x", "2")}, 1, "user"); err != nil || keys() != "x:1,x:2,x:3" {
		t.Fatalf("insert at index: %s %v", keys(), err)
	}
	// Reorder moves only positions; unlisted keys follow in their old order.
	before := str(t, db, `SELECT updated_by FROM playlist_songs WHERE song_key='x:1'`)
	if err := db.ReorderPlaylistSongs("a", []string{"x:3", "x:1", "nope"}, "sess"); err != nil || keys() != "x:3,x:1,x:2" {
		t.Fatalf("reorder: %s %v", keys(), err)
	}
	if after := str(t, db, `SELECT updated_by FROM playlist_songs WHERE song_key='x:1'`); after != before {
		t.Fatalf("reorder rewrote updated_by of a song: %q -> %q", before, after)
	}
	if got := str(t, db, `SELECT updated_by FROM playlists WHERE id='a'`); got != "sess" {
		t.Fatalf("playlist updated_by = %q", got)
	}
	// Rename + sort: updated_by changes, created_by does not.
	name, sort := "夜跑", "name"
	if err := db.UpdatePlaylist("a", PlaylistPatch{Name: &name, Sort: &sort}, "sess2"); err != nil {
		t.Fatal(err)
	}
	got, _ := db.Playlists()
	if got[0].Name != "夜跑" || got[0].Sort != "name" || got[0].CreatedBy != "user" || got[0].UpdatedBy != "sess2" {
		t.Fatalf("update: %+v", got[0])
	}
	empty := " "
	if err := db.UpdatePlaylist("a", PlaylistPatch{Name: &empty}, "user"); err != ErrPlaylistName {
		t.Fatalf("blank name: %v", err)
	}
	if err := db.UpdatePlaylist("zzz", PlaylistPatch{Name: &name}, "user"); err != ErrPlaylistMissing {
		t.Fatalf("missing: %v", err)
	}
	// SongBy is parallel to Songs.
	if len(got[0].SongBy) != len(got[0].Songs) {
		t.Fatalf("SongBy: %v", got[0].SongBy)
	}
}

func TestSoftDeleteOfEveryOtherBusinessTable(t *testing.T) {
	db, _ := openTest(t)

	// blacklist: deleted entries vanish, the row stays, the same keyword can be added again.
	if err := db.AddBlacklistKeyword("Live"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBlacklistKeyword("live"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistKeyword("live"); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "blacklist_keywords", "keyword='live'") != 2 || rowCount(t, db, "blacklist_keywords", "keyword='live' AND deleted_at IS NULL") != 1 {
		t.Fatal("blacklist keyword: want a deleted row and a new live row")
	}
	bs := BlacklistSong{ID: "1", Source: "qq", Name: "n", Artist: "a"}
	if err := db.AddBlacklistSong(bs); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBlacklistSong("qq:1"); err != nil {
		t.Fatal(err)
	}
	assertBlacklist(t, db, []string{"live"}, nil)
	if err := db.AddBlacklistSong(bs); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "blacklist_songs", "song_key='qq:1'") != 2 {
		t.Fatal("blacklist song: want 2 rows")
	}

	// filter rules.
	rules, _ := db.ListFilterRules()
	if len(rules) != 1 {
		t.Fatalf("seeded rules: %+v", rules)
	}
	if err := db.DeleteFilterRule(rules[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.ListFilterRules(); len(got) != 0 {
		t.Fatalf("deleted rule is visible: %+v", got)
	}
	if rowCount(t, db, "filter_rules", "deleted_by='user'") != 1 {
		t.Fatal("rule row must stay, deleted by user")
	}
	if err := db.DeleteFilterRule(rules[0].ID); err != ErrRuleMissing {
		t.Fatalf("second delete: %v", err)
	}
	if err := db.UpdateFilterRule(rules[0]); err != ErrRuleMissing {
		t.Fatalf("update of a deleted rule: %v", err)
	}

	// play history: clear hides but keeps.
	if err := db.AddPlay(song("a", "1"), time.UnixMilli(1)); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearHistory("cli"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.RecentPlays(10); len(got) != 0 {
		t.Fatalf("history: %+v", got)
	}
	if rowCount(t, db, "play_history", "deleted_by='cli'") != 1 {
		t.Fatal("history row must stay")
	}

	// mapping flow: pending and trial are soft-deleted when the map is confirmed; mapping itself is physical.
	from, to := song("qq", "5"), song("kuwo", "6")
	if _, err := db.UpsertSourceMapPending([]json.RawMessage{from}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertSourceMapTrial(from, to, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertSourceMap(from, to, "user"); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "source_map_pending", "from_key='qq:5' AND deleted_by='user' AND deleted_at IS NOT NULL") != 1 ||
		rowCount(t, db, "source_map_trials", "from_key='qq:5' AND deleted_by='user' AND deleted_at IS NOT NULL") != 1 {
		t.Fatal("pending and trial rows must stay, deleted")
	}
	if p, _ := db.ListSourceMapPending(); len(p) != 0 {
		t.Fatalf("pending visible: %+v", p)
	}
	if tr, _ := db.GetSourceMapTrial("qq:5"); tr != nil {
		t.Fatalf("trial visible: %+v", tr)
	}
	// Removing the map frees the song to queue again: a new pending row.
	if err := db.DeleteSourceMap("qq:5"); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.UpsertSourceMapPending([]json.RawMessage{from}); n != 1 {
		t.Fatalf("re-queue: %d", n)
	}
	if rowCount(t, db, "source_map_pending", "from_key='qq:5'") != 2 {
		t.Fatal("want a deleted and a new pending row")
	}
	if tr, err := db.DeleteSourceMapTrial("qq:5", "system"); err != nil || tr != nil {
		t.Fatalf("no live trial: %+v %v", tr, err)
	}
	if err := db.UpsertSourceMapTrial(from, to, 2); err != nil {
		t.Fatal(err)
	}
	if tr, _ := db.DeleteSourceMapTrial("qq:5", "system"); tr == nil {
		t.Fatal("trial should be returned")
	}
	if rowCount(t, db, "source_map_trials", "from_key='qq:5'") != 2 {
		t.Fatal("trial rows are kept")
	}
	if err := db.DeleteSourceMapPending("qq:5", "user"); err != nil {
		t.Fatal(err)
	}
}

func TestSongRefPruneSoftDeletesAndRefCanComeBack(t *testing.T) {
	db, _ := openTest(t)
	rows := []SongRefRow{
		{Ref: "s_a", Song: song("a", "1"), UpdatedAt: 100},
		{Ref: "s_b", Song: song("a", "2"), UpdatedAt: 200},
		{Ref: "s_c", Song: song("a", "3"), UpdatedAt: 300},
	}
	if err := db.PutSongRefs(rows); err != nil {
		t.Fatal(err)
	}
	if n, err := db.PruneSongRefs(150, 0); err != nil || n != 1 {
		t.Fatalf("age prune: %d %v", n, err)
	}
	if n, err := db.PruneSongRefs(0, 1); err != nil || n != 1 {
		t.Fatalf("count prune: %d %v", n, err)
	}
	if got, _ := db.GetSongRef("s_a"); got != nil {
		t.Fatal("pruned ref is visible")
	}
	if rowCount(t, db, "song_refs", "") != 3 || rowCount(t, db, "song_refs", "deleted_by='system'") != 2 {
		t.Fatal("pruned rows must stay, deleted by system")
	}
	if c, _ := db.SongRefCount(); c != 1 {
		t.Fatalf("live refs: %d", c)
	}
	// Handing the same ref out again is a new row (the old one stays deleted).
	if err := db.PutSongRefs([]SongRefRow{{Ref: "s_a", Song: song("a", "1"), UpdatedAt: 400}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetSongRef("s_a"); got == nil || got.UpdatedAt != 400 {
		t.Fatalf("ref after re-put: %+v", got)
	}
	if rowCount(t, db, "song_refs", "ref='s_a'") != 2 {
		t.Fatal("want a deleted and a new row for s_a")
	}
}

func TestDeleteAgentSessionCascadesToMessages(t *testing.T) {
	db, _ := openTest(t)
	if _, err := db.CreateAgentSession("s1", "第一个"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateAgentSession("s2", "第二个"); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"user", "assistant", "tool"} {
		if _, err := db.AppendAgentMessage("s1", role, []byte(`{"role":"`+role+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.AppendAgentMessage("s2", "user", []byte(`{"role":"user"}`)); err != nil {
		t.Fatal(err)
	}
	if got := str(t, db, `SELECT created_by FROM agent_messages WHERE session_id='s1' AND role='user'`); got != "user" {
		t.Fatalf("user message created_by = %q", got)
	}
	if got := str(t, db, `SELECT created_by FROM agent_messages WHERE session_id='s1' AND role='assistant'`); got != "s1" {
		t.Fatalf("assistant message created_by = %q", got)
	}
	ok, err := db.DeleteAgentSession("s1")
	if err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if got, _ := db.AgentSessions(); len(got) != 1 || got[0].ID != "s2" {
		t.Fatalf("sessions: %+v", got)
	}
	if s, _ := db.AgentSession("s1"); s != nil {
		t.Fatal("deleted session is visible")
	}
	if m, _ := db.AgentMessages("s1"); len(m) != 0 {
		t.Fatalf("deleted session's messages are visible: %+v", m)
	}
	if rowCount(t, db, "agent_messages", "session_id='s1'") != 3 || rowCount(t, db, "agent_sessions", "id='s1'") != 1 {
		t.Fatal("rows must stay")
	}
	if n := rowCount(t, db, "agent_messages", `session_id='s1' AND deleted_at = (SELECT deleted_at FROM agent_sessions WHERE id='s1')`); n != 3 {
		t.Fatalf("messages must carry the session's deleted_at, got %d", n)
	}
	if ok, _ := db.DeleteAgentSession("s1"); ok {
		t.Fatal("second delete should report absent")
	}
	if m, _ := db.AgentMessages("s2"); len(m) != 1 {
		t.Fatalf("other session untouched: %+v", m)
	}
	// Renaming or appending to a deleted session changes nothing visible.
	if ok, _ := db.RenameAgentSession("s1", "x"); ok {
		t.Fatal("rename of a deleted session")
	}
}

// ---- migration from a v0.4.1 database ----

// v041Version is the schema version v0.4.1 shipped (migrations[:8]); the soft-delete migration is the next one.
const v041Version = 8

// openV041 builds a database exactly as v0.4.1 left it (user_version 8: every migration before soft delete) and fills it.
func openV041(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opentone.db")
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	for i := 0; i < v041Version; i++ {
		if _, err := raw.Exec(migrations[i]); err != nil {
			t.Fatalf("v%d: %v", i+1, err)
		}
	}
	if _, err := raw.Exec(`PRAGMA user_version = 8`); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO downloads (id, kind, status, stage, progress, created_at, finished_at, data) VALUES ('d1','download','done','done',1,1000,2000,'{"id":"d1"}')`)
	exec(`INSERT INTO playlists (id, name, position, created_at, sort) VALUES ('default','我的歌单',0,0,''),('u1','跑步',1,5000,'name')`)
	exec(`INSERT INTO playlist_songs (playlist_id, song_key, position, song) VALUES
		('default','a:1',0,'{"id":"1","source":"a","name":"s1","addedAt":7000}'),
		('default','a:2',1,'{"id":"2","source":"a","name":"s2"}'),
		('u1','a:3',0,'{"id":"3","source":"a","name":"s3"}')`)
	exec(`INSERT INTO play_history (song_key, song, played_at) VALUES ('a:1','{"id":"1","source":"a"}',9000),('a:1','{"id":"1","source":"a"}',9500)`)
	exec(`INSERT INTO blacklist_keywords (keyword, created_at) VALUES ('live',11),('remix',12)`)
	exec(`INSERT INTO blacklist_songs (song_key, source, id, name, artist, created_at) VALUES ('qq:9','qq','9','n','a',13)`)
	exec(`INSERT INTO filter_rules (id, name, enabled, match_mode, action, conditions, created_at) VALUES ('r1','短','1','all','hide','[]',14)`)
	exec(`INSERT INTO kv (key, value, updated_at) VALUES ('filter_rules_seeded','true',1)`)
	exec(`INSERT INTO song_refs (ref, song, updated_at) VALUES ('s_x','{"id":"1","source":"a"}',1700000000)`)
	exec(`INSERT INTO agent_sessions (id, title, created_at, updated_at) VALUES ('s1','旧对话',100,200)`)
	exec(`INSERT INTO agent_messages (session_id, seq, role, payload, created_at) VALUES ('s1',1,'user','{"role":"user"}',101),('s1',2,'assistant','{"role":"assistant"}',102)`)
	exec(`INSERT INTO source_map_pending (from_key, from_song, created_at) VALUES ('qq:1','{"id":"1","source":"qq"}',21)`)
	exec(`INSERT INTO source_maps (from_key, from_song, to_song, updated_at) VALUES ('qq:2','{"id":"2","source":"qq"}','{"id":"8","source":"kuwo"}',22)`)
	exec(`INSERT INTO source_map_trials (from_key, from_song, to_song, created_at) VALUES ('qq:3','{"id":"3","source":"qq"}','{"id":"7","source":"kuwo"}',23)`)
	exec(`INSERT INTO match_candidates (from_key, candidates, matched_at) VALUES ('qq:3','[]',24)`)
	return path
}

func TestUpgradeFromV041KeepsEveryRowAndAttributesThemToSystem(t *testing.T) {
	path := openV041(t)
	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer db.Close()
	var v int
	if err := db.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version = %d (%v), want %d", v, err, len(migrations))
	}

	lists, err := db.Playlists()
	if err != nil || len(lists) != 2 {
		t.Fatalf("playlists: %+v %v", lists, err)
	}
	if lists[0].ID != "default" || len(lists[0].Songs) != 2 || lists[1].ID != "u1" || len(lists[1].Songs) != 1 || lists[1].Sort != "name" {
		t.Fatalf("playlists content: %+v", lists)
	}
	if lists[0].CreatedBy != "system" || lists[0].UpdatedBy != "system" || lists[0].SongBy[0] != "system" {
		t.Fatalf("attribution: %+v", lists[0])
	}
	if got := str(t, db, `SELECT created_at FROM playlist_songs WHERE song_key='a:1'`); got != "7000" {
		t.Fatalf("song created_at from addedAt: %q", got)
	}
	if got := str(t, db, `SELECT created_at FROM playlist_songs WHERE song_key='a:2'`); got != "0" {
		t.Fatalf("song without addedAt takes the playlist's created_at: %q", got)
	}
	// Per-table: every old row still there, live, attributed to system.
	for _, c := range []struct {
		table string
		want  int
	}{
		{"downloads", 1}, {"playlists", 2}, {"playlist_songs", 3}, {"play_history", 2}, {"blacklist_keywords", 2},
		{"blacklist_songs", 1}, {"filter_rules", 1}, {"song_refs", 1}, {"agent_sessions", 1}, {"agent_messages", 2},
		{"source_map_pending", 1}, {"source_map_trials", 1},
	} {
		if n := rowCount(t, db, c.table, `deleted_at IS NULL AND created_by = 'system' AND updated_by = 'system'`); n != c.want {
			t.Errorf("%s: %d live system rows, want %d", c.table, n, c.want)
		}
	}
	if n := rowCount(t, db, "source_maps", ""); n != 1 {
		t.Errorf("source_maps: %d", n)
	}
	if got, _ := db.Downloads(); len(got) != 1 || got[0].ID != "d1" {
		t.Errorf("downloads: %+v", got)
	}
	if got, _ := db.RecentPlays(10); len(got) != 1 || got[0].Plays != 2 {
		t.Errorf("history: %+v", got)
	}
	assertBlacklist(t, db, []string{"live", "remix"}, []BlacklistSong{{ID: "9", Source: "qq", Name: "n", Artist: "a"}})
	if rules, _ := db.ListFilterRules(); len(rules) != 1 || rules[0].ID != "r1" {
		t.Errorf("rules: %+v", rules)
	}
	if ref, _ := db.GetSongRef("s_x"); ref == nil || ref.UpdatedAt != 1700000000 {
		t.Errorf("song ref: %+v", ref)
	}
	if sess, _ := db.AgentSessions(); len(sess) != 1 || sess[0].Title != "旧对话" {
		t.Errorf("sessions: %+v", sess)
	}
	if msgs, _ := db.AgentMessages("s1"); len(msgs) != 2 || msgs[1].Role != "assistant" {
		t.Errorf("messages: %+v", msgs)
	}
	if p, _ := db.ListSourceMapPending(); len(p) != 1 || p[0].FromKey != "qq:1" {
		t.Errorf("pending: %+v", p)
	}
	if tr, _ := db.GetSourceMapTrial("qq:3"); tr == nil {
		t.Error("trial missing")
	}
	if m, _ := db.GetSourceMap("qq:2"); m == nil {
		t.Error("map missing")
	}
	if c, _ := db.GetMatchCandidates("qq:3"); c == nil {
		t.Error("candidates missing")
	}

	// The upgraded database enforces the new rules: live-only uniqueness, re-add as a new row.
	if _, _, err := db.AddPlaylistSongs("default", []json.RawMessage{song("a", "1")}, -1, "user"); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "playlist_songs", "playlist_id='default' AND song_key='a:1'") != 1 {
		t.Fatal("a live duplicate must not be inserted")
	}
	if err := db.DeletePlaylist("u1", "user"); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "playlist_songs", "playlist_id='u1' AND deleted_at IS NOT NULL") != 1 {
		t.Fatal("cascade after upgrade")
	}
	if ok, _ := db.DeleteAgentSession("s1"); !ok {
		t.Fatal("delete of an upgraded session")
	}
	// Foreign keys stay on and consistent.
	rows, err := db.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check reports a violation after upgrade")
	}
}

func TestUpgradeIsIdempotentAndAFreshDatabaseHasTheSameSchema(t *testing.T) {
	path := openV041(t)
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	again, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer again.Close()
	if n := rowCount(t, again, "playlist_songs", ""); n != 3 {
		t.Fatalf("rows after reopen: %d", n)
	}
	fresh, _ := openTest(t)
	cols := func(db *DB, table string) string {
		rows, err := db.db.Query(fmt.Sprintf(`SELECT name FROM pragma_table_info('%s') ORDER BY name`, table))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			out = append(out, n)
		}
		return strings.Join(out, ",")
	}
	for _, table := range []string{"downloads", "playlists", "playlist_songs", "play_history", "blacklist_keywords", "blacklist_songs",
		"filter_rules", "song_refs", "agent_sessions", "agent_messages", "source_map_pending", "source_map_trials", "plugins", "local_tracks"} {
		if a, b := cols(fresh, table), cols(again, table); a != b {
			t.Errorf("%s columns differ between fresh and upgraded:\n%s\n%s", table, a, b)
		}
		for _, c := range []string{"created_by", "updated_by", "deleted_at", "deleted_by"} {
			if !strings.Contains(cols(fresh, table), c) {
				t.Errorf("%s has no %s", table, c)
			}
		}
	}
}

// ---- guard ----

// physicalDeleteAllowed are the only tables the sidecar may DELETE FROM. source_maps is the
// mapping table (the one business table with real deletes, by the user's decision); kv holds
// internal flags (the one-off blacklist import marker).
var physicalDeleteAllowed = map[string]bool{"source_maps": true, "kv": true}

// removeAllowed lists every os.Remove / os.RemoveAll in non-test code (file => reason). A new one
// fails the test until it is read and added here with a reason: user data is never removed from
// disk by accident. Database rows are not deleted at all (see TestNoPhysicalDeletes).
var removeAllowed = map[string]string{
	"internal/stream/cache.go":          "audio stream cache under the cache directory: expired and over-limit cache files",
	"internal/agent/config.go":          "temp file of the atomic agent.toml write (defer cleanup of the leftover tmp)",
	"internal/clientsetup/workbuddy.go": "temp file of the atomic mcp.json write and a half-written backup",
	"internal/transcode/ffmpeg.go":      "temporary tagged copy made while embedding metadata",
	"internal/download/queue.go":        "temp/partial files of a download in progress, failed downloads' leftovers, and the files of a download the user removed with 「同时删除文件」",
	"internal/download/export.go":       "temporary cover file and the half-written output of a failed export",
	"internal/download/move.go":         "source file after a successful cross-device move, partial destination on failure",
	"internal/api/media.go":             "temporary files of cover / audio processing",
	"internal/api/local.go":             "the half-written m4a of a local file being transcoded for playback (stream cache)",
	"internal/api/mcp_runtime.go":       "the mcp-runtime.json credential file when MCP is switched off (and its temp file)",
	"internal/plugin/manager.go":        "the JS file of a 音源插件 the user uninstalled (its row is soft-deleted), and the temp file of a failed install",
}

func goFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	err := filepathWalk(filepath.Join(root, "internal"), func(path string) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = string(b)
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func filepathWalk(dir string, fn func(path string)) error {
	return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			fn(path)
		}
		return nil
	})
}

func TestNoPhysicalDeletes(t *testing.T) {
	for file, src := range goFiles(t) {
		for _, line := range strings.Split(src, "\n") {
			up := strings.ToUpper(line)
			at := strings.Index(up, "DELETE FROM")
			if at < 0 || strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			rest := strings.Fields(line[at+len("DELETE FROM"):])
			table := ""
			if len(rest) > 0 {
				table = strings.Trim(rest[0], "`\"'")
			}
			if !physicalDeleteAllowed[table] {
				t.Errorf("%s: %q — business data is soft-deleted (UPDATE … SET deleted_at); only %v may be deleted physically",
					file, strings.TrimSpace(line), physicalDeleteAllowed)
			}
		}
	}
}

func TestOnlyKnownPlacesRemoveFiles(t *testing.T) {
	seen := map[string]bool{}
	for file, src := range goFiles(t) {
		if !strings.Contains(src, "os.Remove(") && !strings.Contains(src, "os.RemoveAll(") {
			continue
		}
		seen[file] = true
		if _, ok := removeAllowed[file]; !ok {
			t.Errorf("%s calls os.Remove/RemoveAll: read it, then add it to removeAllowed with the reason (user data must not be removed by accident)", file)
		}
	}
	for file := range removeAllowed {
		if !seen[file] {
			t.Errorf("removeAllowed lists %s but it no longer removes files: drop the entry", file)
		}
	}
}
