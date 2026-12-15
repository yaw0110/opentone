package api_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func fakeSearch(id string, delay time.Duration, calls *atomic.Int32) *provider.Fake {
	return &provider.Fake{IDVal: id, NameVal: id, SearchDelay: delay,
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			if calls != nil {
				calls.Add(1)
			}
			return []model.Song{{ID: "1", Name: "a", Source: id}}, false, nil
		}}
}

// A slow platform must not delay the others: each platform's line is written as it answers.
func TestSearchStreamDeliversFastPlatformFirst(t *testing.T) {
	reg := provider.NewRegistry(fakeSearch("slow", 600*time.Millisecond, nil), fakeSearch("fast", 0, nil))
	srv, token, _ := newTestServer(t, reg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest("GET", ts.URL+"/api/search?q=x&platforms=slow,fast&stream=1", nil)
	req.Header.Set("X-Token", token)
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	var order []string
	var firstAt time.Duration
	done := false
	for sc.Scan() {
		var line struct {
			Platform string            `json:"platform"`
			Songs    []json.RawMessage `json:"songs"`
			Done     bool              `json:"done"`
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		if line.Done {
			done = true
			continue
		}
		if len(order) == 0 {
			firstAt = time.Since(start)
		}
		if len(line.Songs) != 1 {
			t.Fatalf("line %q", sc.Text())
		}
		order = append(order, line.Platform)
	}
	if len(order) != 2 || order[0] != "fast" || order[1] != "slow" || !done {
		t.Fatalf("order=%v done=%v", order, done)
	}
	if firstAt > 300*time.Millisecond {
		t.Fatalf("first platform arrived after %v; it waited for the slow one", firstAt)
	}
}

func TestSearchCachesSuccessOnly(t *testing.T) {
	var ok, bad atomic.Int32
	failing := &provider.Fake{IDVal: "bad", NameVal: "bad", SearchFn: func(string, int, int) ([]model.Song, bool, error) {
		bad.Add(1)
		return nil, false, http.ErrHandlerTimeout
	}}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fakeSearch("ok", 0, &ok), failing))
	for i := 0; i < 3; i++ {
		if rr := doReq(t, srv.Handler(), "GET", "/api/search?q=x&platforms=ok,bad", token, nil); rr.Code != 200 {
			t.Fatal(rr.Code)
		}
	}
	doReq(t, srv.Handler(), "GET", "/api/search?q=x&platforms=ok&page=2", token, nil)
	if ok.Load() != 2 || bad.Load() != 3 {
		t.Fatalf("ok searched %d times (want 2: page 1 once, page 2 once), bad %d (want 3: errors are not cached)", ok.Load(), bad.Load())
	}
}

func TestSearchRankAndPages(t *testing.T) {
	var calls atomic.Int32
	netease := &provider.Fake{
		IDVal: "netease", NameVal: "netease",
		SearchFn: func(_ string, page, _ int) ([]model.Song, bool, error) {
			calls.Add(1)
			return []model.Song{{ID: fmt.Sprintf("p%d", page), Name: "晴天", Artist: "周杰伦", Source: "netease"}}, page == 1, nil
		},
	}
	kuwo := &provider.Fake{
		IDVal: "kuwo", NameVal: "kuwo", SearchDelay: 150 * time.Millisecond,
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{{ID: "k", Name: "晴天", Artist: "周杰伦", Source: "kuwo"}}, false, nil
		},
	}
	bad := &provider.Fake{
		IDVal: "bad", NameVal: "bad",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return nil, false, fmt.Errorf("nope")
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(netease, kuwo, bad))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest("GET", ts.URL+"/api/search?q=%E6%99%B4%E5%A4%A9&platforms=netease,kuwo,bad&pages=netease:2&stream=1", nil)
	req.Header.Set("X-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	type line struct {
		Platform string `json:"platform"`
		Songs    []struct {
			ID string `json:"id"`
		} `json:"songs"`
		Error   string `json:"error"`
		HasMore bool   `json:"hasMore"`
		Done    bool   `json:"done"`
		Rank    struct {
			Order  [][]any `json:"order"`
			Groups [][]int `json:"groups"`
		} `json:"rank"`
	}
	sc := bufio.NewScanner(resp.Body)
	seenOK := map[string]bool{}
	var neteaseLine *line
	var last line
	n := 0
	for sc.Scan() {
		var ln line
		if err := json.Unmarshal(sc.Bytes(), &ln); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		if ln.Done {
			continue
		}
		n++
		if ln.Error == "" {
			seenOK[ln.Platform] = true
		}
		if ln.Rank.Order == nil || ln.Rank.Groups == nil {
			t.Fatalf("line %s missing rank: %s", ln.Platform, sc.Text())
		}
		for _, ref := range ln.Rank.Order {
			if len(ref) != 2 {
				t.Fatalf("ref %v", ref)
			}
			plat, _ := ref[0].(string)
			if plat == "bad" || !seenOK[plat] {
				t.Fatalf("rank ref %v with seen %v", ref, seenOK)
			}
		}
		if ln.Platform == "netease" {
			cp := ln
			neteaseLine = &cp
		}
		last = ln
	}
	if n != 3 || neteaseLine == nil {
		t.Fatalf("lines %d netease %v", n, neteaseLine != nil)
	}
	if len(neteaseLine.Songs) != 2 || neteaseLine.Songs[0].ID != "p1" || neteaseLine.Songs[1].ID != "p2" || neteaseLine.HasMore {
		t.Fatalf("netease page concat %+v hasMore %v", neteaseLine.Songs, neteaseLine.HasMore)
	}
	// Last line's rank covers both successful platforms and not the error.
	gotPlats := map[string]bool{}
	for _, ref := range last.Rank.Order {
		gotPlats[ref[0].(string)] = true
	}
	if !gotPlats["netease"] || !gotPlats["kuwo"] || gotPlats["bad"] {
		t.Fatalf("last rank platforms %v", gotPlats)
	}
	if len(last.Rank.Groups) == 0 {
		t.Fatal("expected merge groups")
	}

	// Repeat hits the page cache: netease is not searched again.
	if rr := doReq(t, srv.Handler(), "GET", "/api/search?q=%E6%99%B4%E5%A4%A9&platforms=netease&pages=netease:2", token, nil); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("netease searches %d, want 2 (page 1 and 2 cached)", calls.Load())
	}

	// page= is still a single page, not 1..page.
	var singleCalls atomic.Int32
	one := &provider.Fake{
		IDVal: "qq", NameVal: "qq",
		SearchFn: func(_ string, page, _ int) ([]model.Song, bool, error) {
			singleCalls.Add(1)
			if page != 2 {
				t.Fatalf("page %d", page)
			}
			return []model.Song{{ID: "only2", Name: "晴天", Artist: "周杰伦", Source: "qq"}}, false, nil
		},
	}
	srv2, token2, _ := newTestServer(t, provider.NewRegistry(one))
	rr := doReq(t, srv2.Handler(), "GET", "/api/search?q=x&platforms=qq&page=2", token2, nil)
	var body struct {
		Results []struct {
			Songs []struct {
				ID string `json:"id"`
			} `json:"songs"`
		} `json:"results"`
		Rank struct {
			Order [][]any `json:"order"`
		} `json:"rank"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if singleCalls.Load() != 1 || len(body.Results) != 1 || len(body.Results[0].Songs) != 1 || body.Results[0].Songs[0].ID != "only2" {
		t.Fatalf("single page calls %d body %s", singleCalls.Load(), rr.Body.String())
	}
	if len(body.Rank.Order) != 1 {
		t.Fatalf("top-level rank %s", rr.Body.String())
	}
}
