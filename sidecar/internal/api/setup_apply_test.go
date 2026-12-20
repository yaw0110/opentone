package api

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/setup"
)

// ---- #7: apply only takes what this import produced ----

// A plugin stage id from somewhere else (a single inspection, another import) is refused and left
// alone; and only a model that was ticked can be put in use.
func TestSetupApplyRejectsForeignStagesAndUntickedActivate(t *testing.T) {
	e := newSetupEnv(t)
	// a check that belongs to no import
	code, pv, raw := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": setupPluginSrc("foreign")})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	foreign := pv["stageId"].(string)

	m := e.inspect(t, map[string]any{"text": setupPluginSrc("mine")})
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{
		"stageId": m["stageId"], "plugins": append(stageIDs(m), foreign, "nonsense")})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	pl := listOf(res, "plugins")
	if len(pl) != 3 || pl[0].(map[string]any)["ok"] != true {
		t.Fatalf("%v", pl)
	}
	for _, p := range pl[1:] {
		pm := p.(map[string]any)
		if pm["ok"] != false || !contains(pm["message"].(string), "这一次") {
			t.Fatalf("a stage of another check was applied: %v", pm)
		}
	}
	if got := e.srv.plugins.List(); len(got) != 1 || got[0].ID != "mine" {
		t.Fatalf("installed %+v", got)
	}
	if id, ok := e.srv.plugins.StagedPluginID(foreign); !ok || id != "foreign" {
		t.Fatalf("the other check's stage was used up: %q %v", id, ok)
	}

	// activate points at a model that was not ticked: it is not saved, and not put in use
	m = e.inspect(t, map[string]any{"text": `[{"baseURL":"https://a.example.com/v1","apiKey":"sk-a","model":"ma"},
		{"baseURL":"https://b.example.com/v1","apiKey":"sk-b","model":"mb"}]`})
	code, res, raw = e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"],
		"models": []map[string]any{{"index": 0}}, "activate": 1})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	rm := listOf(res, "models")
	if len(rm) != 2 {
		t.Fatalf("%v", rm)
	}
	byIndex := map[int]map[string]any{}
	for _, m := range rm {
		mm := m.(map[string]any)
		byIndex[int(mm["index"].(float64))] = mm
	}
	if byIndex[0]["ok"] != true || byIndex[1]["ok"] != false || !contains(byIndex[1]["message"].(string), "勾选") {
		t.Fatalf("%v", rm)
	}
	got := e.srv.agent.Config().Get()
	if len(got.Services) != 1 || got.BaseURL != "https://a.example.com/v1" || got.Active != got.Services[0].ID {
		t.Fatalf("services %+v active %q", got.Services, got.Active)
	}
}

// ---- #8: two imports do not crowd each other out ----

// Imports in a row never throw away each other's stages. Once the sidecar holds as many staged
// imports as it keeps, a further one is refused with a readable reason; what is staged stays whole.
func TestSetupBatchesDoNotEvictEachOther(t *testing.T) {
	e := newSetupEnv(t)
	first := e.inspect(t, map[string]any{"text": setupPluginSrc("one1") + setupPluginSrc("one2")})
	second := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(setupZip(t, map[string]string{
		"two.js": setupPluginSrc("two1")})), "filename": "two.zip"})
	for _, m := range []map[string]any{first, second} {
		code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		for _, p := range listOf(res, "plugins") {
			if p.(map[string]any)["ok"] != true {
				t.Fatalf("an import was crowded out: %v", p)
			}
		}
	}
	if n := len(e.srv.plugins.List()); n != 3 {
		t.Fatalf("installed %d", n)
	}

	// fill every slot
	var staged []map[string]any
	for i := 0; i < 128; i++ {
		code, m, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"text": setupPluginSrc("keep" + index(i))})
		if code == 400 {
			if !contains(raw, "没有确认") || !contains(raw, "过期") {
				t.Fatalf("the refusal must say why: %s", raw)
			}
			break
		}
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		staged = append(staged, m)
	}
	if len(staged) < 2 || len(staged) >= 128 {
		t.Fatalf("%d imports were staged before the refusal", len(staged))
	}
	// the oldest one is still complete
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": staged[0]["stageId"], "plugins": stageIDs(staged[0])})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if p := listOf(res, "plugins")[0].(map[string]any); p["ok"] != true {
		t.Fatalf("the oldest import was crowded out: %v", p)
	}
}

func index(i int) string { return string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) }

// ---- #10: apply takes the config lock ----

// Plugin installs read-modify-write config.toml (the enabled platforms) and the model part writes
// agent.toml: apply holds the config lock for as long as it does either.
func TestSetupApplyTakesTheConfigLock(t *testing.T) {
	e := newSetupEnv(t)
	// a list of enabled platforms: a new one is appended to it (an empty list already means "all")
	f := e.srv.cfg.Get()
	f.Platforms = []string{"netease"}
	if err := e.srv.cfg.Put(f); err != nil {
		t.Fatal(err)
	}
	m := e.inspect(t, map[string]any{"text": setupPluginSrc("locked")})
	e.srv.cfgMu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
		if code != 200 {
			t.Errorf("%d %s", code, raw)
		}
	}()
	select {
	case <-done:
		e.srv.cfgMu.Unlock()
		t.Fatal("apply did not take the config lock")
	case <-time.After(200 * time.Millisecond):
	}
	e.srv.cfgMu.Unlock()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("apply did not finish after the lock was released")
	}
	if got := e.srv.cfg.Get().Platforms; len(got) != 2 || got[0] != "netease" || got[1] != "locked" {
		t.Fatalf("platforms %v", got)
	}
}

// ---- #11: an import nobody confirmed leaves no key behind ----

// The key of a staged import is dropped when the import expires, not only when the next one happens to
// clear it out.
func TestSetupExpiredStageKeepsNoKey(t *testing.T) {
	e := newSetupEnv(t)
	const key = "sk-expiring-key-0123456789"
	old := setup.StageTTL
	setup.StageTTL = 5 * time.Millisecond
	t.Cleanup(func() { setup.StageTTL = old })
	m := e.inspect(t, map[string]any{"text": "DEEPSEEK_API_KEY=" + key + "\n"})
	if e.srv.setupStages.KeyCount() != 1 {
		t.Fatalf("the key was not staged")
	}
	time.Sleep(20 * time.Millisecond)
	e.srv.setupStages.Sweep() // what the sidecar does on a timer (stageSweepLoop)
	if n := e.srv.setupStages.KeyCount(); n != 0 {
		t.Fatalf("%d keys are still in memory after the import expired", n)
	}
	if _, ok := e.srv.setupStages.Take(m["stageId"].(string)); ok {
		t.Fatal("an expired import was taken")
	}
}

// ---- 装插件（三条路）都改 config.toml 的启用平台，必须都在 cfgMu 下做 ----

// Every way of installing a plugin changes the enabled platforms (enableNewPlatform), which is a
// read-modify-write of config.toml: all of them take the config lock, not only the settings import.
func TestPluginInstallTakesTheConfigLock(t *testing.T) {
	for name, install := range map[string]func(e *setupEnv, stageID string){
		"api": func(e *setupEnv, stageID string) {
			code, _, raw := e.do(t, "POST", "/api/plugins", map[string]any{"stageId": stageID})
			if code != 200 {
				t.Errorf("%d %s", code, raw)
			}
		},
		"setup-apply": func(e *setupEnv, stageID string) {
			code, m, _ := e.do(t, "POST", "/api/setup/inspect", map[string]any{"text": setupPluginSrc("via-apply")})
			if code != 200 {
				return
			}
			e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			f := e.srv.cfg.Get()
			f.Platforms = []string{"netease"}
			if err := e.srv.cfg.Put(f); err != nil {
				t.Fatal(err)
			}
			code, pv, raw := e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": setupPluginSrc("lockcheck")})
			if code != 200 {
				t.Fatalf("%d %s", code, raw)
			}
			// hold the lock: an install that writes config.toml must wait for it (not run beside it)
			e.srv.cfgMu.Lock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				install(e, pv["stageId"].(string))
			}()
			select {
			case <-done:
				e.srv.cfgMu.Unlock()
				t.Fatal("installing a plugin did not take the config lock")
			case <-time.After(200 * time.Millisecond):
			}
			e.srv.cfgMu.Unlock()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the install did not finish after the lock was released")
			}
		})
	}
}

// A plugin with several sources reports every source's still-empty settings, each labelled with the
// source it belongs to (a setting with a default is not "to fill").
func TestSetupApplyListsEverySourceSettingsToFill(t *testing.T) {
	e := newSetupEnv(t)
	pack := `// ==OpenTonePlugin==
// @id          pack
// @name        音源包
// @version     1.0.0
// @api         2
// ==/OpenTonePlugin==
// ==OpenToneSource==
// @id          alpha
// @name        甲音源
// ==/OpenToneSource==
module.exports = {
  settings: [{ key: "cookie", label: "Cookie", type: "password" }],
  async search() { return { songs: [], hasMore: false }; },
};
// ==OpenToneSource==
// @id          beta
// @name        乙音源
// ==/OpenToneSource==
module.exports = {
  settings: [
    { key: "token", label: "Token", type: "password" },
    { key: "region", label: "地区", type: "select", options: ["cn", "global"], default: "cn" },
  ],
  async search() { return { songs: [], hasMore: false }; },
};`
	m := e.inspect(t, map[string]any{"text": pack})
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	p := listOf(res, "plugins")[0].(map[string]any)
	fill, _ := p["settingsToFill"].([]any)
	var got []string
	for _, x := range fill {
		got = append(got, x.(string))
	}
	if len(got) != 2 || !contains(got[0], "甲音源：Cookie") || !contains(got[1], "乙音源：Token") {
		t.Fatalf("settingsToFill %v", got)
	}
}

// ---- default source order: a zip's manifest written order is the install order ----

// The zip is read in file-name order, but a manifest names the plugins in the order the user wrote
// them: inspect lists them that way and apply installs them in that order, so the platform list does.
func TestSetupZipInstallsManifestOrder(t *testing.T) {
	e := newSetupEnv(t)
	list := `{"desc":"一套","plugins":[{"name":"B","url":"b.js"},{"name":"A","url":"a.js"}]}`
	z := setupZip(t, map[string]string{"plugins.json": list, "a.js": setupPluginSrc("ord-a"), "b.js": setupPluginSrc("ord-b")})
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(z), "filename": "bundle.zip"})
	ids := make([]string, 0)
	for _, p := range listOf(m, "plugins") {
		ids = append(ids, p.(map[string]any)["id"].(string))
	}
	if len(ids) != 2 || ids[0] != "ord-b" || ids[1] != "ord-a" {
		t.Fatalf("inspect order %v, want the manifest's [ord-b ord-a]", ids)
	}
	code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	order := e.srv.platformOrder()
	pos := map[string]int{}
	for i, id := range order {
		pos[id] = i
	}
	if pos["ord-b"] > pos["ord-a"] {
		t.Fatalf("installed in %v, want ord-b before ord-a", order)
	}
}
