package api_test

import (
	"encoding/json"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func TestUserDataEndpoints(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	h := srv.Handler()
	song := map[string]any{"id": "1", "source": "qq", "name": "晴天"}

	if rr := doReq(t, h, "GET", "/api/library", "", nil); rr.Code != 401 {
		t.Fatalf("library needs token, got %d", rr.Code)
	}
	if rr := doReq(t, h, "GET", "/api/library", token, nil); rr.Code != 200 || rr.Body.String() != "[]\n" {
		t.Fatalf("empty library: %d %q", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "POST", "/api/library/playlists", token, map[string]any{
		"id": "default", "name": "我的歌单", "createdAt": 0, "songs": []any{song},
	}); rr.Code != 200 {
		t.Fatalf("create playlist: %d %s", rr.Code, rr.Body.String())
	}
	rr := doReq(t, h, "GET", "/api/library", token, nil)
	var got []struct {
		Name  string           `json:"name"`
		Songs []map[string]any `json:"songs"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || len(got) != 1 || got[0].Songs[0]["name"] != "晴天" {
		t.Fatalf("library round trip: %s", rr.Body.String())
	}

	for i := 0; i < 2; i++ {
		if rr := doReq(t, h, "POST", "/api/history", token, map[string]any{"song": song}); rr.Code != 204 {
			t.Fatalf("add play: %d %s", rr.Code, rr.Body.String())
		}
	}
	rr = doReq(t, h, "GET", "/api/history", token, nil)
	var hist []struct {
		Plays int `json:"plays"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &hist); err != nil || len(hist) != 1 || hist[0].Plays != 2 {
		t.Fatalf("history: %s", rr.Body.String())
	}
	if rr := doReq(t, h, "DELETE", "/api/history", token, nil); rr.Code != 204 {
		t.Fatalf("clear history: %d", rr.Code)
	}

	if rr := doReq(t, h, "GET", "/api/state/player", token, nil); rr.Body.String() != "null" {
		t.Fatalf("unset state: %q", rr.Body.String())
	}
	if rr := doReq(t, h, "PUT", "/api/state/player", token, map[string]any{"volume": 0.5}); rr.Code != 204 {
		t.Fatalf("put state: %d", rr.Code)
	}
	if rr := doReq(t, h, "GET", "/api/state/player", token, nil); rr.Body.String() != `{"volume":0.5}` {
		t.Fatalf("state: %q", rr.Body.String())
	}
	if rr := doReq(t, h, "GET", "/api/state/Bad.Key", token, nil); rr.Code != 400 {
		t.Fatalf("bad key: %d", rr.Code)
	}

	if rr := doReq(t, h, "POST", "/api/downloads/nope/notified", token, map[string]string{"status": "done"}); rr.Code != 409 {
		t.Fatalf("notified unknown task: %d", rr.Code)
	}

	alt := map[string]any{"id": "9", "source": "kuwo", "name": "晴天"}
	if rr := doReq(t, h, "POST", "/api/source-maps/pending", token, map[string]any{"songs": []any{song}}); rr.Code != 200 {
		t.Fatalf("pending: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "PUT", "/api/source-maps", token, map[string]any{"from": song, "to": alt}); rr.Code != 204 {
		t.Fatalf("confirm map: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(t, h, "GET", "/api/source-maps", token, nil)
	var maps struct {
		Maps    []map[string]any `json:"maps"`
		Pending []map[string]any `json:"pending"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &maps); err != nil || len(maps.Maps) != 1 || len(maps.Pending) != 0 {
		t.Fatalf("source-maps: %s", rr.Body.String())
	}
	if rr := doReq(t, h, "DELETE", "/api/source-maps?key=qq:1", token, nil); rr.Code != 204 {
		t.Fatalf("delete map: %d", rr.Code)
	}
}

// PUT /api/config keeps the fields the body leaves out.
func TestConfigPutPartial(t *testing.T) {
	srv, token, _ := newTestServer(t, provider.NewRegistry())
	h := srv.Handler()
	doReq(t, h, "PUT", "/api/config", token, map[string]any{"downloadFormat": "original", "mp3Bitrate": 192, "writeLrc": false, "platforms": []string{"qq"}})
	rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{"platformOrder": []string{"kugou", "qq"}})
	var got struct {
		DownloadFormat string   `json:"downloadFormat"`
		Mp3Bitrate     int      `json:"mp3Bitrate"`
		WriteLrc       bool     `json:"writeLrc"`
		Platforms      []string `json:"platforms"`
		PlatformOrder  []string `json:"platformOrder"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if got.DownloadFormat != "original" || got.Mp3Bitrate != 192 || got.WriteLrc || len(got.Platforms) != 1 || len(got.PlatformOrder) != 2 {
		t.Fatalf("partial put lost fields: %+v", got)
	}
}
