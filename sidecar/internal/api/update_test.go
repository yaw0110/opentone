package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/version"
)

type fakeGitHub struct {
	hits atomic.Int32
	mu   sync.Mutex
	tag  string
	code int
}

func (f *fakeGitHub) set(tag string, code int) {
	f.mu.Lock()
	f.tag, f.code = tag, code
	f.mu.Unlock()
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	f.mu.Lock()
	tag, code := f.tag, f.code
	f.mu.Unlock()
	if code != 200 {
		w.WriteHeader(code)
		return
	}
	v := tag[1:]
	fmt.Fprintf(w, `{"tag_name":%q,"name":"OpenTone %s","body":"## 更新内容\n- 修了一些问题","html_url":"https://github.com/yaw0110/opentone/releases/tag/%s",
	"draft":false,"prerelease":false,"published_at":"2026-12-24T08:00:00Z","assets":[
	{"name":"OpenTone_%s_aarch64.app.zip","browser_download_url":"https://github.com/yaw0110/opentone/releases/download/%s/OpenTone_%s_aarch64.app.zip","size":11},
	{"name":"OpenTone_%s_aarch64.dmg","browser_download_url":"https://github.com/yaw0110/opentone/releases/download/%s/OpenTone_%s_aarch64.dmg","size":12},
	{"name":"OpenTone_%s_arm64.apk","browser_download_url":"https://github.com/yaw0110/opentone/releases/download/%s/OpenTone_%s_arm64.apk","size":31}]}`,
		tag, v, tag, v, tag, v, v, tag, v, v, tag, v)
}

type updState struct {
	Current string `json:"current"`
	Auto    bool   `json:"auto"`
	Latest  *struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		Notes   string `json:"notes"`
		Asset   *struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"asset"`
	} `json:"latest"`
	Available bool   `json:"available"`
	Skipped   string `json:"skipped"`
	Notify    bool   `json:"notify"`
	CheckedAt int64  `json:"checkedAt"`
	Error     string `json:"error"`
}

func decodeUpd(t *testing.T, code int, body []byte) updState {
	t.Helper()
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	var st updState
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestUpdateCheckFlow(t *testing.T) {
	srv, tok, _ := newTestServer(t, nil)
	h := srv.Handler()
	gh := &fakeGitHub{}
	gh.set("v99.0.0", 200)
	fake := httptest.NewServer(gh)
	defer fake.Close()
	srv.SetUpdateSourceForTest(fake.URL, "darwin", "arm64")
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	srv.SetNowFunc(func() time.Time { return now })
	call := func(method, path string, body any) updState {
		rr := doReq(t, h, method, path, tok, body)
		return decodeUpd(t, rr.Code, rr.Body.Bytes())
	}

	st := call("GET", "/api/update", nil)
	if st.Current != version.App || !st.Auto || st.Latest != nil || st.Notify || gh.hits.Load() != 0 {
		t.Fatalf("before any check: %+v hits=%d", st, gh.hits.Load())
	}
	st = call("POST", "/api/update/check", map[string]bool{})
	if gh.hits.Load() != 1 || !st.Available || !st.Notify || st.Latest == nil || st.Latest.Version != "99.0.0" {
		t.Fatalf("first auto check: %+v hits=%d", st, gh.hits.Load())
	}
	if st.Latest.Asset == nil || st.Latest.Asset.Name != "OpenTone_99.0.0_aarch64.dmg" {
		t.Fatalf("mac package: %+v", st.Latest.Asset)
	}
	// Not due again for a week: the timer's calls do not reach GitHub.
	now = now.Add(6 * 24 * time.Hour)
	call("POST", "/api/update/check", nil)
	if gh.hits.Load() != 1 {
		t.Fatalf("checked again too soon: %d", gh.hits.Load())
	}
	// The user's button always asks.
	call("POST", "/api/update/check", map[string]bool{"force": true})
	if gh.hits.Load() != 2 {
		t.Fatalf("forced check: %d", gh.hits.Load())
	}
	now = now.Add(2 * 24 * time.Hour) // a week after the last check (the forced one)
	call("POST", "/api/update/check", nil)
	if gh.hits.Load() != 2 {
		t.Fatalf("not due: the forced check counts: %d", gh.hits.Load())
	}
	now = now.Add(5 * 24 * time.Hour)
	call("POST", "/api/update/check", nil)
	if gh.hits.Load() != 3 {
		t.Fatalf("due after a week: %d", gh.hits.Load())
	}

	// Skipping hides the prompt for that version only.
	st = call("POST", "/api/update/skip", map[string]string{"version": "99.0.0"})
	if st.Notify || !st.Available || st.Skipped != "99.0.0" {
		t.Fatalf("after skip: %+v", st)
	}
	gh.set("v99.0.1", 200)
	st = call("POST", "/api/update/check", map[string]bool{"force": true})
	if !st.Notify || st.Latest.Version != "99.0.1" {
		t.Fatalf("a newer version than the skipped one prompts: %+v", st)
	}

	// A failure keeps the last good answer, says why, and is retried after an hour (not a week).
	gh.set("", 500)
	st = call("POST", "/api/update/check", map[string]bool{"force": true})
	if st.Error == "" || st.Latest == nil || st.Latest.Version != "99.0.1" {
		t.Fatalf("failed check: %+v", st)
	}
	hits := gh.hits.Load()
	now = now.Add(30 * time.Minute)
	call("POST", "/api/update/check", nil)
	now = now.Add(31 * time.Minute)
	st = call("POST", "/api/update/check", nil)
	if gh.hits.Load() != hits+1 {
		t.Fatalf("retry after failure: %d → %d", hits, gh.hits.Load())
	}

	// An old release (this build or older) is no news.
	gh.set("v0.0.1", 200)
	st = call("POST", "/api/update/check", map[string]bool{"force": true})
	if st.Error != "" || st.Available || st.Notify {
		t.Fatalf("older release: %+v", st)
	}
}

func TestUpdateCheckOffAndPhone(t *testing.T) {
	srv, tok, _ := newTestServer(t, nil)
	h := srv.Handler()
	gh := &fakeGitHub{}
	gh.set("v99.0.0", 200)
	fake := httptest.NewServer(gh)
	defer fake.Close()
	srv.SetUpdateSourceForTest(fake.URL, "android", "arm64")

	rr := doReq(t, h, "PUT", "/api/config", tok, map[string]any{"checkUpdates": false})
	if rr.Code != 200 {
		t.Fatalf("config %d", rr.Code)
	}
	st := decodeUpd(t, 200, doReq(t, h, "POST", "/api/update/check", tok, nil).Body.Bytes())
	if st.Auto || gh.hits.Load() != 0 || st.Latest != nil {
		t.Fatalf("auto check off still asked: %+v hits=%d", st, gh.hits.Load())
	}
	// Saving other settings keeps the switch off.
	doReq(t, h, "PUT", "/api/config", tok, map[string]any{"autoConfirm": true})
	rr = doReq(t, h, "POST", "/api/update/check", tok, map[string]bool{"force": true})
	st = decodeUpd(t, rr.Code, rr.Body.Bytes())
	if st.Auto || gh.hits.Load() != 1 || st.Latest == nil || st.Latest.Asset == nil || st.Latest.Asset.Name != "OpenTone_99.0.0_arm64.apk" {
		t.Fatalf("manual check on the phone: %+v hits=%d", st, gh.hits.Load())
	}
	if rr := doReq(t, h, "GET", "/api/update", "", nil); rr.Code != 401 {
		t.Fatalf("no token: %d", rr.Code)
	}
}
