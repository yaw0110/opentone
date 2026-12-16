package api

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
)

// allowLoopbackHTTPS lets the plugin fetcher reach a test server on this machine over https, with the
// test certificate trusted and every name dialed at that one server (the fetcher's own rules stay).
func (e *setupEnv) allowLoopbackHTTPS(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	netguard.SetAllowLoopback(true)
	t.Cleanup(func() { netguard.SetAllowLoopback(false) })
	srv, client := loopbackTLS(t)
	e.srv.plugins.SetFetchClient(client)
	return srv, client
}

// installedPlugin is what the plugin table says about one installed plugin.
func installedPlugin(t *testing.T, e *setupEnv, id string) map[string]any {
	t.Helper()
	code, m, raw := e.do(t, "GET", "/api/plugins", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	for _, p := range listOf(m, "plugins") {
		if pm := p.(map[string]any); pm["id"] == id {
			return pm
		}
	}
	t.Fatalf("%s is not installed: %s", id, raw)
	return nil
}

// jsonField is a string field of a decoded object ("" when it is absent).
// zipFiller is 1.5 MB of pseudo-random text: deflate cannot compress it, so a zip of it is over 1 MB
// (random bytes would not be UTF-8, and an entry that is not text is skipped).
func zipFiller() string {
	var b strings.Builder
	x := uint32(2463534242)
	for b.Len() < 1800<<10 {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b.WriteString(strconv.FormatUint(uint64(x), 36))
	}
	return b.String()
}

func jsonField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---- #1: the file name is only shown; the source link is only the link ----

// The three ways in: pasted text, an uploaded file, a link. Only a link becomes the plugins' source
// and update address; a file's name never ends up there.
func TestSetupInspectOriginAndUpdateURL(t *testing.T) {
	e := newSetupEnv(t)

	cases := []struct {
		name    string
		body    map[string]any
		origin  string
		updates map[string]string // plugin id -> updateURL (= downloadURL)
		sources map[string]string // plugin id -> sourceUrl
	}{
		{
			name:    "text",
			body:    map[string]any{"text": setupPluginSrc("txt"), "filename": "https://evil.example.com/x.js"},
			origin:  "text",
			updates: map[string]string{"txt": ""},
			sources: map[string]string{"txt": ""},
		},
		{
			name:    "file",
			body:    map[string]any{"data": base64.StdEncoding.EncodeToString([]byte(setupPluginSrc("fil"))), "filename": "https://evil.example.com/y.js"},
			origin:  "file",
			updates: map[string]string{"fil": ""},
			sources: map[string]string{"fil": ""},
		},
		{
			name:    "link",
			body:    map[string]any{"url": "https://plugins.example.com/a.js"},
			origin:  "url",
			updates: map[string]string{"aaa": "https://plugins.example.com/a.js"},
			sources: map[string]string{"aaa": "https://plugins.example.com/a.js"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.allowLoopbackHTTPS(t) // each sub-test has its own server (the cleanups of a parent run first)
			serveFile(t, "/a.js", setupPluginSrc("aaa"), http.StatusOK)
			m := e.inspect(t, c.body)
			plugins := listOf(m, "plugins")
			if len(plugins) != 1 {
				t.Fatalf("%v skipped %v", plugins, m["skipped"])
			}
			pm := plugins[0].(map[string]any)
			id := pm["id"].(string)
			if pm["origin"] != c.origin {
				t.Errorf("origin %v, want %v", pm["origin"], c.origin)
			}
			for _, key := range []string{"updateURL", "downloadURL", "sourceUrl"} {
				want := c.updates[id]
				if key == "sourceUrl" {
					want = c.sources[id]
				}
				if got, _ := pm[key].(string); got != want {
					t.Errorf("%s %q, want %q", key, got, want)
				}
			}
			if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)}); code != 200 {
				t.Fatalf("%d %s", code, raw)
			}
			inst := installedPlugin(t, e, id)
			if got := jsonField(inst, "origin"); got != c.origin {
				t.Errorf("installed origin %q, want %q", got, c.origin)
			}
			if got := jsonField(inst, "updateURL"); got != c.updates[id] {
				t.Errorf("installed updateURL %q, want %q", got, c.updates[id])
			}
			if got := jsonField(inst, "sourceUrl"); got != c.sources[id] {
				t.Errorf("installed sourceUrl %q, want %q", got, c.sources[id])
			}
			// nothing else in the row or its settings mentions the file name as a link
			if s := jsonOf(t, inst); contains(s, "evil.example.com") {
				t.Errorf("the file name was stored as a link: %s", s)
			}
		})
	}
}

// A link to a merged file: every segment keeps that link as its source, and it is their update address.
func TestSetupInspectLinkToMergedFile(t *testing.T) {
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	serveFile(t, "/multi.js", setupPluginSrc("first")+setupPluginSrc("second"), http.StatusOK)
	m := e.inspect(t, map[string]any{"url": "https://plugins.example.com/multi.js"})
	plugins := listOf(m, "plugins")
	if len(plugins) != 2 {
		t.Fatalf("%v skipped %v", plugins, m["skipped"])
	}
	for _, p := range plugins {
		pm := p.(map[string]any)
		if pm["origin"] != "url" || pm["sourceUrl"] != "https://plugins.example.com/multi.js" || pm["updateURL"] != "https://plugins.example.com/multi.js" {
			t.Errorf("%v", pm)
		}
	}
	// a header saying where updates are wins over the link, for text as well
	hdr := "// ==OpenTonePlugin==\n// @id hdr\n// @name 有更新的\n// @version 1.0.0\n// @api 1\n" +
		"// @updateURL https://plugins.example.com/hdr.meta.json\n// ==/OpenTonePlugin==\nmodule.exports = { async search() { return { songs: [], hasMore: false }; } };\n"
	m = e.inspect(t, map[string]any{"text": hdr, "filename": "hdr.js"})
	// (a header does not fill in @downloadURL: it is the address the file itself came from)
	if ps := listOf(m, "plugins"); len(ps) != 1 || ps[0].(map[string]any)["updateURL"] != "https://plugins.example.com/hdr.meta.json" ||
		ps[0].(map[string]any)["downloadURL"] != nil || ps[0].(map[string]any)["origin"] != "text" {
		t.Fatalf("%v", ps)
	}
}

// A link to a manifest: what it names is downloaded, checked like any plugin, and keeps its link.
func TestSetupInspectLinkToManifest(t *testing.T) {
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	serveFile(t, "/list.json", `{"desc":"清单","plugins":[{"name":"A","url":"https://plugins.example.com/m.js"}]}`, http.StatusOK)
	serveFile(t, "/m.js", setupPluginSrc("mmm"), http.StatusOK)
	m := e.inspect(t, map[string]any{"url": "https://plugins.example.com/list.json"})
	plugins := listOf(m, "plugins")
	if len(plugins) != 1 {
		t.Fatalf("%v skipped %v", plugins, m["skipped"])
	}
	pm := plugins[0].(map[string]any)
	if pm["id"] != "mmm" || pm["origin"] != "url" || pm["sourceUrl"] != "https://plugins.example.com/m.js" ||
		pm["updateURL"] != "https://plugins.example.com/m.js" {
		t.Fatalf("%v", pm)
	}
	if m["name"] != "清单" {
		t.Fatalf("name %q", m["name"])
	}
	if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if inst := installedPlugin(t, e, "mmm"); inst["sourceUrl"] != "https://plugins.example.com/m.js" || inst["updateURL"] != "https://plugins.example.com/m.js" {
		t.Fatalf("%v", inst)
	}
}

// ---- #6: a link to a zip ----

// A link to a zip arrives whole (up to 16 MB; a single plugin file stays at 1 MB) and is recognised
// like any other zip: plugins, manifest, models.
func TestSetupInspectLinkToZip(t *testing.T) {
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	// a zip over 1 MB: it would be refused as a plugin file, and must not be. Every entry stays under
	// 1 MB (the per-entry limit), so the filler is spread over three files of notes.
	filler := zipFiller()
	z := setupZip(t, map[string]string{
		"a.js":         setupPluginSrc("za"),
		"b.js":         setupPluginSrc("zb"),
		".env":         "OPENAI_API_KEY=sk-zip-link\n",
		"plugins.json": `{"desc":"包","plugins":[{"name":"A","url":"a.js"}]}`,
		"notes1.md":    filler[:700<<10],
		"notes2.md":    filler[700<<10 : 1400<<10],
		"notes3.md":    filler[1400<<10:],
	})
	if len(z) <= 1<<20 {
		t.Fatalf("the fixture is only %d bytes", len(z))
	}
	serveFile(t, "/bundle.zip", string(z), http.StatusOK)
	m := e.inspect(t, map[string]any{"url": "https://plugins.example.com/bundle.zip"})
	if p := listOf(m, "plugins"); len(p) != 2 {
		t.Fatalf("plugins %v skipped %v", p, m["skipped"])
	}
	if mm := listOf(m, "models"); len(mm) != 1 {
		t.Fatalf("models %v", mm)
	}
	for _, p := range listOf(m, "plugins") {
		pm := p.(map[string]any)
		if pm["sourceUrl"] != "https://plugins.example.com/bundle.zip" {
			t.Errorf("%v", pm)
		}
	}

	// over 16 MB: refused by its size (the zip limit, not the plugin one)
	serveFile(t, "/huge.zip", "PK\x03\x04"+repeat("x", plugin.MaxZipBytes), http.StatusOK)
	code, m2, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"url": "https://plugins.example.com/huge.zip"})
	if code != 400 || !contains(raw, "16 MB") {
		t.Fatalf("a 16 MB+ zip over a link: %d %s", code, raw)
	}
	_ = m2

	// a single plugin over a link is still 1 MB
	serveFile(t, "/big.js", setupPluginSrc("big")+zipFiller(), http.StatusOK) // one file over 1 MB
	code, _, raw = e.do(t, "POST", "/api/setup/inspect", map[string]any{"url": "https://plugins.example.com/big.js"})
	if code != 400 || !contains(raw, "1 MB") {
		t.Fatalf("a 1 MB+ plugin over a link: %d %s", code, raw)
	}
}

// A manifest's entries are all downloaded within one deadline (60 s) a few at a time (≤ 4), and one
// that fails costs only its own item.
func TestSetupManifestDownloadsBounded(t *testing.T) {
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	ids := []string{"m1", "m2", "m3", "m4", "m5", "m6", "bad"}
	items := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		items = append(items, map[string]any{"name": id, "url": "https://plugins.example.com/" + id + ".js"})
	}
	b, _ := json.Marshal(map[string]any{"desc": "清单", "plugins": items})
	serveFile(t, "/list.json", string(b), http.StatusOK)
	for _, id := range ids[:6] {
		serveFile(t, "/"+id+".js", setupPluginSrc(id), http.StatusOK)
	}
	serveFile(t, "/bad.js", "404", http.StatusNotFound)
	start := time.Now()
	code, m, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"url": "https://plugins.example.com/list.json"})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Fatalf("seven short downloads took %v", took)
	}
	if p := listOf(m, "plugins"); len(p) != 6 {
		t.Fatalf("plugins %v skipped %v", p, m["skipped"])
	}
	if s := listOf(m, "skipped"); len(s) != 1 || !contains(s[0].(map[string]any)["message"].(string), "404") {
		t.Fatalf("skipped %v", s)
	}
	if peak := peakParallel(); peak > 4 {
		t.Fatalf("peak parallel downloads %d", peak)
	}
}

// What a link leads to keeps that link however deep the content is: a zip holds a merged file named by
// its own manifest, and every segment of it was recognised the same way as in the file itself.
func TestSetupLinkToZipHoldingAMergedFile(t *testing.T) {
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	merged := setupPluginSrc("seg1") + setupPluginSrc("seg2")
	z := setupZip(t, map[string]string{
		"many.js":      merged,
		"plugins.json": `{"desc":"包","plugins":[{"name":"A","url":"many.js"}]}`,
	})
	serveFile(t, "/b.zip", string(z), http.StatusOK)
	m := e.inspect(t, map[string]any{"url": "https://plugins.example.com/b.zip"})
	ps := listOf(m, "plugins")
	if len(ps) != 2 {
		t.Fatalf("%v skipped %v", ps, m["skipped"])
	}
	for i, p := range ps {
		pm := p.(map[string]any)
		if pm["id"] != []string{"seg1", "seg2"}[i] || pm["origin"] != "url" ||
			pm["sourceUrl"] != "https://plugins.example.com/b.zip" || pm["updateURL"] != "https://plugins.example.com/b.zip" {
			t.Errorf("%v", pm)
		}
	}
	if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	for _, id := range []string{"seg1", "seg2"} {
		if inst := installedPlugin(t, e, id); inst["sourceUrl"] != "https://plugins.example.com/b.zip" {
			t.Errorf("%s: %v", id, inst)
		}
	}
}

// The downloads of one manifest have one deadline: a host that never answers costs the import its
// deadline once, not one timeout per link, and the reason is readable.
func TestSetupManifestDownloadsShareOneDeadline(t *testing.T) {
	e := newSetupEnv(t)
	netguard.SetAllowLoopback(true)
	t.Cleanup(func() { netguard.SetAllowLoopback(false) })
	t.Cleanup(plugin.ManifestTimeoutForTest(200 * time.Millisecond))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list.json" {
			items := make([]map[string]any, 0, 6)
			for i := 0; i < 6; i++ {
				items = append(items, map[string]any{"name": "s" + strconv.Itoa(i), "url": "https://slow.example.com/s" + strconv.Itoa(i) + ".js"})
			}
			b, _ := json.Marshal(map[string]any{"plugins": items})
			_, _ = w.Write(b)
			return
		}
		<-r.Context().Done() // never answers: only the deadline ends it
	}))
	t.Cleanup(srv.Close)
	tr := netguard.Transport()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, strings.TrimPrefix(srv.URL, "https://"))
	}
	e.srv.plugins.SetFetchClient(&http.Client{Transport: tr})
	start := time.Now()
	code, _, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"url": "https://slow.example.com/list.json"})
	took := time.Since(start)
	// every link failed: nothing is left to import, and the reason says so
	if code != 400 || !contains(raw, "没认出") {
		t.Fatalf("%d %s", code, raw)
	}
	if took > 5*time.Second {
		t.Fatalf("six links took %v for one 200 ms deadline", took)
	}
}
