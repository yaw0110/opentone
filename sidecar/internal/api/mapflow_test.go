package api_test

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestMatchStoredUntilStaleAndRefresh(t *testing.T) {
	var calls atomic.Int32
	kuwo := &provider.Fake{
		IDVal: "kuwo", NameVal: "\u9177\u6211",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			calls.Add(1)
			return []model.Song{songHit("k1", "kuwo", 200)}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("qq", "QQ"), kuwo))
	base := time.Unix(1_800_000_000, 0)
	srv.SetNowFunc(func() time.Time { return base })
	h := srv.Handler()
	body := map[string]any{"song": qing("1", "qq"), "exclude": []string{"qq"}}

	match := func() subBody {
		t.Helper()
		rr := doReq(t, h, "POST", "/api/match", token, body)
		if rr.Code != 200 {
			t.Fatalf("match %d %s", rr.Code, rr.Body.String())
		}
		return decodeSub(t, rr.Body.Bytes())
	}
	got := match()
	if calls.Load() != 1 || len(got.Candidates) != 1 {
		t.Fatalf("calls %d cands %+v", calls.Load(), got.Candidates)
	}
	var stamped struct {
		MatchedAt int64 `json:"matchedAt"`
	}
	if err := json.Unmarshal(doReq(t, h, "POST", "/api/match", token, body).Body.Bytes(), &stamped); err != nil {
		t.Fatal(err)
	}
	if stamped.MatchedAt != base.Unix() {
		t.Fatalf("matchedAt %d", stamped.MatchedAt)
	}
	if calls.Load() != 1 {
		t.Fatalf("fresh match searched again: %d", calls.Load())
	}

	if rr := doReq(t, h, "POST", "/api/blacklist/songs", token, map[string]any{
		"song": map[string]string{"id": "k1", "source": "kuwo", "name": "\u6674\u5929", "artist": "\u5468\u6770\u4f26"},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	got = match()
	if calls.Load() != 1 || len(got.Candidates) != 0 {
		t.Fatalf("blacklist should filter stored rows without a rematch: calls %d %+v", calls.Load(), got.Candidates)
	}

	srv.SetNowFunc(func() time.Time { return base.Add(8 * 24 * time.Hour) })
	got = match()
	if calls.Load() != 2 {
		t.Fatalf("stale should rematch, calls %d", calls.Load())
	}
	body["refresh"] = true
	_ = match()
	if calls.Load() != 3 {
		t.Fatalf("refresh should rematch, calls %d", calls.Load())
	}
}

func TestMatchSearchesOnlyEnabledPlatforms(t *testing.T) {
	var kugouCalls atomic.Int32
	kuwo := fake("kuwo", "\u9177\u6211", songHit("k1", "kuwo", 200))
	kugou := &provider.Fake{
		IDVal: "kugou", NameVal: "\u9177\u72d7",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			kugouCalls.Add(1)
			return []model.Song{songHit("g1", "kugou", 200)}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("netease", "\u7f51\u6613\u4e91"), kuwo, kugou))
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms": []string{"kuwo"}, "platformOrder": []string{"kuwo", "kugou"},
	})
	rr := doReq(t, h, "POST", "/api/match", token, map[string]any{"song": qing("1", "netease")})
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if kugouCalls.Load() != 0 {
		t.Fatalf("disabled platform searched %d times", kugouCalls.Load())
	}
	got := decodeSub(t, rr.Body.Bytes())
	if len(got.Candidates) != 1 || got.Candidates[0].Song.Source != "kuwo" {
		t.Fatalf("%+v", got.Candidates)
	}
}

func TestSubstituteTrialKindsConfirmRejectAndPut(t *testing.T) {
	kuwo := &provider.Fake{
		IDVal: "kuwo", NameVal: "kuwo",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{songHit("k1", "kuwo", 200), songHit("k2", "kuwo", 210)}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("qq", "QQ"), kuwo))
	h := srv.Handler()
	from := qing("1", "qq")

	first := substitute(t, h, token, from)
	if first.Kind != "substitute" || first.Song == nil || first.Song.ID != "k1" {
		t.Fatalf("first %+v", first)
	}
	again := substitute(t, h, token, from)
	if again.Kind != "trial" || again.Song == nil || again.Song.ID != "k1" {
		t.Fatalf("trial should keep the first version: %+v", again)
	}
	trials := listTrials(t, h, token)
	if len(trials) != 1 || trials[0].FromKey != "qq:1" || trials[0].ConfirmAt != 0 {
		t.Fatalf("trials %+v", trials)
	}

	if rr := doReq(t, h, "DELETE", "/api/source-maps/trials?key=qq:1", token, nil); rr.Code != 200 {
		t.Fatalf("delete %d %s", rr.Code, rr.Body.String())
	}
	if len(listTrials(t, h, token)) != 0 {
		t.Fatal("trial remains")
	}
	if p := pendingOf(t, h, token); len(p) != 1 || p[0]["fromKey"] != "qq:1" {
		t.Fatalf("back to pending: %+v", p)
	}
	if rr := doReq(t, h, "DELETE", "/api/source-maps/trials?key=qq:1", token, nil); rr.Code != 404 {
		t.Fatalf("missing trial %d", rr.Code)
	}
	if rr := doReq(t, h, "POST", "/api/blacklist/songs", token, map[string]any{
		"song": map[string]string{"id": "k1", "source": "kuwo", "name": "n", "artist": "a"},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	renewed := substitute(t, h, token, from)
	if renewed.Kind != "substitute" || renewed.Song == nil || renewed.Song.ID != "k2" {
		t.Fatalf("new trial %+v", renewed)
	}

	to := map[string]any{"id": "hand", "name": "n", "artist": "a", "source": "kuwo"}
	if rr := doReq(t, h, "PUT", "/api/source-maps", token, map[string]any{"from": from, "to": to}); rr.Code != 204 {
		t.Fatalf("put %d %s", rr.Code, rr.Body.String())
	}
	if len(listTrials(t, h, token)) != 0 {
		t.Fatal("put should clear the trial")
	}
	if p := pendingOf(t, h, token); len(p) != 0 {
		t.Fatalf("put should clear pending: %+v", p)
	}
	mapped := substitute(t, h, token, from)
	if mapped.Kind != "mapped" || mapped.Song == nil || mapped.Song.ID != "hand" {
		t.Fatalf("mapped %+v", mapped)
	}
}

func TestTrialConfirmAndAutoPromote(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "\u9177\u6211", songHit("k1", "kuwo", 200)),
	))
	base := time.Unix(1_700_000_000, 0)
	var now atomic.Int64
	now.Store(base.Unix())
	srv.SetNowFunc(func() time.Time { return time.Unix(now.Load(), 0) })
	h := srv.Handler()
	from := qing("1", "qq")
	if got := substitute(t, h, token, from); got.Kind != "substitute" {
		t.Fatalf("%+v", got)
	}
	now.Store(base.Add(100 * 24 * time.Hour).Unix())
	srv.PromoteDueTrials()
	if len(listTrials(t, h, token)) != 1 {
		t.Fatal("auto-confirm off should keep the trial")
	}

	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"autoConfirm": true, "autoConfirmHours": 24}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	trials := listTrials(t, h, token)
	if len(trials) != 1 || trials[0].ConfirmAt != base.Unix()+24*3600 {
		t.Fatalf("confirmAt %+v", trials)
	}
	now.Store(base.Add(23 * time.Hour).Unix())
	srv.PromoteDueTrials()
	if len(listTrials(t, h, token)) != 1 {
		t.Fatal("not due yet")
	}
	now.Store(base.Add(24 * time.Hour).Unix())
	srv.PromoteDueTrials()
	if len(listTrials(t, h, token)) != 0 {
		t.Fatal("due trial should be promoted")
	}
	if p := pendingOf(t, h, token); len(p) != 0 {
		t.Fatalf("pending cleared: %+v", p)
	}
	got := substitute(t, h, token, from)
	if got.Kind != "mapped" || got.Song == nil || got.Song.ID != "k1" {
		t.Fatalf("promoted %+v", got)
	}

	// a second song: confirm by hand, without waiting
	now.Store(base.Unix())
	other := qing("2", "qq")
	if got := substitute(t, h, token, other); got.Kind != "substitute" {
		t.Fatalf("other %+v", got)
	}
	if rr := doReq(t, h, "POST", "/api/source-maps/trials/confirm", token, map[string]any{"key": "qq:2"}); rr.Code != 200 {
		t.Fatalf("confirm %d %s", rr.Code, rr.Body.String())
	}
	if sub := substitute(t, h, token, other); sub.Kind != "mapped" || sub.Song.ID != "k1" {
		t.Fatalf("confirmed %+v", sub)
	}
}

func TestAutoConfirmHoursClamp(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("qq", "QQ")))
	h := srv.Handler()
	put := func(hours int) int {
		t.Helper()
		rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"autoConfirmHours": hours})
		if rr.Code != 200 {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		var cfg struct {
			AutoConfirmHours int `json:"autoConfirmHours"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg.AutoConfirmHours
	}
	if put(0) != 24 || put(721) != 720 || put(1) != 1 || put(48) != 48 {
		t.Fatal("hours clamp")
	}
}

func TestSourceMapSearch(t *testing.T) {
	kuwoSongs := []model.Song{
		{ID: "k1", Name: "Night", Artist: "Jay", Source: "kuwo", Duration: 200},
		{ID: "low", Name: "Rice", Artist: "Someone", Source: "kuwo"},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "kuwo", kuwoSongs...),
	))
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms":     []string{"kuwo", "netease"},
		"platformOrder": []string{"kuwo", "netease"},
	})
	sunny := qing("a", "qq")
	hand := map[string]any{"id": "9", "source": "kuwo", "name": "Sunny Day", "artist": "Other"}
	if rr := doReq(t, h, "PUT", "/api/source-maps", token, map[string]any{"from": sunny, "to": hand}); rr.Code != 204 {
		t.Fatal(rr.Body.String())
	}
	rice := map[string]any{"id": "b", "source": "qq", "name": "Rice", "artist": "Jay"}
	if got := substitute(t, h, token, rice); got.Kind != "none" {
		t.Fatalf("rice %+v", got)
	}
	night := map[string]any{"id": "c", "source": "qq", "name": "Night", "artist": "Jay"}
	if got := substitute(t, h, token, night); got.Kind != "substitute" || got.Song.Source != "kuwo" {
		t.Fatalf("night %+v", got)
	}

	items := searchMaps(t, h, token, "?q=RICE")
	if len(items) != 1 || items[0].State != "pending" || items[0].FromKey != "qq:b" {
		t.Fatalf("rice %+v", items)
	}
	items = searchMaps(t, h, token, "?q=sunny+day")
	if len(items) != 1 || items[0].State != "mapped" {
		t.Fatalf("target name %+v", items)
	}
	items = searchMaps(t, h, token, "?q=jay&limit=1")
	if len(items) != 1 {
		t.Fatalf("limit %+v", items)
	}
	if len(searchMaps(t, h, token, "?q=zzz")) != 0 {
		t.Fatal("expected no hits")
	}

	if rr := doReq(t, h, "POST", "/api/history", token, map[string]any{"song": hand}); rr.Code != 204 {
		t.Fatalf("history %d %s", rr.Code, rr.Body.String())
	}
	time.Sleep(5 * time.Millisecond)
	if rr := doReq(t, h, "POST", "/api/history", token, map[string]any{"song": rice}); rr.Code != 204 {
		t.Fatal(rr.Body.String())
	}
	recent := searchMaps(t, h, token, "?recent=1")
	if len(recent) != 2 || recent[0].FromKey != "qq:b" || recent[1].FromKey != "qq:a" {
		t.Fatalf("recent %+v", recent)
	}
	if recent[0].LastPlayedAt <= recent[1].LastPlayedAt || recent[1].LastPlayedAt == 0 {
		t.Fatalf("times %+v", recent)
	}
}

type trialItem struct {
	FromKey   string `json:"fromKey"`
	ConfirmAt int64  `json:"confirmAt"`
}

func listTrials(t *testing.T, h http.Handler, token string) []trialItem {
	t.Helper()
	rr := doReq(t, h, "GET", "/api/source-maps/trials", token, nil)
	if rr.Code != 200 {
		t.Fatalf("trials %d %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Trials []trialItem `json:"trials"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Trials
}

type searchItem struct {
	FromKey      string `json:"fromKey"`
	State        string `json:"state"`
	LastPlayedAt int64  `json:"lastPlayedAt"`
}

func searchMaps(t *testing.T, h http.Handler, token, query string) []searchItem {
	t.Helper()
	rr := doReq(t, h, "GET", "/api/source-maps/search"+query, token, nil)
	if rr.Code != 200 {
		t.Fatalf("search %s %d %s", query, rr.Code, rr.Body.String())
	}
	var body struct {
		Items []searchItem `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Items
}
