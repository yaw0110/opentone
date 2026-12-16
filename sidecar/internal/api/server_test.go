package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func newTestServer(t *testing.T, reg *provider.Registry) (*api.Server, string, string) {
	t.Helper()
	return newServer(t, reg)
}

// newTestConfig writes config.toml inside dir with downloadDir = dir/downloads. A config
// without downloadDir falls back to ~/Music/OpenTone (config.DefaultDownloadDir), which puts
// fake test files in the user's real music library (D-48). An existing config.toml is kept
// (restart tests reuse the dir) — downloadDir is only prepended if it lacks one.
func newTestConfig(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	line := "downloadDir = \"" + filepath.Join(dir, "downloads") + "\"\n"
	raw, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(raw), "downloadDir") {
		return path
	}
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte(line), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newServer(t *testing.T, reg *provider.Registry) (*api.Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := newTestConfig(t, dir)
	data := filepath.Join(dir, "data")
	srv, err := api.New(api.Options{
		Token:    "test-token",
		Config:   cfg,
		DataDir:  data,
		Registry: reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = srv.Shutdown(t.Context())
	})
	return srv, "test-token", data
}

func doReq(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestTokenRequired(t *testing.T) {
	reg := provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"})
	srv, token, _ := newTestServer(t, reg)
	h := srv.Handler()

	rr := doReq(t, h, "GET", "/api/platforms", "", nil)
	if rr.Code != 401 {
		t.Fatalf("want 401, got %d", rr.Code)
	}
	rr = doReq(t, h, "GET", "/healthz", "", nil)
	if rr.Code != 200 {
		t.Fatalf("healthz want 200, got %d", rr.Code)
	}
	rr = doReq(t, h, "GET", "/api/platforms", token, nil)
	if rr.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	req := httptest.NewRequest("GET", "/api/platforms?token="+token, nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("query token want 200, got %d", rr.Code)
	}
}

func TestSearchPartialFailure(t *testing.T) {
	ok := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		SearchFn: func(keyword string, page, pageSize int) ([]model.Song, bool, error) {
			return []model.Song{{ID: "1", Name: "A", Artist: "B", Source: "qq"}}, false, nil
		},
	}
	bad := &provider.Fake{
		IDVal: "kugou", NameVal: "酷狗",
		SearchFn: func(keyword string, page, pageSize int) ([]model.Song, bool, error) {
			return nil, false, fmt.Errorf("boom")
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(ok, bad))
	rr := doReq(t, srv.Handler(), "GET", "/api/search?q=test&platforms=qq,kugou&limit=5", token, nil)
	if rr.Code != 200 {
		t.Fatalf("got %d %s", rr.Code, rr.Body.String())
	}
	var payload struct {
		Results []struct {
			Platform string      `json:"platform"`
			Songs    []util.Song `json:"songs"`
			Error    string      `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Results) != 2 {
		t.Fatalf("want 2 results, got %d", len(payload.Results))
	}
	byPlat := map[string]struct {
		n   int
		err string
	}{}
	for _, r := range payload.Results {
		byPlat[r.Platform] = struct {
			n   int
			err string
		}{len(r.Songs), r.Error}
	}
	if byPlat["qq"].n != 1 || byPlat["qq"].err != "" {
		t.Fatalf("qq: %+v", byPlat["qq"])
	}
	if byPlat["kugou"].err == "" {
		t.Fatal("kugou should have error")
	}
}

func TestRangeProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-3" {
			t.Errorf("missing range, got %q", r.Header.Get("Range"))
		}
		if r.Header.Get("Referer") != "http://y.qq.com" {
			t.Errorf("referer=%q", r.Header.Get("Referer"))
		}
		data := []byte("0123456789")
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", "bytes 0-3/10")
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[:4])
	}))
	t.Cleanup(upstream.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		Headers: map[string]string{"User-Agent": "test", "Referer": "http://y.qq.com"},
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: upstream.URL + "/audio.mp3", Ext: "mp3"}, nil
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake))
	song := util.Song{Song: model.Song{ID: "1", Name: "n", Artist: "a", Source: "qq"}}
	b64, err := util.EncodeSongB64(&song)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/stream?s="+b64+"&token="+token, nil)
	req.Header.Set("Range", "bytes=0-3")
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != 206 {
		t.Fatalf("want 206, got %d body=%s", rr.Code, rr.Body.String())
	}
	if rr.Body.String() != "0123" {
		t.Fatalf("body=%q", rr.Body.String())
	}
	if rr.Header().Get("Content-Range") == "" {
		t.Fatal("missing Content-Range")
	}
}

func TestDownloadLifecycle(t *testing.T) {
	payload := make([]byte, 66*1024)
	copy(payload, []byte("ID3\x03\x00\x00"))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(upstream.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: upstream.URL, Ext: "mp3"}, nil
		},
		LyricsFn: func(song *model.Song) (string, error) {
			return "[00:00.00]hi", nil
		},
	}
	srv, token, data := newTestServer(t, provider.NewRegistry(fake))

	rr := doReq(t, srv.Handler(), "PUT", "/api/config", token, map[string]any{
		"downloadDir":    filepath.Join(data, "Music"),
		"downloadFormat": "original",
	})
	if rr.Code != 200 {
		t.Fatalf("config put: %d %s", rr.Code, rr.Body.String())
	}

	rr = doReq(t, srv.Handler(), "POST", "/api/downloads", token, map[string]any{
		"song": map[string]any{"id": "1", "name": "Hello", "artist": "World", "source": "qq"},
	})
	if rr.Code != 200 {
		t.Fatalf("enqueue: %d %s", rr.Code, rr.Body.String())
	}
	var enq struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &enq)
	if enq.ID == "" {
		t.Fatal("missing id")
	}

	deadline := time.Now().Add(8 * time.Second)
	var tasks []map[string]any
	for time.Now().Before(deadline) {
		rr = doReq(t, srv.Handler(), "GET", "/api/downloads", token, nil)
		_ = json.Unmarshal(rr.Body.Bytes(), &tasks)
		if len(tasks) > 0 {
			st, _ := tasks[0]["status"].(string)
			if st == "done" || st == "error" {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(tasks) == 0 || tasks[0]["status"] != "done" {
		t.Fatalf("tasks=%v", tasks)
	}
	path, _ := tasks[0]["path"].(string)
	if path == "" {
		t.Fatal("missing path")
	}
	dataBytes, err := os.ReadFile(path)
	if err != nil || len(dataBytes) != len(payload) {
		t.Fatalf("file len=%d err=%v", len(dataBytes), err)
	}
	lrc := strings.TrimSuffix(path, filepath.Ext(path)) + ".lrc"
	if _, err := os.Stat(lrc); err != nil {
		t.Fatalf("lrc missing: %v", err)
	}

	rr = doReq(t, srv.Handler(), "DELETE", "/api/downloads/"+enq.ID, token, nil)
	if rr.Code != 204 {
		t.Fatalf("delete: %d", rr.Code)
	}
	rr = doReq(t, srv.Handler(), "GET", "/api/downloads", token, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &tasks)
	if len(tasks) != 0 {
		t.Fatalf("want empty after delete, got %v", tasks)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("delete should keep file")
	}
}

func TestConfigReadWrite(t *testing.T) {
	reg := provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"})
	srv, token, data := newTestServer(t, reg)
	dir := filepath.Join(data, "dl")
	rr := doReq(t, srv.Handler(), "PUT", "/api/config", token, map[string]any{
		"downloadDir": dir,
	})
	if rr.Code != 200 {
		t.Fatalf("put: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(t, srv.Handler(), "GET", "/api/config", token, nil)
	var cfg map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &cfg)
	if cfg["downloadDir"] != dir {
		t.Fatalf("downloadDir=%v", cfg["downloadDir"])
	}
	if _, ok := cfg["cookies"]; ok {
		t.Fatalf("cookies should be removed from config: %v", cfg["cookies"])
	}
	cfgPath := filepath.Join(filepath.Dir(data), "config.toml")
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("config perms too open: %v", info.Mode())
	}
}

func TestSongB64RoundTrip(t *testing.T) {
	s := &util.Song{Song: model.Song{ID: "x", Name: "n", Source: "qq"}}
	b64, err := util.EncodeSongB64(s)
	if err != nil {
		t.Fatal(err)
	}
	// also accept std encoding
	raw, _ := base64.RawURLEncoding.DecodeString(b64)
	padded := base64.URLEncoding.EncodeToString(raw)
	got, err := util.DecodeSongB64(padded)
	if err != nil || got.ID != "x" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestStreamOggFallsBackToMP3Quality(t *testing.T) {
	var tried []string
	oggUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write([]byte("OggS-fake"))
	}))
	t.Cleanup(oggUp.Close)
	mp3Up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		_, _ = w.Write([]byte("ID3-fake-mp3"))
	}))
	t.Cleanup(mp3Up.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: oggUp.URL + "/O801song.ogg", Ext: "ogg"}, nil
		},
		URLWithQualityFn: func(song *model.Song, quality string) (*provider.URLResult, error) {
			tried = append(tried, quality)
			if quality == "high" {
				return &provider.URLResult{URL: mp3Up.URL + "/M800song.mp3", Ext: "mp3"}, nil
			}
			return nil, fmt.Errorf("unavailable")
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake))
	song := util.Song{Song: model.Song{ID: "1", Name: "n", Artist: "a", Source: "qq"}}
	b64, err := util.EncodeSongB64(&song)
	if err != nil {
		t.Fatal(err)
	}
	rr := doReq(t, srv.Handler(), "GET", "/api/stream?s="+b64+"&token="+token, "", nil)
	if rr.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	ct := rr.Header().Get("Content-Type")
	if !strings.Contains(ct, "audio/mpeg") && !strings.Contains(ct, "mpeg") {
		t.Fatalf("Content-Type=%q body=%q tried=%v", ct, rr.Body.String(), tried)
	}
	if rr.Body.String() != "ID3-fake-mp3" {
		t.Fatalf("body=%q", rr.Body.String())
	}
	if len(tried) == 0 || tried[0] != "high" {
		t.Fatalf("expected quality fallback, tried=%v", tried)
	}
}

func TestPlatformsDefaultEnabledAndUnsupportedEmpty(t *testing.T) {
	bili := &provider.Fake{
		IDVal: "bilibili", NameVal: "B站",
		CapsVal: provider.Caps{Search: true, Lyrics: true, URL: true, Download: true},
	}
	apple := &provider.Fake{
		IDVal: "apple", NameVal: "Apple Music",
		CapsVal: provider.Caps{Search: true, Lyrics: true, URL: true, Download: true, Album: true},
	}
	migu := &provider.Fake{
		IDVal: "migu", NameVal: "咪咕",
		CapsVal: provider.Caps{Search: true, Toplist: true, Lyrics: true, URL: true, Download: true, Playlist: true},
	}
	soda := &provider.Fake{IDVal: "soda", NameVal: "汽水", CapsVal: provider.Caps{Search: true}}
	srv, token, _ := newTestServer(t, provider.NewRegistry(bili, apple, migu, soda))
	h := srv.Handler()

	rr := doReq(t, h, "GET", "/api/platforms", token, nil)
	if rr.Code != 200 {
		t.Fatalf("platforms %d %s", rr.Code, rr.Body.String())
	}
	var infos []provider.Info
	if err := json.Unmarshal(rr.Body.Bytes(), &infos); err != nil {
		t.Fatal(err)
	}
	byID := map[string]provider.Info{}
	for _, inf := range infos {
		byID[inf.ID] = inf
	}
	// Every source is on until the user unticks it (no source is off by default since P3).
	for _, id := range []string{"bilibili", "apple", "migu", "soda"} {
		if !byID[id].DefaultEnabled {
			t.Fatalf("%s should defaultEnabled=true", id)
		}
	}
	if byID["bilibili"].Caps.Playlist {
		t.Fatal("bilibili playlist cap should be false")
	}

	rr = doReq(t, h, "GET", "/api/playlists/recommend?platform=bilibili", token, nil)
	if rr.Code != 200 {
		t.Fatalf("bili recommend want 200, got %d %s", rr.Code, rr.Body.String())
	}
	if strings.TrimSpace(rr.Body.String()) != "[]" {
		t.Fatalf("bili recommend body=%s", rr.Body.String())
	}

	rr = doReq(t, h, "GET", "/api/playlists/recommend?platform=migu", token, nil)
	if rr.Code != 200 {
		t.Fatalf("migu recommend want 200, got %d %s", rr.Code, rr.Body.String())
	}
	if strings.TrimSpace(rr.Body.String()) != "[]" {
		t.Fatalf("migu recommend body=%s", rr.Body.String())
	}
}

func TestStreamOggWithoutFallbackReturns415OrTranscodes(t *testing.T) {
	oggUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Minimal invalid ogg — ffmpeg may fail; we still exercise the path.
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write([]byte("not-really-ogg"))
	}))
	t.Cleanup(oggUp.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: oggUp.URL + "/track.ogg", Ext: "ogg"}, nil
		},
		URLWithQualityFn: func(song *model.Song, quality string) (*provider.URLResult, error) {
			return nil, fmt.Errorf("no alt")
		},
	}
	srv, token, _ := newTestServer(t, provider.NewRegistry(fake))
	song := util.Song{Song: model.Song{ID: "ogg-only", Name: "n", Artist: "a", Source: "qq"}}
	b64, _ := util.EncodeSongB64(&song)
	rr := doReq(t, srv.Handler(), "GET", "/api/stream?s="+b64+"&token="+token, "", nil)
	// Either 415 (no ffmpeg) or 502 (ffmpeg present but transcode fails on garbage).
	if rr.Code != 415 && rr.Code != 502 {
		t.Fatalf("want 415 or 502, got %d body=%s", rr.Code, rr.Body.String())
	}
	if rr.Code == 415 && !strings.Contains(rr.Body.String(), "ogg") && !strings.Contains(rr.Body.String(), "WebKit") {
		t.Fatalf("415 body should mention format: %s", rr.Body.String())
	}
}
