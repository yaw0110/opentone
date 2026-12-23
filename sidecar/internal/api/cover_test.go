package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func TestCoverProxy(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(make([]byte, 6<<20))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>"))
		}
	}))
	defer upstream.Close()

	srv, token, _ := newTestServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	h := srv.Handler()
	get := func(u, tok string) *httptest.ResponseRecorder {
		return doReq(t, h, "GET", "/api/cover?u="+url.QueryEscape(u), tok, nil)
	}

	// The cover proxy never reaches this machine or the LAN (internal/netguard).
	if rr := get(upstream.URL+"/a.png", token); rr.Code != 502 {
		t.Fatalf("loopback cover: want 502, got %d", rr.Code)
	}
	netguard.SetAllowLoopback(true) // the fake upstream lives on loopback
	defer netguard.SetAllowLoopback(false)

	rr := get(upstream.URL+"/a.png", token)
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "image/png" || rr.Body.String() != string(png) {
		t.Fatalf("image: code=%d ct=%q", rr.Code, rr.Header().Get("Content-Type"))
	}
	if rr := get(upstream.URL+"/a.png", ""); rr.Code != 401 {
		t.Fatalf("no token: want 401, got %d", rr.Code)
	}
	if rr := get(upstream.URL+"/page", token); rr.Code != 502 {
		t.Fatalf("non-image: want 502, got %d", rr.Code)
	}
	if rr := get(upstream.URL+"/big.png", token); rr.Code != 502 {
		t.Fatalf("oversize: want 502, got %d", rr.Code)
	}
	for _, bad := range []string{"file:///etc/passwd", "ftp://x/a.png", "not a url", ""} {
		if rr := get(bad, token); rr.Code != 400 {
			t.Fatalf("%q: want 400, got %d", bad, rr.Code)
		}
	}
}

// D-60: an image host that hangs on some connections must not cost the whole timeout, and a cover
// fetched once is served from disk.
func TestCoverProxyHedgesAndCaches(t *testing.T) {
	netguard.SetAllowLoopback(true)
	defer netguard.SetAllowLoopback(false)
	var hits atomic.Int32
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n := hits.Add(1); {
		case r.URL.Path == "/flaky.png" && n == 1:
			w.WriteHeader(503)
			return
		case r.URL.Path == "/hang.png" && n == 1:
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("img"))
	}))
	defer upstream.Close()
	defer close(release)
	srv, token, _ := newTestServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	h := srv.Handler()
	for _, p := range []string{"/hang.png", "/flaky.png"} {
		hits.Store(0)
		start := time.Now()
		for i := 0; i < 2; i++ {
			rr := doReq(t, h, "GET", "/api/cover?u="+url.QueryEscape(upstream.URL+p), token, nil)
			if rr.Code != 200 || rr.Body.String() != "img" || rr.Header().Get("Content-Type") != "image/png" {
				t.Fatalf("%s #%d: code=%d body=%q", p, i, rr.Code, rr.Body.String())
			}
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("%s took %s", p, d)
		}
		if n := hits.Load(); n != 2 {
			t.Fatalf("%s: want 2 upstream requests (one bad, one good, then the cache), got %d", p, n)
		}
	}
}
