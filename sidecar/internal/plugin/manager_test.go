package plugin

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

type mgrFixture struct {
	m         *Manager
	db        *store.DB
	reg       *provider.Registry
	dir       string
	settings  *SettingsFile
	installed []string
}

func newMgr(t *testing.T) *mgrFixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "opentone.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &mgrFixture{db: db, dir: dir, reg: provider.NewRegistry(&provider.Fake{IDVal: "netease", NameVal: "网易云"})}
	f.settings, _ = OpenSettings(filepath.Join(dir, "plugin-settings.json"))
	f.m = f.newManager()
	return f
}

func (f *mgrFixture) newManager() *Manager {
	m := NewManager(ManagerOptions{Dir: filepath.Join(f.dir, "plugins"), DB: f.db, Registry: f.reg, Settings: f.settings,
		AppVersion: "test", OnInstalled: func(id string) { f.installed = append(f.installed, id) }})
	return m
}

func pluginSrc(version, hosts, extra string) string {
	h := map[string]string{"version": version}
	if hosts != "" {
		h["hosts"] = hosts
	}
	return src(h, `module.exports = {
		settings: [{ key: "cookie", label: "Cookie", type: "password" }, { key: "mode", label: "模式", type: "select", options: ["a", "b"] }],
		async search(q) { ot.store.set("k", "v"); return [{ id: "1", name: q + "|" + ot.settings.get("cookie") + "|" + ot.settings.get("mode") }]; },
		`+extra+`
	};`)
}

func (f *mgrFixture) install(t *testing.T, s, origin string) *Info {
	t.Helper()
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: s, Origin: origin})
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	info, err := f.m.Install(pv.StageID, "user")
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	return info
}

func TestManagerLifecycle(t *testing.T) {
	f := newMgr(t)
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: pluginSrc("1.0.0", "a.example", ""), Origin: OriginFile})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Kind != "install" || pv.ID != "demo" || len(pv.NewHosts) != 1 || !pv.Caps.Search || pv.Caps.URL || len(pv.Settings) != 2 || pv.Origin != "file" {
		t.Fatalf("preview %+v", pv)
	}
	if _, ok := f.reg.Get("demo"); ok {
		t.Fatal("inspect must not register")
	}
	info, err := f.m.Install(pv.StageID, "user")
	if err != nil || !info.Enabled || !info.Running || info.CreatedBy != "user" {
		t.Fatalf("install %+v %v", info, err)
	}
	if _, err := f.m.Install(pv.StageID, "user"); err != ErrStageGone {
		t.Fatalf("stage reuse: %v", err)
	}
	if len(f.installed) != 1 || f.installed[0] != "demo" {
		t.Fatalf("OnInstalled %v", f.installed)
	}
	p, ok := f.reg.Get("demo")
	if !ok || !provider.IsPlugin(p) {
		t.Fatal("not registered")
	}
	if infos := f.reg.Infos(); infos[len(infos)-1].ID != "demo" || !infos[len(infos)-1].Plugin || infos[len(infos)-1].Version != "1.0.0" || !infos[len(infos)-1].DefaultEnabled {
		t.Fatalf("infos %+v", infos)
	}
	// settings
	if _, err := f.m.PutSettings("demo", map[string]*string{"mode": ptr("c")}); err == nil {
		t.Fatal("select value outside options accepted")
	}
	if _, err := f.m.PutSettings("demo", map[string]*string{"nope": ptr("x")}); err == nil {
		t.Fatal("undeclared setting accepted")
	}
	views, err := f.m.PutSettings("demo", map[string]*string{"cookie": ptr("SESSION=secret1"), "mode": ptr("b")})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.Key == "cookie" && (v.Value != nil || !v.Set) {
			t.Fatalf("password leaked or unset: %+v", v)
		}
		if v.Key == "mode" && (v.Value == nil || *v.Value != "b") {
			t.Fatalf("mode %+v", v)
		}
	}
	songs, _, err := p.Search(context.Background(), "q", 1, 1)
	if err != nil || songs[0].Name != "q|SESSION=secret1|b" {
		t.Fatalf("search %v %v", songs, err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "plugin-settings.json")); !strings.Contains(string(b), "secret1") {
		t.Fatal("settings not saved")
	}
	if st, _ := os.Stat(filepath.Join(f.dir, "plugin-settings.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("settings file mode %v", st.Mode())
	}
	// keep the password with nil, clear the mode with ""
	if _, err := f.m.PutSettings("demo", map[string]*string{"cookie": nil, "mode": ptr("")}); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.settings.Get("demo", "cookie"); v != "SESSION=secret1" {
		t.Fatal("nil must keep the value")
	}
	if _, ok := f.settings.Get("demo", "mode"); ok {
		t.Fatal(`"" must clear the value`)
	}

	// upgrade with a new host
	pv2, err := f.m.Inspect(context.Background(), InspectInput{Text: pluginSrc("1.1.0", "a.example, b.example", ""), Origin: OriginText})
	if err != nil || pv2.Kind != "upgrade" || pv2.OldVersion != "1.0.0" || len(pv2.NewHosts) != 1 || pv2.NewHosts[0] != "b.example" {
		t.Fatalf("upgrade preview %+v %v", pv2, err)
	}
	if _, err := f.m.Install(pv2.StageID, "mcp:claude"); err != nil {
		t.Fatal(err)
	}
	if pv3, _ := f.m.Inspect(context.Background(), InspectInput{Text: pluginSrc("1.0.0", "a.example", "")}); pv3.Kind != "downgrade" {
		t.Fatalf("downgrade kind %s", pv3.Kind)
	}
	if pv4, _ := f.m.Inspect(context.Background(), InspectInput{Text: pluginSrc("1.1.0", "a.example, b.example", "")}); pv4.Kind != "reinstall" || len(pv4.NewHosts) != 0 {
		t.Fatalf("reinstall %+v", pv4)
	}
	if len(f.installed) != 1 {
		t.Fatal("upgrade must not call OnInstalled")
	}
	row, _ := f.db.LivePlugin("demo")
	if row.Version != "1.1.0" || row.CreatedBy != "user" || row.UpdatedBy != "mcp:claude" || row.Origin != "text" {
		t.Fatalf("row %+v", row)
	}
	p, _ = f.reg.Get("demo")
	if p.(*Provider).PluginVersion() != "1.1.0" {
		t.Fatal("registry not updated")
	}

	// disable / enable
	if info, err := f.m.SetEnabled("demo", false, "user"); err != nil || info.Running || info.Enabled {
		t.Fatalf("disable %+v %v", info, err)
	}
	if _, ok := f.reg.Get("demo"); ok {
		t.Fatal("disabled plugin still registered")
	}
	if info, err := f.m.SetEnabled("demo", true, "user"); err != nil || !info.Running {
		t.Fatalf("enable %+v %v", info, err)
	}

	// restart: loads from table + file
	f.m.Close()
	f.reg.Remove("demo")
	f.m = f.newManager()
	if err := f.m.LoadAll(); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.reg.Get("demo"); !ok {
		t.Fatal("not restored after restart")
	}

	// uninstall
	if err := f.m.Uninstall("demo", "user"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.reg.Get("demo"); ok {
		t.Fatal("uninstalled plugin still registered")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "plugins", "demo.js")); !os.IsNotExist(err) {
		t.Fatal("file left behind")
	}
	if _, ok, _ := f.db.PluginKVGet("plugin:demo:k"); ok {
		t.Fatal("store not cleared")
	}
	if _, ok := f.settings.Get("demo", "cookie"); ok {
		t.Fatal("settings not cleared")
	}
	if row, _ := f.db.LivePlugin("demo"); row != nil {
		t.Fatal("row still live")
	}
	// reinstall = new row, OnInstalled again
	f.install(t, pluginSrc("1.0.0", "", ""), OriginFile)
	if len(f.installed) != 2 {
		t.Fatal("reinstall after uninstall is a new install")
	}
}

func TestManagerRefusesTamperedFile(t *testing.T) {
	f := newMgr(t)
	f.install(t, pluginSrc("1.0.0", "", ""), OriginFile)
	path := filepath.Join(f.dir, "plugins", "demo.js")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(b, []byte("\n// changed")...), 0o600); err != nil {
		t.Fatal(err)
	}
	f.m.Close()
	f.reg.Remove("demo")
	f.m = f.newManager()
	_ = f.m.LoadAll()
	info, _ := f.m.Get("demo")
	if info.Running || !strings.Contains(info.Error, "不一致") {
		t.Fatalf("tampered file loaded: %+v", info)
	}
	if _, ok := f.reg.Get("demo"); ok {
		t.Fatal("tampered plugin registered")
	}
}

func TestManagerInspectRejects(t *testing.T) {
	f := newMgr(t)
	for name, s := range map[string]string{
		"reserved": src(map[string]string{"id": "local"}, "module.exports = { search(){} }"),
		"empty":    "  ",
		"broken":   src(nil, "module.exports = {"),
	} {
		if _, err := f.m.Inspect(context.Background(), InspectInput{Text: s}); err == nil {
			t.Errorf("%s accepted", name)
		} else if _, ok := err.(*ParseError); !ok {
			t.Errorf("%s: %T %v", name, err, err)
		}
	}
	for name, u := range map[string]string{"http": "http://example.com/a.js", "garbage": "::"} {
		if _, err := f.m.Inspect(context.Background(), InspectInput{URL: u}); err == nil {
			t.Errorf("%s link accepted", name)
		}
	}
}

func TestManagerInspectByLink(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo.js":
			w.Write([]byte(pluginSrc("2.0.0", "", "")))
		case "/big.js":
			w.Write([]byte(strings.Repeat("x", MaxSourceBytes+1)))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	allowLoopback(t)
	f := newMgr(t)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	f.m.o.Fetch = &http.Client{Transport: tr}
	pv, err := f.m.Inspect(context.Background(), InspectInput{URL: srv.URL + "/demo.js"})
	if err != nil || pv.Origin != "url" || pv.SourceURL != srv.URL+"/demo.js" || pv.Version != "2.0.0" {
		t.Fatalf("%+v %v", pv, err)
	}
	for _, p := range []string{"/big.js", "/loop", "/missing.js"} {
		if _, err := f.m.Inspect(context.Background(), InspectInput{URL: srv.URL + p}); err == nil {
			t.Errorf("%s accepted", p)
		}
	}
}

func TestManagerLinkRefusesLoopback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer srv.Close()
	f := newMgr(t) // default guarded client; loopback not allowed
	_, err := f.m.Inspect(context.Background(), InspectInput{URL: srv.URL + "/a.js"})
	if err == nil || !strings.Contains(err.Error(), "本机或内网") {
		t.Fatalf("got %v", err)
	}
}

func ptr(s string) *string { return &s }

// A batch longer than the single-inspection stage cap (maxStages = 20) must arrive whole: every stage
// of the batch is still installable after the last plugin was checked. This is what the setup importer
// used to break: 25 plugins crowded each other out and the first ones could not be installed.
func TestInspectBatchIsNotCrowdedOut(t *testing.T) {
	f := newMgr(t)
	const n = 25
	in := make([]BatchInspectInput, n)
	for i := range in {
		in[i] = BatchInspectInput{Text: batchPluginSrc(i), Origin: OriginFile}
	}
	_, pvs, errs := f.m.InspectBatch(context.Background(), in)
	for i := range in {
		if errs[i] != nil {
			t.Fatalf("plugin %d: %v", i, errs[i])
		}
	}
	installed := 0
	for _, pv := range pvs {
		if _, err := f.m.Install(pv.StageID, "user"); err != nil {
			t.Fatalf("%s: install: %v", pv.ID, err)
		}
		installed++
	}
	if installed != n || len(f.m.List()) != n {
		t.Fatalf("installed %d, listed %d", installed, len(f.m.List()))
	}
}

// Single inspections keep the old cap, and they never take a batch's stages with them.
func TestInspectBatchSurvivesSingleInspections(t *testing.T) {
	f := newMgr(t)
	const n = 22
	in := make([]BatchInspectInput, n)
	for i := range in {
		in[i] = BatchInspectInput{Text: batchPluginSrc(i), Origin: OriginFile}
	}
	_, pvs, errs := f.m.InspectBatch(context.Background(), in)
	for i := range in {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
	}
	for i := 0; i < 30; i++ { // more single inspections than the cap allows
		s := src(map[string]string{"id": fmt.Sprintf("single%02d", i), "name": "单人"},
			`module.exports = { async search() { return []; } };`)
		if _, err := f.m.Inspect(context.Background(), InspectInput{Text: s, Origin: OriginFile}); err != nil {
			t.Fatal(err)
		}
	}
	for _, pv := range pvs {
		if _, err := f.m.Install(pv.StageID, "user"); err != nil {
			t.Fatalf("%s after single inspections: %v", pv.ID, err)
		}
	}
}

func batchPluginSrc(i int) string {
	id := fmt.Sprintf("b%02d", i)
	return src(map[string]string{"id": id, "name": "批量" + id}, `module.exports = { async search() { return []; } };`)
}

// The whole batch limit: the largest batch the importer makes (32) on top of stages a user left
// behind. The oldest single inspections make room first; the batch is never refused.
func TestInspectBatchAfterSinglesStillArrivesWhole(t *testing.T) {
	f := newMgr(t)
	for i := 0; i < 30; i++ { // singles nobody installed: 20 are kept, the rest already dropped
		s := src(map[string]string{"id": fmt.Sprintf("old%02d", i), "name": "单人"},
			`module.exports = { async search() { return []; } };`)
		if _, err := f.m.Inspect(context.Background(), InspectInput{Text: s, Origin: OriginFile}); err != nil {
			t.Fatal(err)
		}
	}
	in := make([]BatchInspectInput, 32)
	for i := range in {
		in[i] = BatchInspectInput{Text: batchPluginSrc(i), Origin: OriginFile}
	}
	_, pvs, errs := f.m.InspectBatch(context.Background(), in)
	for i := range in {
		if errs[i] != nil {
			t.Fatalf("plugin %d of the batch: %v", i, errs[i])
		}
		if _, err := f.m.Install(pvs[i].StageID, "user"); err != nil {
			t.Fatalf("%s: %v", pvs[i].ID, err)
		}
	}
	if n := len(f.m.List()); n != 32 {
		t.Fatalf("installed %d", n)
	}
}

// Single inspections keep their own cap (maxStages = 20): the oldest goes first.
func TestSingleInspectStagesAreCapped(t *testing.T) {
	f := newMgr(t)
	var first string
	for i := 0; i < maxStages+5; i++ {
		s := src(map[string]string{"id": fmt.Sprintf("one%02d", i), "name": "单人"},
			`module.exports = { async search() { return []; } };`)
		pv, err := f.m.Inspect(context.Background(), InspectInput{Text: s, Origin: OriginFile})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = pv.StageID
		}
	}
	f.m.mu.Lock()
	n := len(f.m.stages)
	f.m.mu.Unlock()
	if n != maxStages {
		t.Fatalf("stages %d, want %d", n, maxStages)
	}
	// the newest is still installable, the oldest is gone
	if _, err := f.m.Install(batchStageID(t, f), "user"); err != nil {
		t.Fatalf("newest stage: %v", err)
	}
	if _, err := f.m.Install(first, "user"); err != ErrStageGone {
		t.Fatalf("oldest stage: %v, want ErrStageGone", err)
	}
}

// batchStageID returns the stage of the last single inspection.
func batchStageID(t *testing.T, f *mgrFixture) string {
	t.Helper()
	var newest *stage
	for _, st := range f.m.stages {
		if st.batch == "" && (newest == nil || st.stagedAt.After(newest.stagedAt)) {
			newest = st
		}
	}
	if newest == nil {
		t.Fatal("no single stage")
	}
	return newest.id
}

// @updateURL / @downloadURL are kept on the install; a plugin installed from a link without them
// gets that link as its update address; a file or pasted code gets none.
func TestInstallKeepsUpdateAddress(t *testing.T) {
	f := newMgr(t)
	hdr := map[string]string{"id": "upd", "name": "更新", "updateURL": "https://example.com/upd.meta.json",
		"downloadURL": "https://example.com/upd.js"}
	pv, err := f.m.Inspect(context.Background(), InspectInput{Text: src(hdr, `module.exports = { async search() { return []; } };`), Origin: OriginFile})
	if err != nil {
		t.Fatal(err)
	}
	if pv.UpdateURL != "https://example.com/upd.meta.json" || pv.DownloadURL != "https://example.com/upd.js" {
		t.Fatalf("preview %+v", pv)
	}
	info, err := f.m.Install(pv.StageID, "user")
	if err != nil {
		t.Fatal(err)
	}
	if info.UpdateURL != "https://example.com/upd.meta.json" || info.DownloadURL != "https://example.com/upd.js" {
		t.Fatalf("info %+v", info)
	}
	// the row is what a restart reads
	if got, _ := f.db.LivePlugin("upd"); got == nil || got.UpdateURL != "https://example.com/upd.meta.json" {
		t.Fatalf("row %+v", got)
	}

	// from a link, the header says nothing: the link is the update address
	allowLoopback(t) // the test server listens on 127.0.0.1
	body := src(map[string]string{"id": "linked", "name": "链接"}, `module.exports = { async search() { return []; } };`)
	client := upstreamTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	f.m.o.Fetch = client
	pv, err = f.m.Inspect(context.Background(), InspectInput{URL: "https://plugins.example.com/linked.js"})
	if err != nil {
		t.Fatal(err)
	}
	if pv.UpdateURL != "https://plugins.example.com/linked.js" || pv.DownloadURL != "https://plugins.example.com/linked.js" {
		t.Fatalf("link preview %+v", pv)
	}
	if info, err = f.m.Install(pv.StageID, "user"); err != nil || info.UpdateURL != "https://plugins.example.com/linked.js" {
		t.Fatalf("link install %+v %v", info, err)
	}

	// a header that does say it wins over the link
	hdr["id"], hdr["name"] = "linked2", "链接二"
	hdr["updateURL"], hdr["downloadURL"] = "https://example.com/l2.meta.json", "https://example.com/l2.js"
	pv, err = f.m.Inspect(context.Background(), InspectInput{Text: src(hdr, `module.exports = { async search() { return []; } };`), Origin: OriginText, URL: ""})
	if err != nil || pv.UpdateURL != "https://example.com/l2.meta.json" {
		t.Fatalf("header wins %+v %v", pv, err)
	}

	// pasted code without a header: no update address at all
	pv, err = f.m.Inspect(context.Background(), InspectInput{Text: src(map[string]string{"id": "plain", "name": "普通"}, `module.exports = { async search() { return []; } };`)})
	if err != nil || pv.UpdateURL != "" || pv.DownloadURL != "" {
		t.Fatalf("plain %+v %v", pv, err)
	}
}

// A link that leads to a zip is fetched whole (up to 16 MB, so a bundled import comes through); a
// single plugin file is still 1 MB. A manifest's entries are downloaded a few at a time, and the whole
// manifest has one deadline: a server that never answers cannot hold the import past it.
func TestFetchLimitsAndManifestDeadline(t *testing.T) {
	zipBody := "PK\x03\x04" + strings.Repeat("z", 2<<20) // 2 MB: over the plugin limit, inside the zip limit
	var mu sync.Mutex
	slow, inFlight, peak := 0, 0, 0
	slowClient := upstreamTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()
		switch r.URL.Path {
		case "/bundle.zip":
			_, _ = w.Write([]byte(zipBody))
		case "/slow":
			mu.Lock()
			slow++
			mu.Unlock()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			http.NotFound(w, r)
		}
	}))
	allowLoopback(t)
	f := newMgr(t)
	f.m.o.Fetch = slowClient
	oldTimeout, oldTotal := fetchTimeout, manifestTimeout
	fetchTimeout, manifestTimeout = 100*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { fetchTimeout, manifestTimeout = oldTimeout, oldTotal })

	if got, err := f.m.FetchFile(context.Background(), "https://plugins.example.com/bundle.zip", MaxZipBytes, "压缩包"); err != nil || len(got) != len(zipBody) {
		t.Fatalf("zip: %d bytes, %v", len(got), err)
	}
	if _, err := f.m.FetchFile(context.Background(), "https://plugins.example.com/bundle.zip", MaxSourceBytes, "插件"); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("a plugin link took 2 MB: %v", err)
	}

	mu.Lock()
	peak = 0
	mu.Unlock()
	links := make([]string, 8)
	for i := range links {
		links[i] = "https://plugins.example.com/slow"
	}
	start := time.Now()
	out := f.m.FetchMany(context.Background(), links, MaxSourceBytes, "插件")
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("the manifest took %v past its 300 ms deadline", took)
	}
	failed := 0
	for i, r := range out {
		if r.Err != nil {
			failed++
		}
		if r.Text != "" && r.Err != nil {
			t.Fatalf("%d: text and error", i)
		}
	}
	if failed != len(links) {
		t.Fatalf("%d of %d downloads failed; they should all time out", failed, len(links))
	}
	mu.Lock()
	n, p := slow, peak
	mu.Unlock()
	if n == 0 {
		t.Fatal("no request reached the server")
	}
	if p > manifestDownloads {
		t.Fatalf("%d requests in flight at once (max %d)", p, manifestDownloads)
	}
}
