package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// multiPlugin is one @api 2 file with two sources and a shared lead-in.
func multiPlugin(version, audioBase string) string {
	return `// ==OpenTonePlugin==
// @id          demo-pack
// @name        测试音源包
// @version     ` + version + `
// @api         2
// @author      tests
// ==/OpenTonePlugin==
function tag(x) { return x; }

// ==OpenToneSource==
// @id          alpha
// @name        甲音源
// @hosts       alpha.example
// ==/OpenToneSource==
module.exports = {
  settings: [{ key: "cookie", label: "Cookie", type: "password" }],
  async search(q) { return { songs: [{ id: "a1", name: tag(q) + "（甲）", artist: "假", duration: 100 }], hasMore: false }; },
  async url(song) { return { url: "` + audioBase + `/alpha.mp3" }; },
};

// ==OpenToneSource==
// @id          beta
// @name        乙音源
// @hosts       beta.example
// ==/OpenToneSource==
module.exports = {
  async search(q) { return { songs: [{ id: "b1", name: tag(q) + "（乙）", artist: "假", duration: 100 }], hasMore: false }; },
};
`
}

func TestPluginWithSeveralSources(t *testing.T) {
	e := newPluginEnv(t)
	f := e.srv.cfg.Get()
	f.Platforms = []string{"netease"}
	if err := e.srv.cfg.Put(f); err != nil {
		t.Fatal(err)
	}

	code, pv := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": multiPlugin("1.0.0", e.audio.URL), "origin": "file"})
	if code != 200 || pv["id"] != "demo-pack" {
		t.Fatalf("inspect %d %v", code, pv)
	}
	srcs, _ := pv["sources"].([]any)
	if len(srcs) != 2 || srcs[0].(map[string]any)["id"] != "alpha" || srcs[1].(map[string]any)["hosts"].([]any)[0] != "beta.example" {
		t.Fatalf("sources %v", pv["sources"])
	}
	if added, _ := pv["addedSources"].([]any); len(added) != 2 {
		t.Fatalf("added %v", pv["addedSources"])
	}
	if hs, _ := pv["settings"].([]any); len(hs) != 0 {
		t.Fatalf("a multi-source preview has no settings of its own: %v", pv["settings"])
	}
	asrc := srcs[0].(map[string]any)
	if hs, _ := asrc["settings"].([]any); len(hs) != 1 || hs[0].(map[string]any)["key"] != "cookie" {
		t.Fatalf("source settings %v", asrc["settings"])
	}

	code, info := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": pv["stageId"]})
	if code != 200 || info["id"] != "demo-pack" || info["running"] != true {
		t.Fatalf("install %d %v", code, info)
	}
	if got := e.srv.cfg.Get().Platforms; len(got) != 3 || got[1] != "alpha" || got[2] != "beta" {
		t.Fatalf("platforms %v", got)
	}
	if isrcs, _ := info["sources"].([]any); len(isrcs) != 2 || isrcs[1].(map[string]any)["running"] != true {
		t.Fatalf("installed sources %v", info["sources"])
	}
	if hs, _ := info["settings"].([]any); len(hs) != 0 {
		t.Fatalf("installed settings %v", info["settings"])
	}

	_, plats := e.doList(t, "/api/platforms")
	for _, raw := range plats {
		p := raw.(map[string]any)
		if p["id"] == "alpha" && (p["pluginId"] != "demo-pack" || p["version"] != "1.0.0") {
			t.Fatalf("platform %v", p)
		}
	}

	// the settings of the whole plugin are refused for a multi-source one; each source has its own
	if code, m := e.do(t, "GET", "/api/plugins/demo-pack/settings", nil); code != 400 || !strings.Contains(m["message"].(string), "按音源") {
		t.Fatalf("plugin settings %d %v", code, m)
	}
	rr := e.rawBody(t, "PUT", "/api/plugins/demo-pack/sources/alpha/settings", map[string]any{"values": map[string]any{"cookie": "SESSION=secret"}})
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "secret") {
		t.Fatalf("source settings put %d %s", rr.Code, rr.Body.String())
	}
	code, m := e.do(t, "GET", "/api/plugins/demo-pack/sources/alpha/settings", nil)
	if code != 200 || m["settings"].([]any)[0].(map[string]any)["set"] != true {
		t.Fatalf("source settings get %d %v", code, m)
	}
	if code, _ := e.do(t, "GET", "/api/plugins/demo-pack/sources/nope/settings", nil); code != 400 {
		t.Fatal("unknown source accepted")
	}

	rr = e.raw(t, "GET", "/api/search?q=晴天&platforms=alpha,beta&limit=5")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "晴天（甲）") || !strings.Contains(rr.Body.String(), "晴天（乙）") {
		t.Fatalf("search %d %s", rr.Code, rr.Body.String())
	}

	if code, _ := e.do(t, "DELETE", "/api/plugins/demo-pack", nil); code != 200 {
		t.Fatal("uninstall")
	}
	_, plats = e.doList(t, "/api/platforms")
	for _, raw := range plats {
		if id := raw.(map[string]any)["id"]; id == "alpha" || id == "beta" {
			t.Fatalf("%v still listed after uninstall", id)
		}
	}
}

// fmtJSON is a compact rendering for assertions on a decoded JSON value.
func fmtJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
