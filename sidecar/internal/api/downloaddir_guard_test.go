package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

// D-49: a test server whose config.toml has no downloadDir gets config.DefaultDownloadDir()
// — ~/Music/OpenTone on desktop, derived from os.UserHomeDir(). TestMCPDownloadExists used to
// build one like that and left a 70 KB fake mp3 in the user's real music library.
//
// Two guards, no reliance on the test machine's HOME:
//   - TestTestServerGetsATempDownloadDir asks a server made by the shared helper what its
//     downloadDir is and requires it to be inside the temp dir.
//   - TestEveryTestServerGetsATempDownloadDir scans the test sources, so a newly added
//     server cannot quietly go back to the default directory: it must build its config
//     through newTestConfig(t, dir) (or set downloadDir itself, e.g. a custom config.toml).

// newServerCall matches a server built straight from an Options literal.
var newServerCall = regexp.MustCompile(`New\((?:api\.)?Options\{`)

// funcHead matches the name of a top-level func declaration.
var funcHead = regexp.MustCompile(`^func\s+(?:\([^)]*\)\s*)?(\w+)`)

func TestTestServerGetsATempDownloadDir(t *testing.T) {
	srv, token, data := newTestServer(t, provider.NewRegistry())
	rr := doReq(t, srv.Handler(), "GET", "/api/config", token, nil)
	if rr.Code != 200 {
		t.Fatalf("config %d %s", rr.Code, rr.Body.String())
	}
	var cfg map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(filepath.Dir(data), "downloads")
	if cfg["downloadDir"] != want {
		t.Fatalf("downloadDir = %v, want %s — a test must never download into the default under os.UserHomeDir()", cfg["downloadDir"], want)
	}
}

func TestEveryTestServerGetsATempDownloadDir(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	helpers := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, "_test.go") || name == "downloaddir_guard_test.go" {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, fn := range sourceFuncs(string(raw)) {
			if fn.name == "newTestConfig" && strings.Contains(fn.body, `"downloadDir = "`) {
				helpers++
			}
			if !newServerCall.MatchString(fn.body) {
				continue
			}
			if strings.Contains(fn.body, "newTestConfig(") || strings.Contains(fn.body, "downloadDir") {
				continue
			}
			t.Errorf("%s: %s builds a Server without a temp downloadDir — build its config with newTestConfig(t, dir) (or write downloadDir into config.toml yourself); otherwise the test downloads into ~/Music/OpenTone (D-49)", name, fn.name)
		}
	}
	if helpers == 0 {
		t.Fatal("newTestConfig(t, dir) is gone or no longer sets downloadDir: the shared test helpers must stay safe (D-49)")
	}
}

// sourceFunc is one top-level func of a test file.
type sourceFunc struct{ name, body string }

// sourceFuncs splits Go source on top-level func declarations (gofmt puts the closing brace at column 0).
func sourceFuncs(src string) []sourceFunc {
	var out []sourceFunc
	var cur sourceFunc
	in := false
	for _, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(line, "func ") {
			if in {
				out = append(out, cur)
			}
			in = true
			cur = sourceFunc{name: "?", body: line}
			if m := funcHead.FindStringSubmatch(line); m != nil {
				cur.name = m[1]
			}
			continue
		}
		if !in {
			continue
		}
		cur.body += "\n" + line
		if line == "}" {
			out = append(out, cur)
			in = false
		}
	}
	if in {
		out = append(out, cur)
	}
	return out
}
