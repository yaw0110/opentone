package api_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	_ "modernc.org/sqlite"
	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func songHit(id, source string, duration int) model.Song {
	return model.Song{ID: id, Name: "晴天", Artist: "周杰伦", Source: source, Duration: duration}
}

func searchSongs(songs ...model.Song) func(string, int, int) ([]model.Song, bool, error) {
	return func(string, int, int) ([]model.Song, bool, error) { return songs, false, nil }
}

func fake(id, name string, songs ...model.Song) *provider.Fake {
	return &provider.Fake{IDVal: id, NameVal: name, SearchFn: searchSongs(songs...)}
}

type subBody struct {
	Kind string `json:"kind"`
	Song *struct {
		ID       string `json:"id"`
		Source   string `json:"source"`
		Playable bool   `json:"playable"`
	} `json:"song"`
	Candidates []struct {
		Song struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		} `json:"song"`
		Score int `json:"score"`
	} `json:"candidates"`
}

func decodeSub(t *testing.T, raw []byte) subBody {
	t.Helper()
	var got subBody
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode: %v body=%s", err, raw)
	}
	return got
}

func substitute(t *testing.T, h http.Handler, token string, song map[string]any) subBody {
	t.Helper()
	rr := doReq(t, h, "POST", "/api/substitute", token, map[string]any{"song": song})
	if rr.Code != 200 {
		t.Fatalf("substitute %d %s", rr.Code, rr.Body.String())
	}
	return decodeSub(t, rr.Body.Bytes())
}

func qing(id, source string) map[string]any {
	return map[string]any{"id": id, "name": "晴天", "artist": "周杰伦", "source": source, "duration": 200}
}

func pendingOf(t *testing.T, h http.Handler, token string) []map[string]any {
	t.Helper()
	rr := doReq(t, h, "GET", "/api/source-maps", token, nil)
	if rr.Code != 200 {
		t.Fatalf("source-maps %d %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Pending
}

func TestSubstituteMapped(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("qq", "QQ"), fake("kuwo", "酷我", songHit("k1", "kuwo", 200))))
	h := srv.Handler()
	from := qing("1", "qq")
	to := map[string]any{"id": "k1", "name": "晴天", "artist": "周杰伦", "source": "kuwo", "playable": true}
	if rr := doReq(t, h, "PUT", "/api/source-maps", token, map[string]any{"from": from, "to": to}); rr.Code != 204 {
		t.Fatalf("put map %d %s", rr.Code, rr.Body.String())
	}
	got := substitute(t, h, token, from)
	if got.Kind != "mapped" || got.Song == nil || got.Song.ID != "k1" || got.Song.Source != "kuwo" {
		t.Fatalf("mapped: %+v", got)
	}
	if p := pendingOf(t, h, token); len(p) != 0 {
		t.Fatalf("mapped song should not be pending: %+v", p)
	}
}

func TestSubstituteHighScoreRegistersPending(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", songHit("k1", "kuwo", 200)),
	))
	h := srv.Handler()
	got := substitute(t, h, token, qing("1", "qq"))
	if got.Kind != "substitute" || got.Song == nil || got.Song.ID != "k1" || got.Song.Source != "kuwo" {
		t.Fatalf("substitute: %+v", got)
	}
	if len(got.Candidates) != 1 || got.Candidates[0].Song.ID != "k1" || got.Candidates[0].Score < 150 {
		t.Fatalf("candidates: %+v", got.Candidates)
	}
	p := pendingOf(t, h, token)
	if len(p) != 1 || p[0]["fromKey"] != "qq:1" {
		t.Fatalf("pending: %+v", p)
	}
	from, _ := p[0]["fromSong"].(map[string]any)
	if from["playable"] != false {
		t.Fatalf("pending song should be marked unplayable: %+v", from)
	}
}

func TestSubstituteLowScoreIsNoneButPending(t *testing.T) {
	low := model.Song{ID: "k1", Name: "晴天", Artist: "别人", Source: "kuwo"}
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", low),
	))
	h := srv.Handler()
	got := substitute(t, h, token, qing("1", "qq"))
	if got.Kind != "none" || got.Song != nil {
		t.Fatalf("none: %+v", got)
	}
	if len(got.Candidates) != 1 || got.Candidates[0].Score >= 150 {
		t.Fatalf("low score should still be listed: %+v", got.Candidates)
	}
	if p := pendingOf(t, h, token); len(p) != 1 || p[0]["fromKey"] != "qq:1" {
		t.Fatalf("pending: %+v", p)
	}
}

func TestSubstituteSkipsBlacklisted(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", songHit("k1", "kuwo", 200)),
		fake("kugou", "酷狗", songHit("g1", "kugou", 200)),
	))
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms":     []string{"kuwo", "kugou"},
		"platformOrder": []string{"kuwo", "kugou"},
	})
	if rr := doReq(t, h, "POST", "/api/blacklist/songs", token, map[string]any{
		"song": map[string]string{"id": "k1", "source": "kuwo", "name": "晴天", "artist": "周杰伦"},
	}); rr.Code != 200 {
		t.Fatalf("blacklist song %d %s", rr.Code, rr.Body.String())
	}
	got := substitute(t, h, token, qing("1", "qq"))
	if got.Kind != "substitute" || got.Song == nil || got.Song.Source != "kugou" || got.Song.ID != "g1" {
		t.Fatalf("should skip blacklisted kuwo: %+v", got)
	}
	for _, c := range got.Candidates {
		if c.Song.Source == "kuwo" {
			t.Fatalf("blacklisted candidate returned: %+v", got.Candidates)
		}
	}
}

func TestSubstituteSkipsUnplayable(t *testing.T) {
	locked := songHit("locked", "kuwo", 200)
	locked.Extra = map[string]string{"playable": "false"}
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", locked, songHit("ok", "kuwo", 200)),
	))
	got := substitute(t, srv.Handler(), token, qing("1", "qq"))
	if got.Kind != "substitute" || got.Song == nil || got.Song.ID != "ok" {
		t.Fatalf("unplayable should be skipped: %+v", got)
	}
	for _, c := range got.Candidates {
		if c.Song.ID == "locked" {
			t.Fatalf("unplayable candidate returned: %+v", got.Candidates)
		}
	}
}

// Same ordering result as the old frontend fixture: kuwo (higher score first), then netease, then kugou.
func TestMatchOrderMatchesFrontendPriority(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kugou", "酷狗", songHit("1", "kugou", 200)),
		fake("kuwo", "酷我", songHit("2", "kuwo", 210), songHit("4", "kuwo", 200)),
		fake("netease", "网易云", songHit("3", "netease", 200)),
	))
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms":     []string{"kuwo", "netease", "kugou"},
		"platformOrder": []string{"kuwo", "netease", "kugou"},
	})
	from := qing("q", "qq")
	rr := doReq(t, h, "POST", "/api/match", token, map[string]any{"song": from, "exclude": []string{"qq"}})
	if rr.Code != 200 {
		t.Fatalf("match %d %s", rr.Code, rr.Body.String())
	}
	got := decodeSub(t, rr.Body.Bytes())
	var ids []string
	for _, c := range got.Candidates {
		ids = append(ids, c.Song.ID)
	}
	want := []string{"4", "2", "3", "1"}
	if len(ids) != len(want) {
		t.Fatalf("ids %v scores %+v", ids, got.Candidates)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids %v, want %v (scores %+v)", ids, want, got.Candidates)
		}
	}
	sub := substitute(t, h, token, from)
	if sub.Kind != "substitute" || sub.Song == nil || sub.Song.ID != "4" {
		t.Fatalf("auto pick should be the first priority hit: %+v", sub)
	}
	if len(sub.Candidates) != len(want) {
		t.Fatalf("substitute candidates: %+v", sub.Candidates)
	}
	for i := range want {
		if sub.Candidates[i].Song.ID != want[i] {
			t.Fatalf("substitute order %+v", sub.Candidates)
		}
	}
}

// D-17: 「十年 (3D环绕版)」 is the only other-platform hit, and it must not be auto-played.
func TestSubstituteDoesNotAutoPickSurround(t *testing.T) {
	surround := model.Song{ID: "s", Name: "十年 (3D环绕版)", Artist: "陈奕迅", Source: "kugou", Duration: 205}
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kugou", "酷狗", surround),
	))
	from := map[string]any{"id": "1", "name": "十年", "artist": "陈奕迅", "source": "qq", "duration": 205}
	got := substitute(t, srv.Handler(), token, from)
	if got.Kind != "none" || got.Song != nil {
		t.Fatalf("3D环绕 must not be auto-selected: %+v", got)
	}
	if len(got.Candidates) != 1 || got.Candidates[0].Song.ID != "s" || got.Candidates[0].Score >= 150 {
		t.Fatalf("still listed under the bar: %+v", got.Candidates)
	}
}

// D-18: pending rows carry the filtered best candidate already stored in match_candidates.
func TestPendingRowCarriesBest(t *testing.T) {
	plain := model.Song{ID: "p", Name: "十年", Artist: "陈奕迅", Source: "kuwo", Duration: 205}
	surround := model.Song{ID: "s", Name: "十年 (3D环绕版)", Artist: "陈奕迅", Source: "kuwo", Duration: 205}
	locked := model.Song{ID: "x", Name: "十年", Artist: "陈奕迅", Source: "kuwo", Duration: 205, Extra: map[string]string{"playable": "false"}}
	srv, token, data := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", locked, surround, plain),
	))
	h := srv.Handler()
	from := map[string]any{"id": "1", "name": "十年", "artist": "陈奕迅", "source": "qq", "duration": 205, "playable": false}
	if rr := doReq(t, h, "POST", "/api/match", token, map[string]any{"song": from, "exclude": []string{"qq"}}); rr.Code != 200 {
		t.Fatalf("match %d %s", rr.Code, rr.Body.String())
	}
	// Insert the row directly so the background filler is not woken (it would re-match a stale list).
	insertPending(t, data, "qq:1", from)
	p := pendingOf(t, h, token)
	if len(p) != 1 {
		t.Fatalf("pending %+v", p)
	}
	best, _ := p[0]["best"].(map[string]any)
	song, _ := best["song"].(map[string]any)
	if song["id"] != "p" || int(best["score"].(float64)) < 150 {
		t.Fatalf("best should be the original recording: %+v", best)
	}
	if p[0]["candidateCount"].(float64) != 2 {
		t.Fatalf("unplayable should be dropped, count=%v", p[0]["candidateCount"])
	}

	ageMatchCandidates(t, data)
	p = pendingOf(t, h, token)
	if _, ok := p[0]["best"]; ok {
		t.Fatalf("stale best should be omitted: %+v", p[0])
	}
	if _, ok := p[0]["candidateCount"]; ok {
		t.Fatalf("stale count should be omitted: %+v", p[0])
	}
}

func openDataDB(t *testing.T, dataDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "opentone.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertPending(t *testing.T, dataDir, key string, song any) {
	t.Helper()
	raw, err := json.Marshal(song)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openDataDB(t, dataDir).Exec(
		`INSERT INTO source_map_pending (from_key, from_song, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, 'system', ?, 'system')`,
		key, string(raw), time.Now().UnixMilli(), time.Now().UnixMilli(),
	); err != nil {
		t.Fatal(err)
	}
}

func ageMatchCandidates(t *testing.T, dataDir string) {
	t.Helper()
	old := time.Now().Add(-8 * 24 * time.Hour).Unix()
	if _, err := openDataDB(t, dataDir).Exec(`UPDATE match_candidates SET matched_at = ?`, old); err != nil {
		t.Fatal(err)
	}
}
