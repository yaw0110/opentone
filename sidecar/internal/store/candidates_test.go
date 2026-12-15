package store

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMatchCandidatesRoundTripAndFreshQuery(t *testing.T) {
	db, _ := openTest(t)
	from := song("qq", "1")
	if _, err := db.UpsertSourceMapPending([]json.RawMessage{from}); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetMatchCandidates("qq:1")
	if err != nil || got != nil {
		t.Fatalf("missing: %+v %v", got, err)
	}
	stale, err := db.PendingMissingFresh(1_000)
	if err != nil || len(stale) != 1 || stale[0].FromKey != "qq:1" {
		t.Fatalf("no row should be stale: %+v %v", stale, err)
	}

	raw := json.RawMessage(`[{"song":{"id":"k"},"score":10}]`)
	if err := db.PutMatchCandidates("qq:1", raw, 1_000); err != nil {
		t.Fatal(err)
	}
	got, err = db.GetMatchCandidates("qq:1")
	if err != nil || got == nil || got.MatchedAt != 1_000 || string(got.Candidates) != string(raw) {
		t.Fatalf("got %+v %v", got, err)
	}
	// matched_at == cutoff is not fresh (age >= window).
	stale, err = db.PendingMissingFresh(1_000)
	if err != nil || len(stale) != 1 {
		t.Fatalf("boundary should be stale: %+v %v", stale, err)
	}
	stale, err = db.PendingMissingFresh(999)
	if err != nil || len(stale) != 0 {
		t.Fatalf("newer than cutoff should be fresh: %+v %v", stale, err)
	}

	if err := db.PutMatchCandidates("qq:1", []byte(`[{"score":2}]`), 2_000); err != nil {
		t.Fatal(err)
	}
	got, err = db.GetMatchCandidates("qq:1")
	if err != nil || got.MatchedAt != 2_000 || string(got.Candidates) != `[{"score":2}]` {
		t.Fatalf("overwrite: %+v %v", got, err)
	}
}

func TestUpsertSourceMapClearsTrialAndPending(t *testing.T) {
	db, _ := openTest(t)
	from := json.RawMessage(`{"id":"1","source":"qq","name":"Sunny","artist":"Jay"}`)
	to := json.RawMessage(`{"id":"9","source":"kuwo","name":"Sunny Day","artist":"Jay"}`)
	if _, err := db.UpsertSourceMapPending([]json.RawMessage{from}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertSourceMapTrial(from, to, 1_700_000_000); err != nil {
		t.Fatal(err)
	}
	tr, err := db.GetSourceMapTrial("qq:1")
	if err != nil || tr == nil || tr.CreatedAt != 1_700_000_000 || string(tr.ToSong) != string(to) {
		t.Fatalf("trial %+v %v", tr, err)
	}
	if err := db.UpsertSourceMap(from, to, "user"); err != nil {
		t.Fatal(err)
	}
	tr, err = db.GetSourceMapTrial("qq:1")
	if err != nil || tr != nil {
		t.Fatalf("trial should be gone: %+v %v", tr, err)
	}
	pending, err := db.ListSourceMapPending()
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	m, err := db.GetSourceMap("qq:1")
	if err != nil || m == nil || string(m.ToSong) != string(to) {
		t.Fatalf("map %+v %v", m, err)
	}
}

func TestDeleteTrialReturnsRow(t *testing.T) {
	db, _ := openTest(t)
	from := song("qq", "1")
	to := song("kuwo", "9")
	if err := db.UpsertSourceMapTrial(from, to, 10); err != nil {
		t.Fatal(err)
	}
	tr, err := db.DeleteSourceMapTrial("qq:1", "user")
	if err != nil || tr == nil || tr.FromKey != "qq:1" {
		t.Fatalf("%+v %v", tr, err)
	}
	tr, err = db.DeleteSourceMapTrial("qq:1", "user")
	if err != nil || tr != nil {
		t.Fatalf("second delete %+v %v", tr, err)
	}
}

func TestSearchSourceMapsQueryAndRecent(t *testing.T) {
	db, _ := openTest(t)
	mappedFrom := json.RawMessage(`{"id":"a","source":"qq","name":"Sunny","artist":"Jay"}`)
	mappedTo := json.RawMessage(`{"id":"9","source":"kuwo","name":"Sunny Day","artist":"Other"}`)
	pending := json.RawMessage(`{"id":"b","source":"qq","name":"Rice","artist":"Jay"}`)
	trialFrom := json.RawMessage(`{"id":"c","source":"qq","name":"Night","artist":"Jay"}`)
	trialTo := json.RawMessage(`{"id":"3","source":"netease","name":"Night Live","artist":"Jay"}`)
	if err := db.UpsertSourceMap(mappedFrom, mappedTo, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertSourceMapPending([]json.RawMessage{pending}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertSourceMapTrial(trialFrom, trialTo, 20); err != nil {
		t.Fatal(err)
	}

	all, err := db.SearchSourceMaps("", false, 50)
	if err != nil || len(all) != 3 {
		t.Fatalf("all %+v %v", all, err)
	}
	if all[0].FromKey != "qq:a" || all[0].State != "mapped" || all[1].State != "pending" || all[2].State != "trial" {
		t.Fatalf("order/state %+v", all)
	}

	byName, err := db.SearchSourceMaps("RICE", false, 50)
	if err != nil || len(byName) != 1 || byName[0].FromKey != "qq:b" {
		t.Fatalf("name %+v %v", byName, err)
	}
	byTarget, err := db.SearchSourceMaps("sunny day", false, 50)
	if err != nil || len(byTarget) != 1 || byTarget[0].State != "mapped" {
		t.Fatalf("target %+v %v", byTarget, err)
	}
	byArtist, err := db.SearchSourceMaps("jay", false, 1)
	if err != nil || len(byArtist) != 1 {
		t.Fatalf("limit %+v %v", byArtist, err)
	}
	none, err := db.SearchSourceMaps("zzz", false, 50)
	if err != nil || len(none) != 0 {
		t.Fatalf("none %+v %v", none, err)
	}

	t0 := time.UnixMilli(1_700_000_000_000)
	if err := db.AddPlay(mappedTo, t0); err != nil {
		t.Fatal(err)
	}
	if err := db.AddPlay(pending, t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := db.AddPlay(json.RawMessage(`{"id":"x","source":"qq","name":"Other"}`), t0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	recent, err := db.SearchSourceMaps("", true, 50)
	if err != nil || len(recent) != 2 {
		t.Fatalf("recent %+v %v", recent, err)
	}
	if recent[0].FromKey != "qq:b" || recent[0].LastPlayedAt != t0.Add(time.Second).UnixMilli() {
		t.Fatalf("newest %+v", recent[0])
	}
	if recent[1].FromKey != "qq:a" || recent[1].LastPlayedAt != t0.UnixMilli() {
		t.Fatalf("older via target key %+v", recent[1])
	}
	for _, h := range recent {
		if h.FromKey == "qq:c" {
			t.Fatal("unplayed trial in recent")
		}
	}
}
