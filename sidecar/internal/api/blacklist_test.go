package api_test

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func blacklistFixture() *provider.Registry {
	songs := func(source string) func(string, int, int) ([]model.Song, bool, error) {
		return func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{
				{ID: "1", Name: "晴天", Artist: "周杰伦", Source: source, Duration: 269},
				{ID: "2", Name: "晴天 (DJ版)", Artist: "周杰伦", Source: source, Duration: 269},
				{ID: "3", Name: "晴天", Artist: "翻唱歌手 周杰伦", Source: source, Duration: 269},
			}, false, nil
		}
	}
	return provider.NewRegistry(
		&provider.Fake{IDVal: "qq", NameVal: "QQ", SearchFn: songs("qq")},
		&provider.Fake{IDVal: "kuwo", NameVal: "酷我", SearchFn: songs("kuwo")},
	)
}

func ids(t *testing.T, body []byte, path ...string) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			if id, ok := x["id"].(string); ok {
				if src, ok := x["source"].(string); ok {
					out = append(out, src+":"+id)
				}
			}
			for _, k := range []string{"results", "songs", "candidates", "song"} {
				if c, ok := x[k]; ok {
					walk(c)
				}
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
	return out
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBlacklistFiltersSearchMatchAndSubstitute(t *testing.T) {
	srv, token, _ := newTestServer(t, blacklistFixture())
	h := srv.Handler()
	search := func(q string) []string {
		return ids(t, doReq(t, h, "GET", "/api/search?platforms=kuwo&q="+q, token, nil).Body.Bytes())
	}
	from := map[string]any{"id": "x", "name": "晴天", "artist": "周杰伦", "source": "qq", "duration": 269}
	match := func() []string {
		return ids(t, doReq(t, h, "POST", "/api/match", token, map[string]any{"song": from, "exclude": []string{"qq"}}).Body.Bytes())
	}
	substituteOf := func() (string, []string) {
		rr := doReq(t, h, "POST", "/api/substitute", token, map[string]any{"song": from})
		if rr.Code != 200 {
			t.Fatalf("substitute %d %s", rr.Code, rr.Body.String())
		}
		var body struct {
			Kind       string `json:"kind"`
			Candidates []struct {
				Song struct {
					ID     string `json:"id"`
					Source string `json:"source"`
				} `json:"song"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, c := range body.Candidates {
			keys = append(keys, c.Song.Source+":"+c.Song.ID)
		}
		return body.Kind, keys
	}

	if got := search("晴天"); !same(got, []string{"kuwo:1", "kuwo:2", "kuwo:3"}) {
		t.Fatalf("no blacklist: %v", got)
	}
	before := match()
	if len(before) != 3 || before[0] != "kuwo:1" {
		t.Fatalf("no blacklist, candidates: %v", before)
	}
	kind, subBefore := substituteOf()
	if kind != "substitute" || !same(subBefore, before) {
		t.Fatalf("no blacklist, substitute: %s %v", kind, subBefore)
	}

	if rr := doReq(t, h, "POST", "/api/blacklist/keywords", token, map[string]any{"keyword": " "}); rr.Code != 400 {
		t.Fatalf("empty keyword: %d %s", rr.Code, rr.Body.String())
	}
	rr := doReq(t, h, "POST", "/api/blacklist/keywords", token, map[string]any{"keyword": " dj "})
	if rr.Code != 200 {
		t.Fatalf("add keyword %d %s", rr.Code, rr.Body.String())
	}
	var added struct {
		Keywords []string `json:"keywords"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	if !same(added.Keywords, []string{"dj"}) {
		t.Fatalf("normalised keyword: %v", added.Keywords)
	}
	if rr := doReq(t, h, "POST", "/api/blacklist/keywords", token, map[string]any{"keyword": "翻唱"}); rr.Code != 200 {
		t.Fatalf("add keyword %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "POST", "/api/blacklist/songs", token, map[string]any{
		"song": map[string]string{"id": "1", "source": "kuwo", "name": "晴天", "artist": "周杰伦"},
	}); rr.Code != 200 {
		t.Fatalf("add song %d %s", rr.Code, rr.Body.String())
	}

	// Results come from the caches filled above: the blacklist applies after the cache.
	if got := search("晴天"); len(got) != 0 {
		t.Fatalf("everything should be filtered: %v", got)
	}
	if got := match(); len(got) != 0 {
		t.Fatalf("every candidate should be filtered: %v", got)
	}
	kind, sub := substituteOf()
	if kind != "none" || len(sub) != 0 {
		t.Fatalf("substitute should be filtered: %s %v", kind, sub)
	}
	// Typing the keyword yourself brings those results back; the blocked song stays out.
	if got := search("晴天%20DJ"); !same(got, []string{"kuwo:2"}) {
		t.Fatalf("explicit keyword: %v", got)
	}

	for _, k := range []string{"dj", "翻唱"} {
		rr := doReq(t, h, "DELETE", "/api/blacklist/keywords?k="+url.QueryEscape(k), token, nil)
		if rr.Code != 200 {
			t.Fatalf("delete %s: %d %s", k, rr.Code, rr.Body.String())
		}
	}
	if rr := doReq(t, h, "DELETE", "/api/blacklist/songs?key=kuwo:1", token, nil); rr.Code != 200 {
		t.Fatalf("delete song %d %s", rr.Code, rr.Body.String())
	}
	if got := match(); !same(got, before) {
		t.Fatalf("emptying the blacklist restores candidates: %v", got)
	}
	kind, sub = substituteOf()
	if kind != "substitute" || !same(sub, subBefore) {
		t.Fatalf("substitute restored: %s %v want %v", kind, sub, subBefore)
	}
}
