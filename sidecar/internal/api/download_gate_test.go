package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func gateServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	srv, err := New(Options{
		Token:   "t",
		Config:  filepath.Join(dir, "config.toml"),
		DataDir: filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(
			&provider.Fake{IDVal: "qq", NameVal: "QQ"},
			&provider.Fake{IDVal: "kuwo", NameVal: "Kuwo"},
		),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	return srv
}

func gateDo(t *testing.T, srv *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("X-Token", "t")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr
}

func songBody(id, source string, playable *bool) map[string]any {
	m := map[string]any{"id": id, "name": id, "artist": "A", "source": source}
	if playable != nil {
		m["playable"] = *playable
	}
	return m
}

func boolPtr(v bool) *bool { return &v }

func downloadIDs(t *testing.T, srv *Server) []string {
	t.Helper()
	rr := gateDo(t, srv, http.MethodGet, "/api/downloads", nil)
	if rr.Code != 200 {
		t.Fatalf("list %d %s", rr.Code, rr.Body.String())
	}
	var tasks []struct {
		Song struct {
			ID string `json:"id"`
		} `json:"song"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &tasks); err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(tasks))
	for i, task := range tasks {
		out[i] = task.Song.ID
	}
	return out
}

func pendingKeys(t *testing.T, srv *Server) []string {
	t.Helper()
	rr := gateDo(t, srv, http.MethodGet, "/api/source-maps", nil)
	if rr.Code != 200 {
		t.Fatalf("maps %d %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Pending []struct {
			FromKey string `json:"fromKey"`
		} `json:"pending"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(body.Pending))
	for i, p := range body.Pending {
		out[i] = p.FromKey
	}
	return out
}

func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// D-25: a direct POST of an unplayable song with no confirmed map must be refused.
func TestDownloadMappingGate(t *testing.T) {
	t.Run("unplayable without map", func(t *testing.T) {
		srv := gateServer(t)
		song := songBody("vip", "qq", boolPtr(false))
		rr := gateDo(t, srv, http.MethodPost, "/api/downloads", map[string]any{"song": song})
		if rr.Code != http.StatusConflict {
			t.Fatalf("status %d %s", rr.Code, rr.Body.String())
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body.Error != "mapping_required" {
			t.Fatalf("body %s", rr.Body.String())
		}
		if ids := downloadIDs(t, srv); len(ids) != 0 {
			t.Fatalf("queued %v", ids)
		}
		if !has(pendingKeys(t, srv), "qq:vip") {
			t.Fatalf("pending %v", pendingKeys(t, srv))
		}
	})

	t.Run("confirmed map replaces the song", func(t *testing.T) {
		srv := gateServer(t)
		from := songBody("vip", "qq", boolPtr(false))
		to := songBody("ok", "kuwo", boolPtr(true))
		if rr := gateDo(t, srv, http.MethodPut, "/api/source-maps", map[string]any{"from": from, "to": to}); rr.Code != http.StatusNoContent {
			t.Fatalf("map %d %s", rr.Code, rr.Body.String())
		}
		rr := gateDo(t, srv, http.MethodPost, "/api/downloads", map[string]any{"song": from})
		if rr.Code != 200 {
			t.Fatalf("status %d %s", rr.Code, rr.Body.String())
		}
		ids := downloadIDs(t, srv)
		if !has(ids, "ok") || has(ids, "vip") {
			t.Fatalf("ids %v", ids)
		}
	})

	t.Run("trial is not a confirmed map", func(t *testing.T) {
		srv := gateServer(t)
		from := songBody("vip", "qq", boolPtr(false))
		to := songBody("trial", "kuwo", boolPtr(true))
		fromRaw, _ := json.Marshal(from)
		toRaw, _ := json.Marshal(to)
		if err := srv.db.UpsertSourceMapTrial(fromRaw, toRaw, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		rr := gateDo(t, srv, http.MethodPost, "/api/downloads", map[string]any{"song": from})
		if rr.Code != http.StatusConflict {
			t.Fatalf("status %d %s", rr.Code, rr.Body.String())
		}
		if ids := downloadIDs(t, srv); len(ids) != 0 {
			t.Fatalf("trial was downloaded %v", ids)
		}
		if !has(pendingKeys(t, srv), "qq:vip") {
			t.Fatalf("pending %v", pendingKeys(t, srv))
		}
	})

	t.Run("unplayable map target is refused", func(t *testing.T) {
		srv := gateServer(t)
		from := songBody("vip", "qq", boolPtr(false))
		to := songBody("nope", "kuwo", boolPtr(false))
		if rr := gateDo(t, srv, http.MethodPut, "/api/source-maps", map[string]any{"from": from, "to": to}); rr.Code != http.StatusNoContent {
			t.Fatalf("map %d %s", rr.Code, rr.Body.String())
		}
		rr := gateDo(t, srv, http.MethodPost, "/api/downloads", map[string]any{"song": from})
		if rr.Code != http.StatusConflict {
			t.Fatalf("status %d %s", rr.Code, rr.Body.String())
		}
		if ids := downloadIDs(t, srv); len(ids) != 0 {
			t.Fatalf("queued %v", ids)
		}
		if has(pendingKeys(t, srv), "qq:vip") {
			t.Fatal("a confirmed map should not also be pending")
		}
	})

	t.Run("omitted playable is accepted", func(t *testing.T) {
		srv := gateServer(t)
		song := songBody("plain", "qq", nil)
		rr := gateDo(t, srv, http.MethodPost, "/api/downloads", map[string]any{"song": song})
		if rr.Code != 200 {
			t.Fatalf("status %d %s", rr.Code, rr.Body.String())
		}
		if ids := downloadIDs(t, srv); !has(ids, "plain") {
			t.Fatalf("ids %v", ids)
		}
	})
}
