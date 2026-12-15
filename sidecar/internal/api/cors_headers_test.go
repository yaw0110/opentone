package api_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// preflightAllowed sends a browser-style preflight and returns the lower-cased
// set of request headers the server says it accepts.
func preflightAllowed(t *testing.T, origin string, asked []string) map[string]bool {
	t.Helper()
	srv, _, _ := newTestServer(t, nil)
	req := httptest.NewRequest(http.MethodOptions, "/api/library/playlists", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", strings.ToLower(strings.Join(asked, ",")))
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("preflight status %d", rr.Code)
	}
	got := map[string]bool{}
	for _, h := range strings.Split(rr.Header().Get("Access-Control-Allow-Headers"), ",") {
		got[strings.ToLower(strings.TrimSpace(h))] = true
	}
	return got
}

// D-42: the front end sends X-OpenTone-Session / X-OpenTone-Actor on playlist
// writes; a preflight that does not allow them makes the browser drop the call.
func TestCORSPreflightAllowsEveryCustomHeaderTheFrontendSends(t *testing.T) {
	asked := []string{"content-type", "x-token", "x-opentone-session", "x-opentone-actor"}
	for _, origin := range []string{"http://localhost:1420", "tauri://localhost", "http://tauri.localhost"} {
		got := preflightAllowed(t, origin, asked)
		for _, h := range asked {
			if !got[h] {
				t.Errorf("origin %s: preflight does not allow %q (allowed: %v)", origin, h, got)
			}
		}
	}
}

// Every X-* header name written anywhere in app/src must be allowed, so a new
// custom header cannot be added to the front end without the CORS list.
func TestCORSAllowsEveryXHeaderMentionedInFrontendSource(t *testing.T) {
	root := filepath.Join("..", "..", "..", "app", "src")
	re := regexp.MustCompile(`["'](X-[A-Za-z0-9-]+)["']`)
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(p, ".ts") && !strings.HasSuffix(p, ".vue") {
			return nil
		}
		if strings.Contains(p, ".test.") || strings.Contains(p, ".spec.") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			found[strings.ToLower(m[1])] = true
		}
		return nil
	})
	if err != nil {
		t.Skipf("front end source not available: %v", err)
	}
	if len(found) == 0 {
		t.Fatal("found no X-* headers in app/src; the scan is broken")
	}
	var asked []string
	for h := range found {
		asked = append(asked, h)
	}
	got := preflightAllowed(t, "http://localhost:1420", asked)
	for _, h := range asked {
		if !got[h] {
			t.Errorf("front end sends %q but the preflight does not allow it", h)
		}
	}
}
