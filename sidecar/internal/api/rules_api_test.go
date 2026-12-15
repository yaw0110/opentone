package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func setPreset(t *testing.T, h http.Handler, token string, enabled bool) {
	t.Helper()
	rr := doReq(t, h, "PUT", "/api/rules/preset-short", token, map[string]any{
		"name": "时长少于 60 秒的片段", "enabled": enabled, "match": "all", "action": "demote",
		"conditions": []map[string]any{{"field": "duration", "op": "lt", "value": 60}},
	})
	if rr.Code != 200 {
		t.Fatalf("set preset %d %s", rr.Code, rr.Body.String())
	}
}

type rankedSearch struct {
	Results []struct {
		Platform string   `json:"platform"`
		RuleHits []string `json:"ruleHits"`
		Songs    []struct {
			ID       string `json:"id"`
			Duration int    `json:"duration"`
		} `json:"songs"`
	} `json:"results"`
	Rank struct {
		Order [][]any `json:"order"`
	} `json:"rank"`
}

func searchRank(t *testing.T, h http.Handler, token, q string) rankedSearch {
	t.Helper()
	rr := doReq(t, h, "GET", "/api/search?q="+url.QueryEscape(q)+"&platforms=netease,qq", token, nil)
	if rr.Code != 200 {
		t.Fatalf("search %d %s", rr.Code, rr.Body.String())
	}
	var body rankedSearch
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func orderIDs(t *testing.T, body rankedSearch) []string {
	t.Helper()
	byPlat := map[string][]struct {
		ID       string `json:"id"`
		Duration int    `json:"duration"`
	}{}
	for _, row := range body.Results {
		byPlat[row.Platform] = row.Songs
	}
	var ids []string
	for _, ref := range body.Rank.Order {
		if len(ref) != 2 {
			t.Fatalf("ref %v", ref)
		}
		plat, _ := ref[0].(string)
		idx := int(ref[1].(float64))
		songs := byPlat[plat]
		if idx < 0 || idx >= len(songs) {
			t.Fatalf("ref %v songs %d", ref, len(songs))
		}
		ids = append(ids, songs[idx].ID)
	}
	return ids
}

func TestSearchShortClipDemotedAndHidden(t *testing.T) {
	netease := &provider.Fake{
		IDVal: "netease", NameVal: "网易云",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "short", Name: "晴天", Artist: "周杰伦", Source: "netease", Duration: 30},
			}, false, nil
		},
	}
	qq := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "full", Name: "晴天", Artist: "周杰伦", Source: "qq", Duration: 269},
				{ID: "other", Name: "七里香", Artist: "周杰伦", Source: "qq", Duration: 299},
			}, false, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(netease, qq))
	h := srv.Handler()

	setPreset(t, h, token, false)
	off := orderIDs(t, searchRank(t, h, token, "晴天 周杰伦"))
	if off[0] != "short" {
		t.Fatalf("without the preset the 30s clip leads: %v", off)
	}

	setPreset(t, h, token, true)
	body := searchRank(t, h, token, "晴天 周杰伦")
	got := orderIDs(t, body)
	if len(got) != 3 || got[0] != "full" || got[1] != "other" || got[2] != "short" {
		t.Fatalf("demoted clip should be last: %v", got)
	}
	var hits []string
	for _, row := range body.Results {
		hits = append(hits, row.RuleHits...)
	}
	if len(hits) != 1 || hits[0] != "netease:short" {
		t.Fatalf("ruleHits %v", hits)
	}

	rr := doReq(t, h, "POST", "/api/rules", token, map[string]any{
		"name": "藏起短歌", "enabled": true, "match": "all", "action": "hide",
		"conditions": []map[string]any{{"field": "duration", "op": "lt", "value": 60}},
	})
	if rr.Code != 200 {
		t.Fatalf("hide rule %d %s", rr.Code, rr.Body.String())
	}
	hidden := orderIDs(t, searchRank(t, h, token, "晴天 周杰伦"))
	for _, id := range hidden {
		if id == "short" {
			t.Fatalf("hidden clip still ranked: %v", hidden)
		}
	}
	if hidden[0] != "full" {
		t.Fatalf("original should lead: %v", hidden)
	}
}

func TestDemoteNotAutoPickedButListed(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(
		fake("qq", "QQ"),
		fake("kuwo", "酷我", songHit("k1", "kuwo", 269)),
		fake("kugou", "酷狗", songHit("g1", "kugou", 269)),
	))
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"platforms":     []string{"kuwo", "kugou"},
		"platformOrder": []string{"kuwo", "kugou"},
	})
	full := func(id string) map[string]any {
		return map[string]any{"id": id, "name": "晴天", "artist": "周杰伦", "source": "qq", "duration": 269}
	}
	from := full("1")
	before := substitute(t, h, token, from)
	if before.Kind != "substitute" || before.Song == nil || before.Song.ID != "k1" {
		t.Fatalf("kuwo should be the automatic pick: %+v", before)
	}

	rr := doReq(t, h, "POST", "/api/rules", token, map[string]any{
		"name": "酷我先不自动换", "enabled": true, "match": "all", "action": "demote",
		"conditions": []map[string]any{{"field": "platform", "op": "in", "value": []string{"kuwo"}}},
	})
	if rr.Code != 200 {
		t.Fatalf("rule %d %s", rr.Code, rr.Body.String())
	}
	// The first call stored a trial of kuwo. A different song is chosen fresh.
	got := substitute(t, h, token, full("2"))
	if got.Kind != "substitute" || got.Song == nil || got.Song.Source != "kugou" || got.Song.ID != "g1" {
		t.Fatalf("demoted kuwo must not be auto-picked: %+v", got)
	}
	var kuwoScore int
	saw := false
	for _, c := range got.Candidates {
		if c.Song.Source == "kuwo" {
			saw = true
			kuwoScore = c.Score
		}
	}
	if !saw || kuwoScore >= 150 {
		t.Fatalf("kuwo should stay listed under the bar: %+v", got.Candidates)
	}

	m := doReq(t, h, "POST", "/api/match", token, map[string]any{"song": full("2"), "exclude": []string{"qq"}})
	if m.Code != 200 {
		t.Fatalf("match %d %s", m.Code, m.Body.String())
	}
	listed := decodeSub(t, m.Body.Bytes())
	saw = false
	for _, c := range listed.Candidates {
		if c.Song.ID == "k1" {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("换版本 should still offer the demoted song: %+v", listed.Candidates)
	}
}

func TestRuleRegexRejected(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake("qq", "QQ")))
	rr := doReq(t, srv.Handler(), "POST", "/api/rules", token, map[string]any{
		"name": "坏正则", "enabled": true, "match": "all", "action": "hide",
		"conditions": []map[string]any{{"field": "title", "op": "regex", "value": "("}},
	})
	if rr.Code != 400 {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body.Reason == "" {
		t.Fatalf("reason %q %v", body.Reason, err)
	}
}
