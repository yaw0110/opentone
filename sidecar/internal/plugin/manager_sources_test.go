package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// multiSrc is one source of a manager test plugin: search and url, on <id>.example.
func multiSrc(id, extra string) packSource {
	return packSource{id: id, name: "音源 " + id, hosts: id + ".example", body: `module.exports = {
  async search(q) { return [{ id: "` + id + `-1", name: q + "@` + id + `" }]; },
  async url(song) { return { url: "https://` + id + `.example/audio.mp3" }; },
  ` + extra + `
};`}
}

func sourceIDsOf(info *Info) []string {
	var out []string
	for _, s := range info.Sources {
		out = append(out, s.ID)
	}
	return out
}

func TestManagerInstallsEverySourceOfAPlugin(t *testing.T) {
	f := newMgr(t)
	info := f.install(t, packJS("1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", ""), multiSrc("gamma", "")), OriginFile)
	if info.ID != "demo-pack" || info.Name != "示例音源包" || !info.Enabled || !info.Running || info.Error != "" {
		t.Fatalf("info %+v", info)
	}
	if got := sourceIDsOf(info); len(got) != 3 || got[0] != "alpha" || got[2] != "gamma" {
		t.Fatalf("sources %v", got)
	}
	if len(info.Hosts) != 3 || info.Hosts[2] != "gamma.example" {
		t.Fatalf("hosts %v", info.Hosts)
	}
	if len(info.Settings) != 0 {
		t.Fatalf("a multi-source plugin has no settings of its own: %+v", info.Settings)
	}
	if info.Caps == nil || !info.Caps.Search || !info.Caps.URL {
		t.Fatalf("caps %+v", info.Caps)
	}
	if len(f.installed) != 3 || f.installed[0] != "alpha" || f.installed[2] != "gamma" {
		t.Fatalf("OnInstalled %v", f.installed)
	}
	for _, id := range []string{"alpha", "beta", "gamma"} {
		p, ok := f.reg.Get(id)
		if !ok {
			t.Fatalf("%s not registered", id)
		}
		if pid := p.(*Provider).PluginID(); pid != "demo-pack" {
			t.Fatalf("%s belongs to %q", id, pid)
		}
		songs, _, err := p.Search(context.Background(), "晴天", 1, 1)
		if err != nil || len(songs) != 1 || songs[0].Source != id || songs[0].Name != "晴天@"+id {
			t.Fatalf("%s search %v %v", id, songs, err)
		}
		ur, err := p.URLWithQuality(&songs[0], "")
		if err != nil || ur.URL != "https://"+id+".example/audio.mp3" {
			t.Fatalf("%s url %v %v", id, ur, err)
		}
	}
	for _, pi := range f.reg.Infos() {
		if pi.ID == "alpha" && (pi.PluginID != "demo-pack" || pi.Version != "1.0.0" || !pi.Plugin) {
			t.Fatalf("platform info %+v", pi)
		}
	}
}

func TestManagerStopsStartsAndUninstallsEverySource(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJS("1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", "")), OriginFile)
	for _, id := range []string{"alpha", "beta"} {
		if err := f.db.PluginKVSet("plugin:"+id+":k", "v", time.Time{}); err != nil {
			t.Fatal(err)
		}
		if err := f.settings.Replace(id, map[string]string{"cookie": id}); err != nil {
			t.Fatal(err)
		}
	}

	info, err := f.m.SetEnabled("demo-pack", false, "user")
	if err != nil || info.Enabled || info.Running {
		t.Fatalf("disable %+v %v", info, err)
	}
	for _, id := range []string{"alpha", "beta"} {
		if _, ok := f.reg.Get(id); ok {
			t.Fatalf("%s still registered after disabling the plugin", id)
		}
	}
	if info, err := f.m.SetEnabled("demo-pack", true, "user"); err != nil || !info.Running {
		t.Fatalf("enable %+v %v", info, err)
	}
	for _, id := range []string{"alpha", "beta"} {
		p, ok := f.reg.Get(id)
		if !ok {
			t.Fatalf("%s not registered after enabling", id)
		}
		if songs, _, err := p.Search(context.Background(), "晴天", 1, 1); err != nil || len(songs) != 1 {
			t.Fatalf("%s cannot search after re-enabling: %v %v", id, songs, err)
		}
	}
	if info, err := f.m.Reload("demo-pack"); err != nil || !info.Running {
		t.Fatalf("reload %+v %v", info, err)
	}

	// restart: from the table and the file
	f.m.Close()
	f.reg.Remove("alpha")
	f.reg.Remove("beta")
	f.m = f.newManager()
	if err := f.m.LoadAll(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha", "beta"} {
		if _, ok := f.reg.Get(id); !ok {
			t.Fatalf("%s not restored after restart", id)
		}
	}

	if err := f.m.Uninstall("demo-pack", "user"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha", "beta"} {
		if _, ok := f.reg.Get(id); ok {
			t.Fatalf("%s still registered after uninstall", id)
		}
		if _, ok, _ := f.db.PluginKVGet("plugin:" + id + ":k"); ok {
			t.Fatalf("%s's store not cleared", id)
		}
		if _, ok := f.settings.Get(id, "cookie"); ok {
			t.Fatalf("%s's settings not cleared", id)
		}
	}
	if _, err := os.Stat(filepath.Join(f.dir, "plugins", "demo-pack.js")); !os.IsNotExist(err) {
		t.Fatal("file left behind")
	}
}

func TestManagerUpgradeAddsAndRemovesSources(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJS("1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", "")), OriginFile)
	for _, id := range []string{"alpha", "beta"} {
		if err := f.db.PluginKVSet("plugin:"+id+":k", "v", time.Time{}); err != nil {
			t.Fatal(err)
		}
		if err := f.settings.Replace(id, map[string]string{"cookie": id}); err != nil {
			t.Fatal(err)
		}
	}
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: packJS("2.0.0", "", multiSrc("beta", ""), multiSrc("gamma", "")), Origin: OriginFile})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Kind != "upgrade" || pv.OldVersion != "1.0.0" {
		t.Fatalf("preview %+v", pv)
	}
	if len(pv.AddedSources) != 1 || pv.AddedSources[0].ID != "gamma" || pv.AddedSources[0].Name != "音源 gamma" {
		t.Fatalf("added %+v", pv.AddedSources)
	}
	if len(pv.RemovedSources) != 1 || pv.RemovedSources[0].ID != "alpha" {
		t.Fatalf("removed %+v", pv.RemovedSources)
	}
	if len(pv.Sources) != 2 || pv.Sources[1].ID != "gamma" || len(pv.Sources[1].NewHosts) != 1 {
		t.Fatalf("sources %+v", pv.Sources)
	}
	info, err := f.m.Install(pv.StageID, "user")
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceIDsOf(info); len(got) != 2 || got[0] != "beta" || got[1] != "gamma" {
		t.Fatalf("after upgrade %v", got)
	}
	if _, ok := f.reg.Get("alpha"); ok {
		t.Fatal("removed source still registered")
	}
	if _, ok, _ := f.db.PluginKVGet("plugin:alpha:k"); ok {
		t.Fatal("removed source kept its store")
	}
	if _, ok := f.settings.Get("alpha", "cookie"); ok {
		t.Fatal("removed source kept its settings")
	}
	if _, ok, _ := f.db.PluginKVGet("plugin:beta:k"); !ok {
		t.Fatal("kept source lost its store")
	}
	if v, _ := f.settings.Get("beta", "cookie"); v != "beta" {
		t.Fatal("kept source lost its settings")
	}
	if _, ok := f.reg.Get("gamma"); !ok {
		t.Fatal("new source not registered")
	}
	if len(f.installed) != 3 || f.installed[2] != "gamma" {
		t.Fatalf("a new source of an upgrade must be enabled: %v", f.installed)
	}
}

func TestManagerOneFailedSourceLeavesTheRestRunning(t *testing.T) {
	f := newMgr(t)
	bad := packSource{id: "bad", name: "坏的", hosts: "bad.example", body: `throw new Error("boom");`}
	info := f.install(t, packJS("1.0.0", "", multiSrc("alpha", ""), bad, multiSrc("gamma", "")), OriginFile)
	if info.Error != "" || !info.Running {
		t.Fatalf("the file itself loaded: %+v", info)
	}
	if len(info.Sources) != 3 || info.Sources[1].Error == "" || !strings.Contains(info.Sources[1].Error, "boom") {
		t.Fatalf("failed source %+v", info.Sources)
	}
	if _, ok := f.reg.Get("bad"); ok {
		t.Fatal("failed source registered")
	}
	for _, id := range []string{"alpha", "gamma"} {
		if _, ok := f.reg.Get(id); !ok {
			t.Fatalf("%s not registered", id)
		}
	}
}

func TestManagerRefusesASourceAnotherPluginProvides(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJS("1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", "")), OriginFile)
	_, err := f.m.Inspect(context.Background(), InspectInput{Text: packJSAs("other-pack", "另一个包", "1.0.0", "", multiSrc("alpha", ""))})
	if err == nil || !strings.Contains(err.Error(), "音源 alpha 已由插件「示例音源包」提供") {
		t.Fatalf("got %v", err)
	}
}

func TestManagerTakesOverASingleSourcePlugin(t *testing.T) {
	f := newMgr(t)
	solo := src(map[string]string{"id": "solo", "name": "单音源"}, `module.exports = {
		settings: [{ key: "cookie", label: "Cookie", type: "password" }],
		async search() { return [{ id: "1", name: "solo" }]; }
	};`)
	f.install(t, solo, OriginFile)
	f.installed = nil // only sources that are really new may reach OnInstalled
	if err := f.db.PluginKVSet("plugin:solo:k", "kept", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Replace("solo", map[string]string{"cookie": "S"}); err != nil {
		t.Fatal(err)
	}
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: packJSAs("pack", "音源包", "1.0.0", "", multiSrc("solo", ""))})
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Takeover) != 1 || pv.Takeover[0].ID != "solo" || pv.Takeover[0].Name != "单音源" {
		t.Fatalf("takeover %+v", pv.Takeover)
	}
	if _, err := f.m.Install(pv.StageID, "user"); err != nil {
		t.Fatal(err)
	}
	if row, _ := f.db.LivePlugin("solo"); row != nil {
		t.Fatal("the taken-over row is still live")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "plugins", "solo.js")); !os.IsNotExist(err) {
		t.Fatal("the taken-over file is still there")
	}
	if v, ok, _ := f.db.PluginKVGet("plugin:solo:k"); !ok || v != "kept" {
		t.Fatal("takeover must keep ot.store")
	}
	if v, _ := f.settings.Get("solo", "cookie"); v != "S" {
		t.Fatal("takeover must keep the settings")
	}
	p, ok := f.reg.Get("solo")
	if !ok || p.(*Provider).PluginID() != "pack" {
		t.Fatal("the new plugin must provide the source")
	}
	if len(f.installed) != 0 {
		t.Fatalf("taking over a source must not treat it as new: %v", f.installed)
	}
}

func TestManagerUpgradingADisabledPluginKeepsItsSourcesOff(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJS("1.0.0", "", multiSrc("alpha", "")), OriginFile)
	if _, err := f.m.SetEnabled("demo-pack", false, "user"); err != nil {
		t.Fatal(err)
	}
	f.installed = nil
	info := f.install(t, packJS("2.0.0", "", multiSrc("alpha", "")), OriginFile)
	if len(f.installed) != 0 {
		t.Fatalf("upgrading a disabled plugin treated its source as new: %v", f.installed)
	}
	if info.Enabled || info.Running {
		t.Fatalf("the upgrade switched the plugin on: %+v", info)
	}
}

func TestManagerInstallLeavesNothingWhenTheDatabaseFails(t *testing.T) {
	f := newMgr(t)
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: packJS("1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", "")), Origin: OriginFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Install(pv.StageID, "user"); err == nil {
		t.Fatal("install succeeded with the database closed")
	}
	for _, name := range []string{"demo-pack.js", "demo-pack.js.tmp"} {
		if _, err := os.Stat(filepath.Join(f.dir, "plugins", name)); !os.IsNotExist(err) {
			t.Fatalf("%s left behind: %v", name, err)
		}
	}
	if len(f.m.List()) != 0 {
		t.Fatalf("a failed install reached the registry: %+v", f.m.List())
	}
	if len(f.installed) != 0 {
		t.Fatalf("a failed install enabled its sources: %v", f.installed)
	}
}

func TestManagerLoadAllKeepsTheFirstOwnerOfADuplicateSource(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJSAs("a-pack", "包甲", "1.0.0", "", multiSrc("alpha", "")), OriginFile)
	text := packJSAs("b-pack", "包乙", "1.0.0", "", multiSrc("alpha", ""))
	if err := os.WriteFile(filepath.Join(f.dir, "plugins", "b-pack.js"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	// A row that a broken (pre-transaction) install left behind: two live plugins claiming one source.
	if _, err := f.db.SavePlugin(store.PluginRow{PluginID: "b-pack", Name: "包乙", Version: "1.0.0", API: 2,
		Hosts:   []string{"alpha.example"},
		Sources: []store.PluginSource{{ID: "alpha", Name: "音源 alpha", Hosts: []string{"alpha.example"}}},
		SHA256:  sha([]byte(text)), Origin: OriginFile}, "user"); err != nil {
		t.Fatal(err)
	}
	f.m.Close()
	f.reg.Remove("alpha")
	f.m = f.newManager()
	if err := f.m.LoadAll(); err != nil {
		t.Fatal(err)
	}
	p, ok := f.reg.Get("alpha")
	if !ok || p.(*Provider).PluginID() != "a-pack" {
		t.Fatal("the later row replaced the source the first one provides")
	}
	info, ok := f.m.Get("b-pack")
	if !ok || len(info.Sources) != 1 || !strings.Contains(info.Sources[0].Error, "已由插件「包甲」提供") {
		t.Fatalf("the duplicate source was not reported: %+v", info)
	}
	if info.Sources[0].Running {
		t.Fatal("the duplicate source must not run")
	}
}

func TestManagerRefusesASingleSourcePluginOverAMultiSourceOne(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJS("1.0.0", "", multiSrc("alpha", "")), OriginFile)
	_, err := f.m.Inspect(context.Background(), InspectInput{Text: src(map[string]string{"id": "alpha", "name": "同名"},
		`module.exports = { async search() { return []; } };`)})
	if err == nil || !strings.Contains(err.Error(), "音源 alpha 已由插件「示例音源包」提供") {
		t.Fatalf("got %v", err)
	}
}

func TestManagerSettingsArePerSource(t *testing.T) {
	f := newMgr(t)
	alpha := packSource{id: "alpha", name: "甲", hosts: "alpha.example", body: `module.exports = {
		settings: [{ key: "cookie", label: "Cookie", type: "password" }],
		async search() { return [{ id: "1", name: ot.settings.get("cookie") }]; }
	};`}
	beta := packSource{id: "beta", name: "乙", hosts: "beta.example", body: `module.exports = {
		settings: [{ key: "region", label: "地区", type: "text" }],
		async search() { return [{ id: "2", name: ot.settings.get("region") }]; }
	};`}
	f.install(t, packJS("1.0.0", "", alpha, beta), OriginFile)

	if _, err := f.m.Settings("demo-pack"); err != ErrMultiSourceSettings {
		t.Fatalf("plugin-level settings of a multi-source plugin: %v", err)
	}
	if _, err := f.m.PutSettings("demo-pack", map[string]*string{"cookie": ptr("x")}); err != ErrMultiSourceSettings {
		t.Fatalf("plugin-level put: %v", err)
	}
	if _, err := f.m.SourceSettings("demo-pack", "nope"); err == nil || !strings.Contains(err.Error(), `没有音源 "nope"`) {
		t.Fatalf("unknown source: %v", err)
	}
	views, err := f.m.PutSourceSettings("demo-pack", "alpha", map[string]*string{"cookie": ptr("S")})
	if err != nil || len(views) != 1 || !views[0].Set || views[0].Value != nil {
		t.Fatalf("put source settings %+v %v", views, err)
	}
	if v, _ := f.settings.Get("alpha", "cookie"); v != "S" {
		t.Fatal("the value is not stored under the source id")
	}
	if _, err := f.m.PutSourceSettings("demo-pack", "beta", map[string]*string{"cookie": ptr("x")}); err == nil {
		t.Fatal("beta accepted alpha's setting")
	}
	got, err := f.m.SourceSettings("demo-pack", "alpha")
	if err != nil || len(got) != 1 || !got[0].Set {
		t.Fatalf("get source settings %+v %v", got, err)
	}
	if info, _ := f.m.Get("demo-pack"); len(info.Settings) != 0 || len(info.Sources[0].Settings) != 1 {
		t.Fatalf("info settings %+v", info)
	}
}
