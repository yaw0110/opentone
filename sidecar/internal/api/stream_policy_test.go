package api_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// streamProbe serves /api/stream for a fake platform and reports what the upstream saw: a proxied stream forwards
// the player's Range header, a cached one is fetched whole before it plays.
func streamProbe(t *testing.T, fake *provider.Fake, urlExt string, query string) (contentType, upstreamRange string, calls int) {
	t.Helper()
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		upstreamRange = r.Header.Get("Range")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("0123456789"))
	}))
	t.Cleanup(upstream.Close)
	fake.URLFn = func(*model.Song) (*provider.URLResult, error) {
		return &provider.URLResult{URL: upstream.URL + "/audio", Ext: urlExt}, nil
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake))
	song := util.Song{Song: model.Song{ID: "1", Name: "n", Artist: "a", Source: fake.IDVal}}
	b64, err := util.EncodeSongB64(&song)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/stream?s="+b64+"&token="+token+query, nil)
	req.Header.Set("Range", "bytes=0-3")
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != 200 && rr.Code != 206 {
		t.Fatalf("stream %d %s", rr.Code, rr.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	return rr.Header().Get("Content-Type"), upstreamRange, calls
}

func TestStreamUsesDeclaredPolicyNotThePlatformId(t *testing.T) {
	// Declared cache-first with an m4a default: fetched whole (no Range upstream), cached as m4a.
	ct, rng, calls := streamProbe(t, &provider.Fake{
		IDVal: "walled", NameVal: "W",
		Stream: provider.StreamPolicy{CacheFirst: true, DefaultExt: "m4a"},
	}, "", "")
	if rng != "" || calls != 1 {
		t.Fatalf("cache-first platform was proxied: range=%q calls=%d", rng, calls)
	}
	if ct != "audio/mp4" {
		t.Fatalf("content type %q, want audio/mp4 from the declared default extension", ct)
	}

	// Same id as the real soda, but nothing declared: proxied, the player's Range reaches the upstream.
	_, rng, _ = streamProbe(t, &provider.Fake{IDVal: "soda", NameVal: "S"}, "mp3", "")
	if rng != "bytes=0-3" {
		t.Fatalf("undeclared platform named soda was not proxied: range=%q", rng)
	}
}

func TestStreamCacheModeUsesMp3ByDefault(t *testing.T) {
	ct, rng, _ := streamProbe(t, &provider.Fake{IDVal: "plain", NameVal: "P"}, "", "&mode=cache")
	if rng != "" {
		t.Fatalf("mode=cache should fetch the whole file, upstream saw range %q", rng)
	}
	if ct != "audio/mpeg" {
		t.Fatalf("content type %q, want audio/mpeg (default extension mp3)", ct)
	}
}
