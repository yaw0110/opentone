package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/transcode"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// Every route needs the main token (s.auth) or, for /api/tools*, the token or the
// external agent credential (s.toolAuth). Only /healthz and /mcp (which checks its
// own credential) are registered bare. A new route without a wrapper fails here.
func TestEveryRouteIsAuthenticated(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	route := regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)",\s*(.*)$`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			m := route.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			n++
			path, handler := m[1], m[2]
			if path == "/healthz" || path == "/mcp" {
				continue
			}
			if !strings.HasPrefix(handler, "s.auth(") && !strings.HasPrefix(handler, "s.toolAuth(") {
				t.Errorf("%s:%d %s is registered without s.auth / s.toolAuth", f, i+1, path)
			}
		}
	}
	if n < 40 {
		t.Fatalf("found only %d routes; the pattern no longer matches how routes are registered", n)
	}
}

func TestRoutesRejectMissingToken(t *testing.T) {
	srv, _, _ := newServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	h := srv.Handler()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/platforms"}, {"GET", "/api/search?q=x"}, {"POST", "/api/downloads"},
		{"POST", "/api/downloads/x/retry"}, {"POST", "/api/exports"}, {"GET", "/api/config"},
		{"GET", "/api/library"}, {"GET", "/api/source-maps"}, {"GET", "/api/rules"},
		{"GET", "/api/tools"}, {"GET", "/api/agent/sessions"}, {"GET", "/api/state/x"},
		// the settings import is the app's alone: no route may be left open to it by accident (D-51)
		{"POST", "/api/setup/inspect"}, {"POST", "/api/setup/apply"},
		// listing a service's model names uses its key on the app's behalf: the app's token only
		{"POST", "/api/agent/models"},
		// the model form's catalogue and local detection are the app's alone too (O1c)
		{"GET", "/api/agent/presets"}, {"GET", "/api/agent/presets/deepseek"}, {"GET", "/api/agent/detect"},
	} {
		if rr := doReq(t, h, c.method, c.path, "", nil); rr.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: %d", c.method, c.path, rr.Code)
		}
	}
	if rr := doReq(t, h, "GET", "/healthz", "", nil); rr.Code != 200 {
		t.Fatalf("healthz %d", rr.Code)
	}
}

// Downloads and exports are open to everyone: no licence, no feature gate.
func TestDownloadRoutesAreOpen(t *testing.T) {
	reg := provider.NewRegistry(&provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: "http://127.0.0.1:9/nope.mp3", Ext: "mp3"}, nil
		},
	})
	srv, token, _ := newServer(t, reg)
	h := srv.Handler()
	song := map[string]any{"id": "1", "name": "Hello", "artist": "World", "source": "qq"}
	if rr := doReq(t, h, "POST", "/api/downloads", token, map[string]any{"song": song}); rr.Code != 200 {
		t.Fatalf("download %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "POST", "/api/downloads/missing/retry", token, nil); rr.Code != 404 {
		t.Fatalf("retry %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "POST", "/api/exports", token, map[string]any{"format": "nope"}); rr.Code == 402 || rr.Code == 403 {
		t.Fatalf("export gated: %d %s", rr.Code, rr.Body.String())
	}
	for _, p := range []string{"/api/downloads", "/api/exports"} {
		if rr := doReq(t, h, "GET", p, token, nil); rr.Code != 200 {
			t.Fatalf("list %s %d %s", p, rr.Code, rr.Body.String())
		}
	}
	if rr := doReq(t, h, "DELETE", "/api/downloads/nope", token, nil); rr.Code != 404 {
		t.Fatalf("delete %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, "POST", "/api/downloads/nope/notified", token, map[string]string{"status": "done"}); rr.Code == 403 {
		t.Fatalf("notified %s", rr.Body.String())
	}
}

// The saved format is honoured: "original" keeps the source file (there is no
// 128k clamp any more).
func TestDownloadKeepsOriginalFormat(t *testing.T) {
	ffmpeg := transcode.FindFFmpeg()
	if ffmpeg == "" {
		t.Skip("ffmpeg required to synthesize the source audio")
	}
	wav := filepath.Join(t.TempDir(), "tone.wav")
	cmd := exec.Command(ffmpeg, "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=8", "-c:a", "pcm_s16le", wav)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("synth: %v %s", err, out)
	}
	payload, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)
	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "wav"}, nil
		},
	}
	srv, token, data := newServer(t, provider.NewRegistry(fake))
	h := srv.Handler()
	if rr := doReq(t, h, "PUT", "/api/config", token, map[string]any{
		"downloadDir": filepath.Join(data, "Music"), "downloadFormat": "original", "mp3Bitrate": 320,
	}); rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	task := enqueueAndWait(t, h, token, "1")
	if task["status"] != "done" {
		t.Fatalf("task %+v", task)
	}
	if path, _ := task["path"].(string); filepath.Ext(path) != ".wav" {
		t.Fatalf("original should keep wav, path %s", path)
	}
}

func enqueueAndWait(t *testing.T, h http.Handler, token, id string) map[string]any {
	t.Helper()
	rr := doReq(t, h, "POST", "/api/downloads", token, map[string]any{
		"song": map[string]any{"id": id, "name": "Tone" + id, "artist": "Test", "source": "qq", "duration": 8},
	})
	if rr.Code != 200 {
		t.Fatalf("enqueue %d %s", rr.Code, rr.Body.String())
	}
	var enq struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &enq); err != nil || enq.ID == "" {
		t.Fatalf("id: %v %s", err, rr.Body.String())
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rr = doReq(t, h, "GET", "/api/downloads", token, nil)
		var tasks []map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &tasks)
		for _, task := range tasks {
			if task["id"] != enq.ID {
				continue
			}
			if st, _ := task["status"].(string); st == "done" || st == "error" {
				return task
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("download did not finish")
	return nil
}
