package api_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func copyTo(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Dir(to), 0o755)
	if err := os.WriteFile(to, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

type localStatus struct {
	Folders  []string `json:"folders"`
	Count    int      `json:"count"`
	Scanning bool     `json:"scanning"`
}

func TestLocalLibraryEndToEnd(t *testing.T) {
	other := &provider.Fake{IDVal: "e2ea", NameVal: "A",
		SearchFn: func(q string, page, size int) ([]model.Song, bool, error) {
			return []model.Song{{ID: "a1", Name: "晴天", Artist: "周杰伦", Duration: 3, Source: "e2ea"}}, false, nil
		}}
	srv, token, _ := newTestServer(t, provider.NewRegistry(other))
	h := srv.Handler()
	lib := t.TempDir()
	copyTo(t, "../local/testdata/tagged.mp3", filepath.Join(lib, "a.mp3"))
	copyTo(t, "../local/testdata/tagged.m4a", filepath.Join(lib, "sub", "b.m4a"))
	copyTo(t, "../local/testdata/cbr.mp3", filepath.Join(lib, "陈奕迅 - 十年.mp3"))

	// No folders: no local source, scan refused.
	if rr := doReq(t, h, "POST", "/api/local/scan", token, nil); rr.Code != 400 {
		t.Fatalf("scan without folders %d", rr.Code)
	}
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"localFolders": []string{"relative/dir"}}); rr.Code != 400 {
		t.Fatalf("relative folder accepted: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"localFolders": []string{filepath.Join(lib, "nope")}}); rr.Code != 400 {
		t.Fatalf("missing folder accepted: %d", rr.Code)
	}
	rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"localFolders": []string{lib, lib + "/"}})
	if rr.Code != 200 {
		t.Fatalf("put folders %d %s", rr.Code, rr.Body.String())
	}
	var cfg struct {
		LocalFolders  []string `json:"localFolders"`
		PlatformOrder []string `json:"platformOrder"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &cfg)
	if len(cfg.LocalFolders) != 1 || len(cfg.PlatformOrder) != 2 || cfg.PlatformOrder[0] != "local" {
		t.Fatalf("folders deduped and local first: %+v", cfg)
	}
	var st localStatus
	for i := 0; i < 100; i++ {
		_ = json.Unmarshal(doReq(t, h, "GET", "/api/local", token, nil).Body.Bytes(), &st)
		if !st.Scanning && st.Count == 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.Count != 3 || len(st.Folders) != 1 {
		t.Fatalf("status %+v", st)
	}
	var plats []provider.Info
	_ = json.Unmarshal(doReq(t, h, "GET", "/api/platforms", token, nil).Body.Bytes(), &plats)
	if len(plats) != 2 || plats[1].ID != "local" || plats[1].Name != "本地音乐" || plats[1].Caps.Download { // priority lives in platformOrder
		t.Fatalf("platforms %+v", plats)
	}

	// Search merges the local copy with the same song elsewhere.
	rr = doReq(t, h, "GET", "/api/search?q=晴天&platforms=local,e2ea", token, nil)
	var res struct {
		Results []struct {
			Platform string `json:"platform"`
			Songs    []struct {
				ID, Name, Cover, Source string
			} `json:"songs"`
		} `json:"results"`
		Rank struct {
			Groups [][]int `json:"groups"`
		} `json:"rank"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	var localSong struct{ ID, Name, Cover, Source string }
	for _, r := range res.Results {
		if r.Platform == "local" && len(r.Songs) == 2 {
			localSong = r.Songs[0]
		}
	}
	if localSong.ID == "" || localSong.Cover != "otlocal:cover/"+localSong.ID {
		t.Fatalf("local results %s", rr.Body.String())
	}
	merged := false
	for _, g := range res.Rank.Groups {
		if len(g) == 3 {
			merged = true
		}
	}
	if !merged {
		t.Fatalf("local and e2ea 晴天 should merge into one group: %s", rr.Body.String())
	}

	// Play from disk with ranges; cover; library list.
	b, _ := json.Marshal(map[string]any{"id": localSong.ID, "source": "local", "name": "晴天"})
	s := base64.RawURLEncoding.EncodeToString(b)
	req := doReqHeader(t, h, "GET", "/api/stream?s="+s+"&token="+token, map[string]string{"Range": "bytes=0-3"})
	if req.Code != 206 || req.Body.Len() != 4 {
		t.Fatalf("stream %d %d %v", req.Code, req.Body.Len(), req.Header())
	}
	if rr := doReq(t, h, "GET", "/api/local/cover/"+localSong.ID, token, nil); rr.Code != 200 || rr.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("cover %d %v", rr.Code, rr.Header())
	}
	var list struct {
		Songs []model.Song `json:"songs"`
		Total int          `json:"total"`
	}
	_ = json.Unmarshal(doReq(t, h, "GET", "/api/local/tracks?q=十年", token, nil).Body.Bytes(), &list)
	if list.Total != 1 || list.Songs[0].Artist != "陈奕迅" {
		t.Fatalf("tracks %+v", list)
	}
	// Local songs are not downloaded.
	if rr := doReq(t, h, "POST", "/api/downloads", token, map[string]any{"song": map[string]any{"id": localSong.ID, "source": "local", "name": "晴天"}}); rr.Code != 400 {
		t.Fatalf("download of a local song %d %s", rr.Code, rr.Body.String())
	}

	// Taking the folder out removes the source and its tracks.
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"localFolders": []string{}}); rr.Code != 200 {
		t.Fatalf("clear folders %d", rr.Code)
	}
	for i := 0; i < 100; i++ {
		_ = json.Unmarshal(doReq(t, h, "GET", "/api/local", token, nil).Body.Bytes(), &st)
		if !st.Scanning && st.Count == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = json.Unmarshal(doReq(t, h, "GET", "/api/platforms", token, nil).Body.Bytes(), &plats)
	if st.Count != 0 || len(plats) != 1 {
		t.Fatalf("after removing the folder: %+v %+v", st, plats)
	}
}

func doReqHeader(t *testing.T, h http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// A restart with folders already in config.toml registers the source and scans without being asked.
func TestLocalLibraryAtStartup(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "music")
	copyTo(t, "../local/testdata/tagged.flac", filepath.Join(lib, "x.flac"))
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte("downloadDir = \""+filepath.Join(dir, "dl")+"\"\nlocalFolders = [\""+lib+"\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := api.New(api.Options{Token: "tk", Config: cfg, DataDir: filepath.Join(dir, "data"), Registry: provider.NewRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	h := srv.Handler()
	var st localStatus
	for i := 0; i < 100; i++ {
		_ = json.Unmarshal(doReq(t, h, "GET", "/api/local", "tk", nil).Body.Bytes(), &st)
		if !st.Scanning && st.Count == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var plats []provider.Info
	_ = json.Unmarshal(doReq(t, h, "GET", "/api/platforms", "tk", nil).Body.Bytes(), &plats)
	if st.Count != 1 || len(plats) != 1 || plats[0].ID != "local" {
		t.Fatalf("startup: %+v %+v", st, plats)
	}
}
