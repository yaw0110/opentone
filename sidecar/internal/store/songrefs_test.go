package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestSongRefsPersistAndPrune(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opentone.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := []SongRefRow{
		{Ref: "s_old", Song: json.RawMessage(`{"id":"1"}`), UpdatedAt: 100},
		{Ref: "s_mid", Song: json.RawMessage(`{"id":"2"}`), UpdatedAt: 200},
		{Ref: "s_new", Song: json.RawMessage(`{"id":"3"}`), UpdatedAt: 300},
		{Ref: "s_top", Song: json.RawMessage(`{"id":"4"}`), UpdatedAt: 400},
	}
	if err := db.PutSongRefs(rows); err != nil {
		t.Fatal(err)
	}
	// Upsert refreshes song and time.
	if err := db.PutSongRefs([]SongRefRow{{Ref: "s_old", Song: json.RawMessage(`{"id":"1","name":"x"}`), UpdatedAt: 500}}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.GetSongRef("s_old")
	if err != nil || got == nil || got.UpdatedAt != 500 || string(got.Song) != `{"id":"1","name":"x"}` {
		t.Fatalf("reopen %+v %v", got, err)
	}
	if miss, err := db.GetSongRef("s_none"); err != nil || miss != nil {
		t.Fatalf("miss %+v %v", miss, err)
	}
	// Age: drop anything before 250 → s_mid goes.
	n, err := db.PruneSongRefs(250, 0)
	if err != nil || n != 1 {
		t.Fatalf("age prune %d %v", n, err)
	}
	// Count: keep the 2 freshest (s_old@500, s_top@400) → s_new goes.
	n, err = db.PruneSongRefs(0, 2)
	if err != nil || n != 1 {
		t.Fatalf("count prune %d %v", n, err)
	}
	if c, _ := db.SongRefCount(); c != 2 {
		t.Fatalf("count %d", c)
	}
	for _, ref := range []string{"s_old", "s_top"} {
		if r, _ := db.GetSongRef(ref); r == nil {
			t.Fatalf("%s pruned", ref)
		}
	}
}
