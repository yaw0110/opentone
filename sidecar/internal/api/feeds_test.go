package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// A subscription address is a secret: it carries this token, which must not show anywhere.
const feedSecret = "tok-9f3c1b7a2d"

const feedURL = "https://plugins.example.com/feed/" + feedSecret + "/plugins.json"

func feedPlugin(id, version, hosts, extra string) string {
	h := ""
	if hosts != "" {
		h = "// @hosts " + hosts + "\n"
	}
	return "// ==OpenTonePlugin==\n// @id " + id + "\n// @name 音源 " + id + "\n// @version " + version + "\n// @api 1\n" + h +
		"// ==/OpenTonePlugin==\nmodule.exports = { async search() { return { songs: [], hasMore: false }; } " + extra + " };\n"
}

func feedManifest(ids ...string) string {
	items := make([]string, 0, len(ids))
	for _, id := range ids {
		items = append(items, `{"name":"`+id+`","url":"https://plugins.example.com/feed/`+feedSecret+`/`+id+`.js"}`)
	}
	return `{"desc":"自用","plugins":[` + strings.Join(items, ",") + `]}`
}

func serveFeed(t *testing.T, plugins map[string]string) {
	t.Helper()
	ids := make([]string, 0, len(plugins))
	for id, src := range plugins {
		ids = append(ids, id)
		serveFile(t, "/feed/"+feedSecret+"/"+id+".js", src, 200)
	}
	serveFile(t, "/feed/"+feedSecret+"/plugins.json", feedManifest(ids...), 200)
}

func feedEnv(t *testing.T) *setupEnv {
	t.Helper()
	e := newSetupEnv(t)
	e.allowLoopbackHTTPS(t)
	return e
}

// subscribe adds the subscription the way the window does: inspect, then confirm.
func (e *setupEnv) subscribe(t *testing.T) map[string]any {
	t.Helper()
	code, m, raw := e.do(t, "POST", "/api/feeds/inspect", map[string]any{"url": feedURL})
	if code != 200 {
		t.Fatalf("inspect %d %s", code, raw)
	}
	code, m, raw = e.do(t, "POST", "/api/feeds", map[string]any{"stageId": m["stageId"]})
	if code != 200 {
		t.Fatalf("add %d %s", code, raw)
	}
	return m
}

func (e *setupEnv) feedStatus(t *testing.T) map[string]any {
	t.Helper()
	code, m, raw := e.do(t, "GET", "/api/feeds", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	fs := listOf(m, "feeds")
	if len(fs) != 1 {
		t.Fatalf("feeds: %s", raw)
	}
	return fs[0].(map[string]any)
}

func (e *setupEnv) waitFeed(t *testing.T, state string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := e.feedStatus(t)
		if st["state"] == state {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("feed never became %s: %v", state, st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func statusOf(st map[string]any, id string) string {
	for _, p := range listOf(st, "plugins") {
		if pm := p.(map[string]any); pm["id"] == id {
			s, _ := pm["status"].(string)
			return s
		}
	}
	return ""
}

func TestFeedSubscribeLoadsInMemoryOnly(t *testing.T) {
	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", ""), "beta": feedPlugin("beta", "1.0.0", "", "")})
	st := e.subscribe(t)
	if statusOf(st, "alpha") != "loaded" || statusOf(st, "beta") != "loaded" {
		t.Fatalf("not loaded: %v", st)
	}
	if st["host"] != "plugins.example.com" {
		t.Fatalf("host: %v", st["host"])
	}
	// they are registered and listed as feed plugins, with no address and nothing on disk or in the table
	for _, id := range []string{"alpha", "beta"} {
		if _, ok := e.srv.providers.Get(id); !ok {
			t.Fatalf("%s is not registered", id)
		}
		p := installedPlugin(t, e, id)
		if p["origin"] != "feed" || p["feed"] == "" || p["running"] != true {
			t.Fatalf("%s: %v", id, p)
		}
		if _, has := p["sourceUrl"]; has {
			t.Fatalf("%s carries a source address: %v", id, p)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "data", "plugins", id+".js")); err == nil {
			t.Fatalf("%s was written to the plugins directory", id)
		}
	}
	rows, err := e.srv.db.LivePlugins()
	if err != nil || len(rows) != 0 {
		t.Fatalf("plugins table: %v %v", rows, err)
	}
	// the address is nowhere an answer can show it
	for _, path := range []string{"/api/feeds", "/api/plugins"} {
		_, _, raw := e.do(t, "GET", path, nil)
		if strings.Contains(raw, feedSecret) {
			t.Fatalf("%s shows the subscription address: %s", path, raw)
		}
	}
	// the record is a 0600 file next to config.toml, and not in config.toml
	fi, err := os.Stat(filepath.Join(e.dir, "plugin-feeds.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("plugin-feeds.json: %v %v", fi, err)
	}
	if cfg, _ := os.ReadFile(filepath.Join(e.dir, "config.toml")); strings.Contains(string(cfg), feedSecret) {
		t.Fatal("the address is in config.toml")
	}
}

func TestFeedPluginsCannotBeStoppedOrReplaced(t *testing.T) {
	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	e.subscribe(t)
	if code, _, raw := e.do(t, "PUT", "/api/plugins/alpha", map[string]any{"enabled": false}); code != 400 || !strings.Contains(raw, "订阅") {
		t.Fatalf("disable: %d %s", code, raw)
	}
	if code, _, raw := e.do(t, "DELETE", "/api/plugins/alpha", nil); code != 400 || !strings.Contains(raw, "订阅") {
		t.Fatalf("uninstall: %d %s", code, raw)
	}
	if code, _, raw := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": feedPlugin("alpha", "2.0.0", "", "")}); code != 400 || !strings.Contains(raw, "订阅") {
		t.Fatalf("install over it: %d %s", code, raw)
	}
	if code, _, raw := e.do(t, "POST", "/api/plugins/alpha/reload", nil); code != 200 {
		t.Fatalf("reload: %d %s", code, raw)
	}
}

func TestFeedUnsubscribeRemovesEverything(t *testing.T) {
	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	st := e.subscribe(t)
	if err := e.srv.db.PluginKVSet("plugin:alpha:cache", "x", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := e.do(t, "DELETE", "/api/feeds/"+st["id"].(string), nil); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if _, ok := e.srv.providers.Get("alpha"); ok {
		t.Fatal("still registered")
	}
	if _, ok, _ := e.srv.db.PluginKVGet("plugin:alpha:cache"); ok {
		t.Fatal("its store survived")
	}
	if code, m, _ := e.do(t, "GET", "/api/feeds", nil); code != 200 || len(listOf(m, "feeds")) != 0 {
		t.Fatalf("%v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, "plugin-feeds.json")); strings.Contains(string(b), feedSecret) {
		t.Fatal("the address is still recorded")
	}
}

// Closing the app clears what the plugins cached; the next start fetches the subscription again.
func TestFeedRestartFetchesAgainAndCloseClearsStore(t *testing.T) {
	dir := t.TempDir()
	open := func() *setupEnv {
		e := &setupEnv{dir: dir}
		netguard.SetAllowLoopback(true)
		_, client := loopbackTLS(t)
		testFetchClient = client
		srv, err := New(Options{Token: "t", Config: newTestConfig(t, dir), DataDir: filepath.Join(dir, "data"),
			Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})})
		if err != nil {
			t.Fatal(err)
		}
		e.srv = srv
		return e
	}
	t.Cleanup(func() { netguard.SetAllowLoopback(false); testFetchClient = nil })

	e := open()
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	e.subscribe(t)
	if err := e.srv.db.PluginKVSet("plugin:alpha:cache", "x", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "data", "opentone.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.PluginKVGet("plugin:alpha:cache"); ok {
		t.Fatal("closing the app left the plugin's store behind")
	}
	_ = db.Close()
	if _, err := os.Stat(filepath.Join(dir, "data", "plugins", "alpha.js")); err == nil {
		t.Fatal("a file was written")
	}

	// the next start: nothing is loaded from disk, the subscription is fetched again
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.1.0", "", "")})
	e = open()
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.1.0", "", "")})
	defer func() { _ = e.srv.Shutdown(context.Background()) }()
	e.srv.feedLoad(plugin.FeedID(feedURL))
	st := e.waitFeed(t, "ok")
	if statusOf(st, "alpha") != "loaded" {
		t.Fatalf("%v", st)
	}
	if p := installedPlugin(t, e, "alpha"); p["version"] != "1.1.0" {
		t.Fatalf("not the fresh copy: %v", p)
	}
}

func TestFeedNewSiteNeedsConfirmation(t *testing.T) {
	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "api.one.example", "")})
	st := e.subscribe(t)
	id := st["id"].(string)
	// the feed's owner changes alpha (same site: loads quietly) and then adds a site (does not load)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.1.0", "api.one.example", "")})
	e.do(t, "POST", "/api/feeds/"+id+"/refresh", nil)
	st = e.waitFeed(t, "ok")
	if statusOf(st, "alpha") != "loaded" || installedPlugin(t, e, "alpha")["version"] != "1.1.0" {
		t.Fatalf("a same-site update must load quietly: %v", st)
	}
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.2.0", "api.one.example, evil.example", ""), "gamma": feedPlugin("gamma", "1.0.0", "", "")})
	e.do(t, "POST", "/api/feeds/"+id+"/refresh", nil)
	var got map[string]any
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got = e.feedStatus(t)
		if got["state"] == "ok" && got["attention"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no confirmation asked: %v", got)
		}
	}
	if statusOf(got, "alpha") != "needs_approval" || statusOf(got, "gamma") != "needs_approval" {
		t.Fatalf("%v", got)
	}
	if _, ok := e.srv.providers.Get("alpha"); ok {
		t.Fatal("alpha with a new site is running without confirmation")
	}
	if _, ok := e.srv.providers.Get("gamma"); ok {
		t.Fatal("an unapproved plugin is running")
	}
	// the confirmation shows what is new, and confirming loads them
	code, m, raw := e.do(t, "POST", "/api/feeds/inspect", map[string]any{"id": id})
	if code != 200 || m["existing"] != true {
		t.Fatalf("%d %s", code, raw)
	}
	for _, p := range listOf(m, "plugins") {
		pm := p.(map[string]any)
		if pm["id"] == "alpha" {
			nh := pm["newHosts"].([]any)
			if len(nh) != 1 || nh[0] != "evil.example" {
				t.Fatalf("newHosts: %v", nh)
			}
		}
	}
	if code, _, raw := e.do(t, "POST", "/api/feeds", map[string]any{"stageId": m["stageId"]}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if _, ok := e.srv.providers.Get("alpha"); !ok {
		t.Fatal("not loaded after confirming")
	}
}

func TestFeedSkipsIdOfAnInstalledPlugin(t *testing.T) {
	e := feedEnv(t)
	code, m, raw := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": feedPlugin("alpha", "1.0.0", "", "")})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if code, _, raw := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": m["stageId"]}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "9.0.0", "", ""), "beta": feedPlugin("beta", "1.0.0", "", "")})
	st := e.subscribe(t)
	if statusOf(st, "alpha") != "conflict" || statusOf(st, "beta") != "loaded" {
		t.Fatalf("%v", st)
	}
	if p := installedPlugin(t, e, "alpha"); p["version"] != "1.0.0" || p["origin"] == "feed" {
		t.Fatalf("the installed plugin was replaced: %v", p)
	}
}

func TestFeedFetchFailureRetriesAndHidesTheAddress(t *testing.T) {
	old := feedRetry
	feedRetry = []time.Duration{0, 20 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() { feedRetry = old })

	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	st := e.subscribe(t)
	id := st["id"].(string)
	// the address now answers 500: the refresh fails, says so without the address
	serveFile(t, "/feed/"+feedSecret+"/plugins.json", "boom", 500)
	e.do(t, "POST", "/api/feeds/"+id+"/refresh", nil)
	got := e.waitFeed(t, "error")
	if msg, _ := got["error"].(string); strings.Contains(msg, feedSecret) {
		t.Fatalf("the error shows the address: %v", msg)
	}
	// it comes back: a retry loads it
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	got = e.waitFeed(t, "ok")
	if statusOf(got, "alpha") != "loaded" {
		t.Fatalf("%v", got)
	}
}

func TestFeedInspectRefusesWhatIsNotHTTPSOrIsEmpty(t *testing.T) {
	e := feedEnv(t)
	for _, u := range []string{"http://plugins.example.com/x.json", "ftp://plugins.example.com/x.json", ""} {
		if code, _, raw := e.do(t, "POST", "/api/feeds/inspect", map[string]any{"url": u}); code != 400 {
			t.Fatalf("%q: %d %s", u, code, raw)
		}
	}
	serveFile(t, "/feed/empty.json", `{"plugins":[]}`, 200)
	if code, _, raw := e.do(t, "POST", "/api/feeds/inspect", map[string]any{"url": "https://plugins.example.com/feed/empty.json"}); code != 400 || !strings.Contains(raw, "没认出") {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestFeedRoutesNeedTheMainToken(t *testing.T) {
	e := feedEnv(t)
	for _, c := range []struct{ method, path string }{{"GET", "/api/feeds"}, {"POST", "/api/feeds/inspect"}, {"POST", "/api/feeds"},
		{"DELETE", "/api/feeds/x"}, {"POST", "/api/feeds/x/refresh"}} {
		if code, _, _ := e.doAs(t, "", c.method, c.path, map[string]any{}); code != http.StatusUnauthorized && code != http.StatusForbidden {
			t.Fatalf("%s %s without a token: %d", c.method, c.path, code)
		}
	}
}

// A load that was already running when the subscription was cancelled must not bring its plugins back.
func TestFeedLoadFinishingAfterUnsubscribeLeavesNothing(t *testing.T) {
	e := feedEnv(t)
	serveFeed(t, map[string]string{"alpha": feedPlugin("alpha", "1.0.0", "", "")})
	st := e.subscribe(t)
	rec, ok := e.srv.feedFile.Get(st["id"].(string))
	if !ok {
		t.Fatal("no record")
	}
	// the record is forgotten and the plugins removed, as the handler does; then the stale load finishes
	if err := e.srv.feedFile.Delete(rec.ID); err != nil {
		t.Fatal(err)
	}
	e.srv.plugins.RemoveFeed(rec.ID)
	if !e.srv.feedLoadOnce(context.Background(), rec) {
		t.Fatal("a cancelled subscription should not be retried")
	}
	if _, ok := e.srv.providers.Get("alpha"); ok {
		t.Fatal("the stale load brought the plugin back")
	}
	if len(e.srv.plugins.List()) != 0 {
		t.Fatalf("plugins left: %v", e.srv.plugins.List())
	}
}
