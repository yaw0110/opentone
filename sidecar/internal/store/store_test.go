package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTest(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opentone.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func song(source, id string) json.RawMessage {
	return json.RawMessage(`{"id":"` + id + `","source":"` + source + `","name":"s` + id + `"}`)
}

func TestReopenKeepsDataAndSchema(t *testing.T) {
	db, path := openTest(t)
	if err := db.SetState("player", json.RawMessage(`{"volume":0.5}`)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	v, err := again.GetState("player")
	if err != nil || string(v) != `{"volume":0.5}` {
		t.Fatalf("state after reopen: %s %v", v, err)
	}
	if v, _ := again.GetState("missing"); v != nil {
		t.Fatalf("missing key: want nil, got %s", v)
	}
}

func TestDownloadsUpsertKeepsOrderAndNotified(t *testing.T) {
	db, _ := openTest(t)
	t0 := time.UnixMilli(1_700_000_000_000)
	row := DownloadRow{ID: "a", Kind: "download", Status: "running", Stage: "downloading", Progress: 0.4, CreatedAt: t0, Data: []byte(`{"id":"a"}`)}
	later := DownloadRow{ID: "b", Kind: "download", Status: "queued", Stage: "queued", CreatedAt: t0.Add(time.Second), Data: []byte(`{"id":"b"}`)}
	if err := db.SaveDownloads([]DownloadRow{later, row}); err != nil {
		t.Fatal(err)
	}
	fin := t0.Add(time.Minute)
	row.Status, row.Stage, row.Progress, row.Notified, row.FinishedAt = "done", "done", 1, "done", &fin
	if err := db.SaveDownloads([]DownloadRow{row}); err != nil {
		t.Fatal(err)
	}
	got, err := db.Downloads()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("order by created_at: %+v", got)
	}
	if got[0].Status != "done" || got[0].Notified != "done" || got[0].Progress != 1 || !got[0].FinishedAt.Equal(fin) {
		t.Fatalf("updated row: %+v", got[0])
	}
	if err := db.DeleteDownload("a", "user"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Downloads(); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("after delete: %+v", got)
	}
}

func TestPlaylistsRoundTrip(t *testing.T) {
	db, _ := openTest(t)
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "default", Name: "我的歌单", Index: -1,
		Songs: []json.RawMessage{song("kugou", "2"), song("netease", "1"), song("kugou", "2")}}, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "u1", Name: "跑步", CreatedAt: 42, Index: -1}, "user"); err != nil {
		t.Fatal(err)
	}
	out, err := db.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Name != "我的歌单" || out[1].Name != "跑步" || out[1].CreatedAt != 42 {
		t.Fatalf("playlists: %+v", out)
	}
	if len(out[0].Songs) != 2 || string(out[0].Songs[0]) != string(song("kugou", "2")) {
		t.Fatalf("songs keep order, duplicates dropped: %s", out[0].Songs)
	}
	if err := db.DeletePlaylist("default", "user"); err != nil {
		t.Fatal(err)
	}
	if out, _ := db.Playlists(); len(out) != 1 || out[0].ID != "u1" {
		t.Fatalf("after delete: %+v", out)
	}
	if _, err := db.CreatePlaylist(NewPlaylist{ID: "x", Name: "x", Index: -1,
		Songs: []json.RawMessage{json.RawMessage(`{"name":"no id"}`)}}, "user"); err == nil {
		t.Fatal("song without id/source must be rejected")
	}
	if out, _ := db.Playlists(); len(out) != 1 {
		t.Fatalf("a rejected create leaves nothing behind: %+v", out)
	}
}

func TestRecentPlaysGroupsBySong(t *testing.T) {
	db, _ := openTest(t)
	t0 := time.UnixMilli(1_700_000_000_000)
	plays := []struct {
		s  json.RawMessage
		at time.Duration
	}{{song("netease", "1"), 0}, {song("kugou", "2"), time.Second}, {song("netease", "1"), 2 * time.Second}}
	for _, p := range plays {
		if err := db.AddPlay(p.s, t0.Add(p.at)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.RecentPlays(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || string(got[0].Song) != string(song("netease", "1")) || got[0].Plays != 2 || got[1].Plays != 1 {
		t.Fatalf("recent: %+v", got)
	}
	if got[0].PlayedAt != t0.Add(2*time.Second).UnixMilli() {
		t.Fatalf("last played: %d", got[0].PlayedAt)
	}
	if err := db.ClearHistory("user"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.RecentPlays(10); len(got) != 0 {
		t.Fatalf("after clear: %+v", got)
	}
}

func TestSourceMapPendingAndConfirm(t *testing.T) {
	db, _ := openTest(t)
	from := song("qq", "1")
	to := song("kuwo", "9")
	n, err := db.UpsertSourceMapPending([]json.RawMessage{from, from})
	if err != nil || n != 1 {
		t.Fatalf("pending add: n=%d err=%v", n, err)
	}
	pending, err := db.ListSourceMapPending()
	if err != nil || len(pending) != 1 || pending[0].FromKey != "qq:1" {
		t.Fatalf("pending list: %+v %v", pending, err)
	}
	if err := db.UpsertSourceMap(from, to, "user"); err != nil {
		t.Fatal(err)
	}
	if pending, _ := db.ListSourceMapPending(); len(pending) != 0 {
		t.Fatalf("pending should clear on confirm: %+v", pending)
	}
	got, err := db.GetSourceMap("qq:1")
	if err != nil || got == nil || string(got.ToSong) != string(to) {
		t.Fatalf("map: %+v %v", got, err)
	}
	// Already mapped songs are not re-queued as pending.
	n, err = db.UpsertSourceMapPending([]json.RawMessage{from})
	if err != nil || n != 0 {
		t.Fatalf("skip mapped: n=%d err=%v", n, err)
	}
	if err := db.DeleteSourceMap("qq:1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetSourceMap("qq:1"); got != nil {
		t.Fatalf("deleted map still there: %+v", got)
	}
}

func TestHistoryIsCapped(t *testing.T) {
	db, _ := openTest(t)
	defer func(n int) { historyCap = n }(historyCap)
	historyCap = 50
	for i := 0; i < historyCap+20; i++ {
		if err := db.AddPlay(song("netease", "1"), time.UnixMilli(int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM play_history WHERE deleted_at IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != historyCap {
		t.Fatalf("want %d live rows, got %d", historyCap, n)
	}
	// The overflow is soft-deleted by the system, not dropped.
	var gone int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM play_history WHERE deleted_at IS NOT NULL AND deleted_by = 'system'`).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	if gone != 20 {
		t.Fatalf("want 20 soft-deleted rows, got %d", gone)
	}
}

func assertBlacklist(t *testing.T, db *DB, keywords []string, songs []BlacklistSong) {
	t.Helper()
	bl, err := db.Blacklist()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(bl.Keywords, "\n") != strings.Join(keywords, "\n") {
		t.Fatalf("keywords: %#v", bl.Keywords)
	}
	if len(bl.Songs) != len(songs) {
		t.Fatalf("songs: %+v", bl.Songs)
	}
	for i := range songs {
		if bl.Songs[i] != songs[i] {
			t.Fatalf("song %d: %+v", i, bl.Songs[i])
		}
	}
}

func TestBlacklistAddDeleteAndNormalize(t *testing.T) {
	db, _ := openTest(t)
	bl, err := db.Blacklist()
	if err != nil || bl.Keywords == nil || bl.Songs == nil || len(bl.Keywords)+len(bl.Songs) != 0 {
		t.Fatalf("empty: %+v %v", bl, err)
	}
	if err := db.AddBlacklistKeyword("   "); err != ErrEmptyKeyword {
		t.Fatalf("empty keyword: %v", err)
	}
	if err := db.AddBlacklistKeyword("  DJ "); err != nil {
		t.Fatal(err)
	}
	var created int64
	if err := db.db.QueryRow(`SELECT created_at FROM blacklist_keywords WHERE keyword = 'dj'`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistKeyword("dj"); err != nil {
		t.Fatal(err)
	}
	var again int64
	if err := db.db.QueryRow(`SELECT created_at FROM blacklist_keywords WHERE keyword = 'dj'`).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != created {
		t.Fatalf("duplicate rewrote created_at: %d -> %d", created, again)
	}
	// "aaa" sorts before "dj"; list order is insertion order.
	if err := db.AddBlacklistKeyword("aaa"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistSong(BlacklistSong{}); err != ErrNeedSong {
		t.Fatalf("song: %v", err)
	}
	if err := db.AddBlacklistSong(BlacklistSong{ID: "2", Source: "qq", Name: "七里香", Artist: "周杰伦"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistSong(BlacklistSong{ID: " 1 ", Source: " kuwo ", Name: "晴天", Artist: "周杰伦"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistSong(BlacklistSong{ID: "1", Source: "kuwo", Name: "别的"}); err != nil {
		t.Fatal(err)
	}
	assertBlacklist(t, db, []string{"dj", "aaa"}, []BlacklistSong{
		{ID: "2", Source: "qq", Name: "七里香", Artist: "周杰伦"},
		{ID: "1", Source: "kuwo", Name: "晴天", Artist: "周杰伦"},
	})
	if err := db.DeleteBlacklistKeyword(" DJ "); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBlacklistKeyword("没有"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBlacklistSong(""); err != ErrNeedKey {
		t.Fatalf("key: %v", err)
	}
	if err := db.DeleteBlacklistSong("  kuwo:1  "); err != nil {
		t.Fatal(err)
	}
	assertBlacklist(t, db, []string{"aaa"}, []BlacklistSong{
		{ID: "2", Source: "qq", Name: "七里香", Artist: "周杰伦"},
	})
}

func TestBlacklistStateImportedOnOpen(t *testing.T) {
	db, path := openTest(t)
	var v int
	if err := db.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version %d %v", v, err)
	}
	if err := db.SetState("blacklist", json.RawMessage(`{`)); err != nil {
		t.Fatal(err)
	}
	// A damaged blob must not stop the app from starting: skipped, key kept for inspection.
	if err := db.importBlacklistState(); err != nil {
		t.Fatalf("broken json should be skipped, got %v", err)
	}
	if raw, err := db.GetState("blacklist"); err != nil || string(raw) != `{` {
		t.Fatalf("key after bad json: %s %v", raw, err)
	}
	if err := db.AddBlacklistKeyword("dj"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBlacklistSong(BlacklistSong{ID: "1", Source: "kuwo", Name: "晴天", Artist: "周杰伦"}); err != nil {
		t.Fatal(err)
	}
	var created int64
	if err := db.db.QueryRow(`SELECT created_at FROM blacklist_keywords WHERE keyword = 'dj'`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"keywords":["  DJ ","dj"," ","翻唱"],"songs":[{"id":"1","source":"kuwo","name":"重复","artist":"x"},{"id":"","source":"qq"},{"id":"2","source":"qq","name":"七里香","artist":"周杰伦"}]}`)
	if err := db.SetState("blacklist", payload); err != nil {
		t.Fatal(err)
	}
	if err := db.importBlacklistState(); err != nil {
		t.Fatal(err)
	}
	if err := db.importBlacklistState(); err != nil {
		t.Fatal(err)
	}
	wantSongs := []BlacklistSong{
		{ID: "1", Source: "kuwo", Name: "晴天", Artist: "周杰伦"},
		{ID: "2", Source: "qq", Name: "七里香", Artist: "周杰伦"},
	}
	assertBlacklist(t, db, []string{"dj", "翻唱"}, wantSongs)
	var again int64
	if err := db.db.QueryRow(`SELECT created_at FROM blacklist_keywords WHERE keyword = 'dj'`).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != created {
		t.Fatalf("import rewrote created_at %d -> %d", created, again)
	}
	if raw, _ := db.GetState("blacklist"); raw != nil {
		t.Fatalf("state key remains: %s", raw)
	}
	if err := db.SetState("blacklist", payload); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	assertBlacklist(t, reopened, []string{"dj", "翻唱"}, wantSongs)
	if raw, err := reopened.GetState("blacklist"); err != nil || raw != nil {
		t.Fatalf("key after reopen: %s %v", raw, err)
	}
}

func TestFilterRulesSeedOnce(t *testing.T) {
	db, path := openTest(t)
	got, err := db.ListFilterRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "preset-short" || !got[0].Enabled || got[0].Action != "demote" || got[0].Name != "时长少于 60 秒的片段" {
		t.Fatalf("seed %+v", got)
	}
	if !strings.Contains(string(got[0].Conditions), "\"lt\"") || !strings.Contains(string(got[0].Conditions), "60") {
		t.Fatalf("conditions %s", got[0].Conditions)
	}
	got[0].Enabled = false
	if err := db.UpdateFilterRule(got[0]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	reloaded, err := again.ListFilterRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded) != 1 || reloaded[0].Enabled {
		t.Fatalf("reopen should keep the disabled preset, not reseed: %+v", reloaded)
	}
	if err := again.DeleteFilterRule("preset-short"); err != nil {
		t.Fatal(err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { third.Close() })
	after, err := third.ListFilterRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("deleted preset came back: %+v", after)
	}
	if err := third.DeleteFilterRule("missing"); err != ErrRuleMissing {
		t.Fatalf("missing delete: %v", err)
	}
	row := FilterRule{
		ID: "custom", Name: "不要 DJ", Enabled: true, Match: "any", Action: "hide",
		Conditions: json.RawMessage(`[{"field":"title","op":"contains","value":"DJ"}]`),
	}
	if err := third.InsertFilterRule(row); err != nil {
		t.Fatal(err)
	}
	listed, err := third.ListFilterRules()
	if err != nil || len(listed) != 1 || listed[0].ID != "custom" || !listed[0].Enabled {
		t.Fatalf("insert %+v %v", listed, err)
	}
}
