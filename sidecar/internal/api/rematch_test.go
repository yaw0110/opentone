package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func pauseFill(t *testing.T, srv *Server) {
	t.Helper()
	srv.bgCancel()
	srv.bgWG.Wait()
	srv.bgCtx, srv.bgCancel = context.WithCancel(context.Background())
}

func songRaw(id, name string) json.RawMessage {
	b, err := json.Marshal(map[string]string{"id": id, "source": "qq", "name": name, "artist": "A"})
	if err != nil {
		panic(err)
	}
	return b
}

func postRematch(t *testing.T, srv *Server, keys []string) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{"keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/source-maps/rematch", bytes.NewReader(body))
	rr := httptest.NewRecorder()
	srv.handleRematch(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("rematch %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Queued int `json:"queued"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Queued
}

func getRematch(t *testing.T, srv *Server) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/source-maps/rematch", nil)
	rr := httptest.NewRecorder()
	srv.handleRematch(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Pending int    `json:"pending"`
		Running string `json:"running"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Pending, out.Running
}

func newRematchServer(t *testing.T, search func(string, int, int) ([]model.Song, bool, error)) *Server {
	t.Helper()
	dir := t.TempDir()
	srv, err := New(Options{
		Token:   "t",
		Config:  filepath.Join(dir, "config.toml"),
		DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(
			&provider.Fake{IDVal: "qq", NameVal: "QQ"},
			&provider.Fake{IDVal: "kuwo", NameVal: "Kuwo", SearchFn: search},
		),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	pauseFill(t, srv)
	return srv
}

func TestRematchEmptyKeysExpandsEveryState(t *testing.T) {
	srv := newRematchServer(t, func(string, int, int) ([]model.Song, bool, error) {
		return nil, false, nil
	})
	req := httptest.NewRequest(http.MethodPost, "/api/source-maps/rematch", stringsReader(`{"keys":[]}`))
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated route %d, want 401 (404 means the route is missing)", rr.Code)
	}
	if n := postRematch(t, srv, []string{}); n != 0 {
		t.Fatalf("empty library queued %d", n)
	}
	to := songRaw("x", "X")
	if _, err := srv.db.UpsertSourceMapPending([]json.RawMessage{songRaw("p", "P")}); err != nil {
		t.Fatal(err)
	}
	if err := srv.db.UpsertSourceMapTrial(songRaw("t", "T"), to, 1); err != nil {
		t.Fatal(err)
	}
	if err := srv.db.UpsertSourceMap(songRaw("m", "M"), to, "user"); err != nil {
		t.Fatal(err)
	}
	if n := postRematch(t, srv, []string{}); n != 3 {
		t.Fatalf("expand queued %d", n)
	}
	if n := postRematch(t, srv, []string{}); n != 0 {
		t.Fatalf("second expand queued %d", n)
	}
	if n := postRematch(t, srv, []string{"nope", "qq:p"}); n != 0 {
		t.Fatalf("unknown and duplicate queued %d", n)
	}
	pending, running := getRematch(t, srv)
	if pending != 3 || running != "" {
		t.Fatalf("status pending=%d running=%q", pending, running)
	}
}

func TestRematchBeforeAutofillAndSkipsFreshCache(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := newRematchServer(t, func(q string, _, _ int) ([]model.Song, bool, error) {
		mu.Lock()
		queries = append(queries, q)
		mu.Unlock()
		return nil, false, nil
	})
	if _, err := srv.db.UpsertSourceMapPending([]json.RawMessage{songRaw("alpha", "Alpha")}); err != nil {
		t.Fatal(err)
	}
	if err := srv.db.UpsertSourceMap(songRaw("beta", "Beta"), songRaw("alt", "Alt"), "user"); err != nil {
		t.Fatal(err)
	}
	// Fresh candidates: an auto-fill would skip Beta, and a non-refresh match would not search.
	if err := srv.db.PutMatchCandidates("qq:beta", []byte("[]"), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if n := postRematch(t, srv, []string{"qq:beta"}); n != 1 {
		t.Fatalf("queued %d", n)
	}
	if !srv.fillOnce() {
		t.Fatal("rematch did not run")
	}
	mu.Lock()
	got := append([]string(nil), queries...)
	mu.Unlock()
	if len(got) == 0 || !strings.Contains(got[0], "Beta") {
		t.Fatalf("first search %q, want Beta (refresh ahead of the pending autofill)", got)
	}
	for _, q := range got {
		if strings.Contains(q, "Alpha") {
			t.Fatalf("autofill ran before rematch: %q", got)
		}
	}
	queries = nil
	if !srv.fillOnce() {
		t.Fatal("autofill did not run after the queue")
	}
	mu.Lock()
	got = append([]string(nil), queries...)
	mu.Unlock()
	if len(got) == 0 || !strings.Contains(got[0], "Alpha") {
		t.Fatalf("autofill search %q", got)
	}
}

func TestRematchDedupDoesNotTakeForegroundSlot(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	srv := newRematchServer(t, func(string, int, int) ([]model.Song, bool, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return nil, false, nil
	})
	if _, err := srv.db.UpsertSourceMapPending([]json.RawMessage{songRaw("1", "One"), songRaw("2", "Two")}); err != nil {
		t.Fatal(err)
	}
	if n := postRematch(t, srv, []string{"qq:1", "qq:1"}); n != 1 {
		t.Fatalf("dedup in one request queued %d", n)
	}
	if n := postRematch(t, srv, []string{"qq:1"}); n != 0 {
		t.Fatalf("queued duplicate %d", n)
	}
	done := make(chan struct{})
	go func() {
		srv.fillOnce()
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		free()
		t.Fatal("rematch did not start matching")
	}
	srv.matchSem = make(chan struct{}, 1)
	select {
	case srv.matchSem <- struct{}{}:
		<-srv.matchSem
	case <-time.After(200 * time.Millisecond):
		free()
		t.Fatal("foreground slot not available while rematch is matching")
	}
	select {
	case srv.bgSem <- struct{}{}:
		free()
		t.Fatal("background semaphore should be held")
	default:
	}
	if n := postRematch(t, srv, []string{"qq:1"}); n != 0 {
		t.Fatalf("queued while running %d", n)
	}
	pending, running := getRematch(t, srv)
	if pending != 0 || running != "qq:1" {
		t.Fatalf("while running pending=%d running=%q", pending, running)
	}
	if n := postRematch(t, srv, []string{"qq:2"}); n != 1 {
		t.Fatalf("second key queued %d", n)
	}
	pending, running = getRematch(t, srv)
	if pending != 1 || running != "qq:1" {
		t.Fatalf("after second key pending=%d running=%q", pending, running)
	}
	free()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("rematch did not finish")
	}
	pending, running = getRematch(t, srv)
	if pending != 1 || running != "" {
		t.Fatalf("after finish pending=%d running=%q", pending, running)
	}
}

func stringsReader(s string) *bytes.Reader { return bytes.NewReader([]byte(s)) }
