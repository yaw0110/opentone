package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
)

// ---- helpers ----

func setupPluginSrc(id string) string {
	return "// ==OpenTonePlugin==\n// @id " + id + "\n// @name 音源 " + id + "\n// @version 1.0.0\n// @api 1\n" +
		"// ==/OpenTonePlugin==\nmodule.exports = { async search() { return { songs: [], hasMore: false }; } };\n"
}

func setupPluginSrcV(id, version string) string {
	return "// ==OpenTonePlugin==\n// @id " + id + "\n// @name 音源 " + id + "\n// @version " + version + "\n// @api 1\n" +
		"// ==/OpenTonePlugin==\nmodule.exports = { async search() { return { songs: [], hasMore: false }; } };\n"
}

func setupZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type setupEnv struct {
	srv *Server
	dir string
}

func newSetupEnv(t *testing.T) *setupEnv {
	t.Helper()
	e := &setupEnv{dir: t.TempDir()}
	srv, err := New(Options{Token: "t", Config: newTestConfig(t, e.dir), DataDir: filepath.Join(e.dir, "data"),
		Registry: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	e.srv = srv
	return e
}

// do sends one request and returns the status, the decoded body and the raw body text.
func (e *setupEnv) do(t *testing.T, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	return e.doAs(t, "t", method, path, body)
}

func (e *setupEnv) doAs(t *testing.T, token, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	rr := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rr, req)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m, rr.Body.String()
}

func (e *setupEnv) inspect(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	code, m, raw := e.do(t, "POST", "/api/setup/inspect", body)
	if code != 200 {
		t.Fatalf("inspect %d %s", code, raw)
	}
	return m
}

func listOf(m map[string]any, key string) []any {
	v, _ := m[key].([]any)
	return v
}

func stageIDs(m map[string]any) []string {
	out := make([]string, 0)
	for _, p := range listOf(m, "plugins") {
		out = append(out, p.(map[string]any)["stageId"].(string))
	}
	return out
}

// ---- inspect ----

// The response never carries a key, whatever the input: only hasKey says that one came along.
func TestSetupInspectNeverReturnsTheKey(t *testing.T) {
	const key = "sk-super-secret-setup-key"
	e := newSetupEnv(t)
	for _, body := range map[string]map[string]any{
		".env":        {"text": "DEEPSEEK_API_KEY=" + key + "\n", "filename": ".env"},
		"loose json":  {"text": `{"base_url":"https://api.example.com/v1","api_key":"` + key + `","model":"m"}`, "filename": "x.json"},
		"agent.toml":  {"text": "# agent.toml\n[[services]]\nbaseURL = \"https://api.deepseek.com\"\nmodel = \"deepseek-chat\"\napiKey = \"" + key + "\"\n", "filename": "agent.toml"},
		"litellm":     {"text": "model_list:\n  - model_name: ds\n    litellm_params:\n      model: deepseek/deepseek-chat\n      api_key: " + key + "\n", "filename": "litellm.yaml"},
		"zip with it": {"data": base64.StdEncoding.EncodeToString(setupZip(t, map[string]string{".env": "OPENAI_API_KEY=" + key + "\n"})), "filename": "b.zip"},
	} {
		code, m, raw := e.do(t, "POST", "/api/setup/inspect", body)
		if code != 200 {
			t.Fatalf("%v: %d %s", body["filename"], code, raw)
		}
		if strings.Contains(raw, key) {
			t.Fatalf("the key is in the response:\n%s", raw)
		}
		models := listOf(m, "models")
		if len(models) == 0 {
			t.Fatalf("%s: no model %s", raw, "")
		}
		for _, x := range models {
			mm := x.(map[string]any)
			if mm["hasKey"] != true {
				t.Errorf("hasKey should be true: %v", mm)
			}
			if _, ok := mm["key"]; ok {
				t.Errorf("a key field in the response: %v", mm)
			}
		}
	}
	// and the key did reach the staging area (a confirmation will save it)
	code, m, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"text": "DEEPSEEK_API_KEY=" + key + "\n"})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	st, ok := e.srv.setupStages.Take(m["stageId"].(string))
	if !ok || st.Models[0].Key != key {
		t.Fatalf("staged %+v %v", st, ok)
	}
}

func TestSetupInspectZipOfPluginsModelsAndManifest(t *testing.T) {
	e := newSetupEnv(t)
	z := setupZip(t, map[string]string{
		"plugins.json": `{"desc":"我的一套音源","plugins":[{"name":"A","url":"a.js"},{"name":"B","url":"b.js"}]}`,
		"a.js":         setupPluginSrc("aaa"),
		"b.js":         setupPluginSrc("bbb"),
		"c.js":         setupPluginSrc("ccc"),
		".env":         "DEEPSEEK_API_KEY=sk-zip\n",
		"notes.md":     "read\n",
	})
	code, m, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{
		"data": base64.StdEncoding.EncodeToString(z), "filename": "bundle.zip"})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if m["name"] != "我的一套音源" {
		t.Errorf("name %q", m["name"])
	}
	plugins := listOf(m, "plugins")
	if len(plugins) != 3 {
		t.Fatalf("plugins %d: %s", len(plugins), raw)
	}
	for _, p := range plugins {
		pm := p.(map[string]any)
		if pm["stageId"] == "" || pm["kind"] != "install" || pm["origin"] != "file" || pm["source"] == "" {
			t.Errorf("%v", pm)
		}
		if _, ok := pm["caps"]; !ok {
			t.Errorf("the preview fields are not all there: %v", pm)
		}
	}
	models := listOf(m, "models")
	if len(models) != 1 || models[0].(map[string]any)["needsModel"] != true {
		t.Fatalf("models %v", models)
	}
	if len(listOf(m, "skipped")) != 1 {
		t.Fatalf("skipped %v", m["skipped"])
	}
	if m["stageId"] == "" || m["expiresAt"].(float64) == 0 {
		t.Fatalf("%v", m)
	}
}

// A batch of 25 plugins arrives whole (the old stage cap of 20 crowded the first ones out): every
// one of them can be installed after the last check.
func TestSetupInspectBatchOf25AllInstallable(t *testing.T) {
	e := newSetupEnv(t)
	files := map[string]string{}
	for i := 0; i < 25; i++ {
		files[fmt.Sprintf("p%02d.js", i)] = setupPluginSrc(fmt.Sprintf("p%02d", i))
	}
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(setupZip(t, files)), "filename": "25.zip"})
	if len(listOf(m, "plugins")) != 25 {
		t.Fatalf("plugins %d", len(listOf(m, "plugins")))
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	ok := 0
	for _, p := range listOf(res, "plugins") {
		if p.(map[string]any)["ok"] == true {
			ok++
		} else {
			t.Errorf("not installed: %v", p)
		}
	}
	if ok != 25 || len(e.srv.plugins.List()) != 25 {
		t.Fatalf("installed %d, listed %d", ok, len(e.srv.plugins.List()))
	}
}

// The largest batch the importer allows (32) on top of the single checks the user left pending.
func TestSetupInspectBatchOf32AfterSingleChecks(t *testing.T) {
	e := newSetupEnv(t)
	for i := 0; i < 20; i++ { // single checks nobody installed
		e.do(t, "POST", "/api/plugins/inspect", map[string]any{"text": setupPluginSrc(fmt.Sprintf("old%02d", i))})
	}
	files := map[string]string{}
	for i := 0; i < 32; i++ {
		files[fmt.Sprintf("p%02d.js", i)] = setupPluginSrc(fmt.Sprintf("p%02d", i))
	}
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(setupZip(t, files)), "filename": "32.zip"})
	if len(listOf(m, "plugins")) != 32 {
		t.Fatalf("plugins %d", len(listOf(m, "plugins")))
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	for _, p := range listOf(res, "plugins") {
		if p.(map[string]any)["ok"] != true {
			t.Fatalf("not installed: %v", p)
		}
	}
}

// A plugin the check refuses is a skipped entry, not a failure of the whole import.
func TestSetupInspectReportsRefusedPlugins(t *testing.T) {
	e := newSetupEnv(t)
	z := setupZip(t, map[string]string{
		"good.js":     setupPluginSrc("good"),
		"short.js":    "module.exports = { async search() { return []; } };", // no header: a MusicFree plugin
		"broken.js":   "// ==OpenTonePlugin==\n// @id Broken\n// @name x\n// @version 1.0.0\n// @api 1\n// ==/OpenTonePlugin==\n",
		"refused.env": "FOOBAR_API_KEY=sk-nobody\n",
	})
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(z), "filename": "mix.zip"})
	if len(listOf(m, "plugins")) != 1 {
		t.Fatalf("plugins %s", m["plugins"])
	}
	skipped := listOf(m, "skipped")
	if len(skipped) != 3 {
		t.Fatalf("skipped %v", skipped)
	}
	for _, s := range skipped {
		sm := s.(map[string]any)
		if sm["name"] == "" || sm["message"] == "" {
			t.Errorf("%v", sm)
		}
	}
}

// Two plugins with the same id in one import: the higher version is kept, the other is reported.
func TestSetupInspectSameIDKeepsHigherVersion(t *testing.T) {
	e := newSetupEnv(t)
	z := setupZip(t, map[string]string{"old.js": setupPluginSrcV("same", "1.0.0"), "new.js": setupPluginSrcV("same", "2.0.0")})
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(z), "filename": "dup.zip"})
	plugins := listOf(m, "plugins")
	if len(plugins) != 1 || plugins[0].(map[string]any)["version"] != "2.0.0" {
		t.Fatalf("%v", plugins)
	}
	skipped := listOf(m, "skipped")
	if len(skipped) != 1 || !strings.Contains(skipped[0].(map[string]any)["message"].(string), "2.0.0") {
		t.Fatalf("%v", skipped)
	}
}

func TestSetupInspectRejects(t *testing.T) {
	e := newSetupEnv(t)
	for name, body := range map[string]map[string]any{
		"nothing":      {},
		"text and url": {"text": "x", "url": "https://a.example/x.js"},
		"bad base64":   {"data": "not base64!"},
		"junk":         {"text": "今天天气不错。这是一篇文章，不是配置。"},
		"http link":    {"url": "http://example.com/a.js"},
		"loopback":     {"url": "https://127.0.0.1/a.js"},
		"too many":     {"data": base64.StdEncoding.EncodeToString(setupZip(t, manyModels(33))), "filename": "m.zip"},
	} {
		code, m, raw := e.do(t, "POST", "/api/setup/inspect", body)
		if code != 400 || m["error"] == nil {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
}

// The 16 MB limit holds for text too (it used to be cut by the body reader before the recogniser,
// which reads twice the limit for base64, could say so).
func TestSetupInspectInputOver16MB(t *testing.T) {
	e := newSetupEnv(t)
	text := "DEEPSEEK_API_KEY=sk-x\n# " + strings.Repeat("长", (16<<20)/3+2)
	code, _, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"text": text})
	if code != 400 || !strings.Contains(raw, "16 MB") {
		t.Fatalf("%d %s", code, raw)
	}
}

func manyModels(n int) map[string]string {
	items := make([]string, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, fmt.Sprintf(`{"baseURL":"https://s%d.example.com/v1","apiKey":"sk-%d","model":"m"}`, i, i))
	}
	return map[string]string{"models.json": "[" + strings.Join(items, ",") + "]"}
}

func TestSetupInspectLink(t *testing.T) {
	e := newSetupEnv(t)
	allowLoopback(t)
	// the fetch rules are the plugin link's: https only, so an http link is refused before anything
	// is downloaded (the https path is covered by internal/plugin's own tests). Plain http to this
	// machine is accepted only under the test flag (plugin.LinkAllowed), never to another host.
	code, _, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"url": "http://plugins.example.com/a.js"})
	if code != 400 || !strings.Contains(raw, "https") {
		t.Fatalf("http link: %d %s", code, raw)
	}
}

// ---- apply ----

func TestSetupApplyOnlyTheChosenItems(t *testing.T) {
	e := newSetupEnv(t)
	z := setupZip(t, map[string]string{
		"a.js":   setupPluginSrc("aaa"),
		"b.js":   setupPluginSrc("bbb"),
		".env":   "DEEPSEEK_API_KEY=sk-apply\n",
		"x.json": `{"baseURL":"https://api.example.com/v1","apiKey":"sk-other","model":"m1"}`,
	})
	m := e.inspect(t, map[string]any{"data": base64.StdEncoding.EncodeToString(z), "filename": "all.zip"})
	ids := stageIDs(m)
	if len(ids) != 2 || len(listOf(m, "models")) != 2 {
		t.Fatalf("%v", m)
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{
		"stageId": m["stageId"], "plugins": []string{ids[0]}, "models": []map[string]any{{"index": 1}},
	})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if pl := listOf(res, "plugins"); len(pl) != 1 || pl[0].(map[string]any)["ok"] != true {
		t.Fatalf("plugins %v", pl)
	}
	if got := e.srv.plugins.List(); len(got) != 1 {
		t.Fatalf("installed %v", got)
	}
	cfg := e.srv.agent.Config().Get()
	if len(cfg.Services) != 1 || cfg.Services[0].BaseURL != "https://api.example.com/v1" || cfg.Services[0].APIKey != "sk-other" {
		t.Fatalf("services %+v", cfg.Services)
	}
	// nothing was in use: the first imported service was put in use (activate omitted)
	if cfg.Active != cfg.Services[0].ID {
		t.Fatalf("active %q", cfg.Active)
	}
	// the stage is used up: a second confirmation of the same import is refused
	code, _, raw = e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": ids})
	if code != 400 || !strings.Contains(raw, "过期") || !strings.Contains(raw, "用过") {
		t.Fatalf("second apply: %d %s", code, raw)
	}
	// an unknown stage, a missing one
	if code, _, _ := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": "nope"}); code != 400 {
		t.Fatal("unknown stage accepted")
	}
	if code, _, _ := e.do(t, "POST", "/api/setup/apply", map[string]any{}); code != 400 {
		t.Fatal("no stage accepted")
	}
}

// One plugin failing to install does not stop the others.
func TestSetupApplyOnePluginFailsOthersGo(t *testing.T) {
	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"text": setupPluginSrc("aaa") + setupPluginSrc("bbb"), "filename": "two.js"})
	ids := stageIDs(m)
	if len(ids) != 2 {
		t.Fatalf("%v", ids)
	}
	// use up one stage behind the endpoint's back: installing it will fail, the other must not
	if _, err := e.srv.plugins.Install(ids[0], "user"); err != nil {
		t.Fatal(err)
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": ids})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	pl := listOf(res, "plugins")
	if len(pl) != 2 {
		t.Fatalf("%v", pl)
	}
	failures, ok := 0, 0
	for _, p := range pl {
		if p.(map[string]any)["ok"] == true {
			ok++
		} else {
			failures++
			if p.(map[string]any)["message"] == "" {
				t.Errorf("a failure without a reason: %v", p)
			}
		}
	}
	if ok != 1 || failures != 1 {
		t.Fatalf("ok %d failed %d", ok, failures)
	}
	if got := e.srv.plugins.List(); len(got) != 2 { // the one installed before, and the one by the import
		t.Fatalf("installed %+v", got)
	}
}

// A service with the same address and model is updated, not added; a service the import does not
// bring a key for keeps its key.
func TestSetupApplyUpdatesServiceAndKeepsItsKey(t *testing.T) {
	e := newSetupEnv(t)
	cfg := e.srv.agent.Config().Get()
	next, id := cfg.SaveService(agent.Service{BaseURL: "https://api.example.com/v1/", Model: "m1", APIKey: "sk-saved-old"}, true)
	if err := e.srv.agent.Config().Put(next); err != nil {
		t.Fatal(err)
	}
	m := e.inspect(t, map[string]any{"text": `{"baseURL":"https://api.example.com/v1","model":"m1"}`, "filename": "s.json"})
	models := listOf(m, "models")
	if len(models) != 1 || models[0].(map[string]any)["duplicateOf"] != id || models[0].(map[string]any)["hasKey"] != false {
		t.Fatalf("%v", models)
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "models": []map[string]any{{"index": 0}}})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if rm := listOf(res, "models"); len(rm) != 1 || rm[0].(map[string]any)["id"] != id {
		t.Fatalf("%v", rm)
	}
	got := e.srv.agent.Config().Get()
	if len(got.Services) != 1 {
		t.Fatalf("a duplicate was added: %+v", got.Services)
	}
	if got.Services[0].APIKey != "sk-saved-old" {
		t.Fatalf("the old key was lost: %+v", got.Services[0])
	}
	// a key that does come with the import replaces it
	m = e.inspect(t, map[string]any{"text": `{"baseURL":"https://api.example.com/v1","apiKey":"sk-new","model":"m1"}`})
	if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "models": []map[string]any{{"index": 0}}}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if got := e.srv.agent.Config().Get(); got.Services[0].APIKey != "sk-new" || len(got.Services) != 1 {
		t.Fatalf("%+v", got.Services)
	}
}

// A service whose input had no model gets the one the user picked in the confirmation.
func TestSetupApplyNeedsModelIsChosen(t *testing.T) {
	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"text": "OPENAI_API_KEY=sk-nomodel\nOPENAI_BASE_URL=https://api.openai.com/v1\n"})
	if listOf(m, "models")[0].(map[string]any)["needsModel"] != true {
		t.Fatalf("%v", m["models"])
	}
	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "models": []map[string]any{{"index": 0, "model": "gpt-4.1"}}})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if listOf(res, "models")[0].(map[string]any)["ok"] != true {
		t.Fatalf("%v", res)
	}
	if got := e.srv.agent.Config().Get(); got.Model != "gpt-4.1" {
		t.Fatalf("%+v", got)
	}
	// a service with no model whose user picked none cannot be saved: a readable reason, the rest goes on
	m = e.inspect(t, map[string]any{"text": "OPENAI_API_KEY=sk-nomodel\nOPENAI_BASE_URL=https://api.openai.com/v1\n"})
	code, res, raw = e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "models": []map[string]any{{"index": 0}}})
	if code != 200 || listOf(res, "models")[0].(map[string]any)["ok"] != false {
		t.Fatalf("%d %s", code, raw)
	}
	if !strings.Contains(listOf(res, "models")[0].(map[string]any)["message"].(string), "模型名") {
		t.Fatalf("%v", res)
	}
}

// activate picks the service to put in use, even over one already in use.
func TestSetupApplyActivate(t *testing.T) {
	e := newSetupEnv(t)
	cfg := e.srv.agent.Config().Get()
	next, _ := cfg.SaveService(agent.Service{BaseURL: "https://in-use.example.com/v1", Model: "m0", APIKey: "sk-0"}, true)
	if err := e.srv.agent.Config().Put(next); err != nil {
		t.Fatal(err)
	}
	m := e.inspect(t, map[string]any{"text": `[{"baseURL":"https://a.example.com/v1","apiKey":"sk-a","model":"ma"},{"baseURL":"https://b.example.com/v1","apiKey":"sk-b","model":"mb"}]`})
	// activate omitted and something is in use: nothing is switched
	code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"],
		"models": []map[string]any{{"index": 0}, {"index": 1}}})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	got := e.srv.agent.Config().Get()
	if len(got.Services) != 3 || got.BaseURL != "https://in-use.example.com/v1" {
		t.Fatalf("active changed without being asked: %+v", got)
	}
	// now ask for the second one
	m = e.inspect(t, map[string]any{"text": `[{"baseURL":"https://a.example.com/v1","apiKey":"sk-a","model":"ma"},{"baseURL":"https://c.example.com/v1","apiKey":"sk-c","model":"mc"}]`})
	activate := 1
	if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "activate": activate,
		"models": []map[string]any{{"index": 0}, {"index": 1}}}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if got := e.srv.agent.Config().Get(); got.BaseURL != "https://c.example.com/v1" {
		t.Fatalf("activate ignored: %+v", got)
	}
	// picking an item that was not imported is not an activation
	before := e.srv.agent.Config().Get().Active
	m = e.inspect(t, map[string]any{"text": `[{"baseURL":"https://d.example.com/v1","apiKey":"sk-d","model":"md"}]`})
	zero := 0
	if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "activate": zero}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if after := e.srv.agent.Config().Get().Active; after != before {
		t.Fatalf("an item that was not imported was activated: %q -> %q", before, after)
	}
}

// The two endpoints only take the app's own token.
func TestSetupRoutesAreAppOnly(t *testing.T) {
	e := newSetupEnv(t)
	agentTok := e.srv.AgentToken()
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/setup/inspect"}, {"POST", "/api/setup/apply"},
	} {
		if code, _, _ := e.doAs(t, "", c.method, c.path, map[string]any{"text": "DEEPSEEK_API_KEY=sk-x"}); code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", c.path, code)
		}
		if code, _, _ := e.doAs(t, agentTok, c.method, c.path, map[string]any{"text": "DEEPSEEK_API_KEY=sk-x"}); code != http.StatusUnauthorized {
			t.Errorf("%s with the agent credential: %d", c.path, code)
		}
		if code, _, _ := e.doAs(t, "wrong", c.method, c.path, map[string]any{"text": "DEEPSEEK_API_KEY=sk-x"}); code != http.StatusUnauthorized {
			t.Errorf("%s with a wrong token: %d", c.path, code)
		}
	}
	// and they are not tools: neither the assistant nor an external agent reaches them
	for _, tl := range e.srv.toolReg.All() {
		if strings.HasPrefix(tl.Name, "setup") || strings.Contains(tl.Name, "import") {
			t.Fatalf("a tool reaches the import: %s", tl.Name)
		}
	}
}

func TestSetupModelsHelpers(t *testing.T) {
	cfg := agent.Config{}
	cfg, _ = cfg.SaveService(agent.Service{BaseURL: "HTTPS://Api.Example.com/v1/", Model: "m1"}, false)
	if got := savedService(cfg, "https://api.example.com/v1", "m1"); got.ID == "" {
		t.Fatal("the same address spelled differently was not found")
	}
	if got := savedService(cfg, "https://api.example.com/v1", "m2"); got.ID != "" {
		t.Fatal("another model matched")
	}
	for url, want := range map[string]bool{
		"http://127.0.0.1:11434/v1": true, "http://localhost:1234/v1/": true, "https://api.example.com/v1": false,
		"http://10.0.0.2/v1": false,
	} {
		if got := isLocalURL(url); got != want {
			t.Errorf("isLocalURL(%q) = %v", url, got)
		}
	}
}

func allowLoopback(t *testing.T) {
	t.Helper()
	netguard.SetAllowLoopback(true)
	t.Cleanup(func() { netguard.SetAllowLoopback(false) })
}

// The staged import expires like a plugin check does.
func TestSetupStageTTL(t *testing.T) {
	old := setup.StageTTL
	setup.StageTTL = 0
	t.Cleanup(func() { setup.StageTTL = old })
	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"text": setupPluginSrc("ttl")})
	code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 400 || !strings.Contains(raw, "过期") {
		t.Fatalf("expired stage: %d %s", code, raw)
	}
	if len(e.srv.plugins.List()) != 0 {
		t.Fatal("installed from an expired import")
	}
}

// A setup code tells the window where to go, never what it carries; inspect takes the code as text.
func TestSetupCode(t *testing.T) {
	e := newSetupEnv(t)
	post := func(path string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		req.Header.Set("X-Token", "t")
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	const key = "sk-code-0123456789"
	code, err := setup.SealCode(setup.Bundle{Subscribe: "https://example.com/plugins.json",
		Text: "OPENAI_API_KEY=" + key + "\nOPENAI_BASE_URL=https://m.example.org/v1\nOPENAI_MODEL=x\n"})
	if err != nil {
		t.Fatal(err)
	}
	st, body := post("/api/setup/code", map[string]string{"code": code})
	if st != 200 || !strings.Contains(body, `"hasText":true`) || !strings.Contains(body, "example.com/plugins.json") || strings.Contains(body, key) {
		t.Fatalf("%d %s", st, body)
	}
	st, body = post("/api/setup/inspect", map[string]string{"text": code})
	if st != 200 || !strings.Contains(body, "m.example.org") || strings.Contains(body, key) {
		t.Fatalf("%d %s", st, body)
	}
	for _, path := range []string{"/api/setup/code", "/api/setup/inspect"} {
		if st, body := post(path, map[string]string{"code": code[:len(code)-2], "text": code[:len(code)-2]}); st != 400 || (path != "/api/setup/code" && !strings.Contains(body, "配置码")) {
			t.Fatalf("%s: %d %s", path, st, body)
		}
	}
	only, _ := setup.SealCode(setup.Bundle{Subscribe: "https://example.com/plugins.json"})
	if st, _ := post("/api/setup/inspect", map[string]string{"text": only}); st != 400 {
		t.Fatalf("a code without a setup text: %d", st)
	}
}
