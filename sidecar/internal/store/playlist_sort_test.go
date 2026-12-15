package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func songMeta(id, name, artist string, added int64, dur float64) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"id": id, "source": "netease", "name": name, "artist": artist, "addedAt": added, "duration": dur,
	})
	return b
}

func TestSortSongsAddedAndName(t *testing.T) {
	list := []json.RawMessage{
		songMeta("1", "乙", "x", 100, 0),
		songMeta("2", "甲", "x", 300, 0),
		songMeta("3", "丙", "x", 0, 0),
	}
	got := SortSongs(list, "added")
	if len(got) != 3 || string(got[0]) != string(list[1]) || string(got[2]) != string(list[2]) {
		t.Fatalf("added sort: %v", got)
	}
	got = SortSongs(list, "name") // 拼音：丙 bing < 甲 jia < 乙 yi（与前端 localeCompare("zh") 一致）
	if string(got[0]) != string(list[2]) || string(got[1]) != string(list[1]) || string(got[2]) != string(list[0]) {
		t.Fatalf("name sort: %v", got)
	}
}

func TestPlaylistSortColumnMigration(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/opentone.db"
	// Schema before the sort column migration (later migrations are applied by Open).
	prev := -1
	for i, m := range migrations {
		if strings.Contains(m, "ADD COLUMN sort") {
			prev = i
		}
	}
	if prev < 0 {
		t.Fatal("sort column migration not found")
	}
	db, err := sqlOpenBare(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < prev; i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, prev)); err != nil {
		t.Fatal(err)
	}
	in := []Playlist{
		{ID: "u1", Name: "跑步", CreatedAt: 42, Songs: []json.RawMessage{song("kugou", "1"), song("netease", "2")}},
	}
	if err := replacePlaylistsLegacy(db, in); err != nil {
		t.Fatal(err)
	}
	db.Close()

	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	out, err := opened.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Sort != "" || len(out[0].Songs) != 2 {
		t.Fatalf("after migrate: %+v", out)
	}
	if string(out[0].Songs[0]) != string(song("kugou", "1")) {
		t.Fatalf("song order kept: %s", out[0].Songs[0])
	}
}

func sqlOpenBare(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
}

func replacePlaylistsLegacy(db *sql.DB, list []Playlist) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM playlists`); err != nil {
		return err
	}
	for i, p := range list {
		if _, err := tx.Exec(`INSERT INTO playlists (id, name, position, created_at) VALUES (?, ?, ?, ?)`,
			p.ID, p.Name, i, p.CreatedAt); err != nil {
			return err
		}
		for j, song := range p.Songs {
			key, err := songKey(song)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO playlist_songs (playlist_id, song_key, position, song) VALUES (?, ?, ?, ?)`,
				p.ID, key, j, string(song)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
