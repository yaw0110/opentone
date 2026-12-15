package plugin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Reading exports runs plugin code: a getter that never returns or throws must not hang or crash Load.
func TestLoadGuardsExportGetters(t *testing.T) {
	shrink(t, &LoadTimeout, 200*time.Millisecond)
	for name, body := range map[string]string{
		"spinning getter": `module.exports = {}; Object.defineProperty(module.exports, "search", { enumerable: true, get() { for (;;) {} } });`,
		"throwing getter": `module.exports = {}; Object.defineProperty(module.exports, "search", { get() { throw new Error("boom"); } });`,
		"throwing toJSON": `module.exports = { search() {}, stream: { toJSON() { throw new Error("x"); } } };`,
		"spinning proxy":  `module.exports = new Proxy({}, { get() { for (;;) {} } });`,
	} {
		t0 := time.Now()
		_, err := Load(src(nil, body), newEnv().Env)
		if _, ok := err.(*ParseError); !ok {
			t.Errorf("%s: want *ParseError, got %T %v", name, err, err)
		}
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("%s: Load took %v", name, d)
		}
	}
}

// url() and covers are held to @hosts (the install confirmation's site list), redirects too.
func TestFetchesStayInsideHosts(t *testing.T) {
	p := mustLoad(t, src(map[string]string{"hosts": "api.x.example, *.cdn.x.example"}, `module.exports = {
		async search() { return [
			{ id: "1", name: "a", cover: "https://img.cdn.x.example/1.jpg" },
			{ id: "2", name: "b", cover: "https://tracker.example/1.jpg" },
		]; },
		async url(song) {
			if (song.id === "out") return "https://evil.example/a.mp3?pw=" + "secret";
			if (song.id === "port") return "https://a.cdn.x.example:9000/a.mp3";
			return "https://a.cdn.x.example/a.mp3";
		},
	};`), newEnv().Env)
	a := NewProvider(p)
	songs, _, err := a.Search(context.Background(), "", 1, 2)
	if err != nil || songs[0].Cover == "" || songs[1].Cover != "" {
		t.Fatalf("covers %+v %v", songs, err)
	}
	for _, id := range []string{"out", "port"} {
		s := songWithID(id)
		if _, err := a.URL(&s); CodeOf(err) != CodeBadResult {
			t.Errorf("%s: want bad result, got %v", id, err)
		}
	}
	ok := songWithID("ok")
	if _, err := a.URL(&ok); err != nil {
		t.Fatal(err)
	}
	// the fetch client refuses redirects that leave @hosts
	c := a.FetchClient()
	req, _ := http.NewRequest("GET", "https://evil.example/x", nil)
	if err := c.CheckRedirect(req, []*http.Request{req}); err == nil {
		t.Fatal("redirect out of @hosts allowed")
	}
	req2, _ := http.NewRequest("GET", "https://b.cdn.x.example/x", nil)
	if err := c.CheckRedirect(req2, []*http.Request{req2}); err != nil {
		t.Fatalf("redirect inside @hosts refused: %v", err)
	}
}

// A plugin saved with a byte-order mark installs and loads again after a restart.
func TestManagerBOMFileSurvivesRestart(t *testing.T) {
	f := newMgr(t)
	f.install(t, "\uFEFF"+pluginSrc("1.0.0", "", ""), OriginFile)
	f.m.Close()
	f.reg.Remove("demo")
	f.m = f.newManager()
	_ = f.m.LoadAll()
	if info, _ := f.m.Get("demo"); !info.Running || info.Error != "" {
		t.Fatalf("after restart: %+v", info)
	}
}

// A broken plugin-settings.json is kept aside, not overwritten.
func TestSettingsCorruptFileKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plugin-settings.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSettings(path)
	if err == nil {
		t.Fatal("want an error for a broken file")
	}
	if err := s.Replace("x", map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	m, _ := filepath.Glob(path + ".corrupt-*")
	if len(m) != 1 {
		t.Fatalf("corrupt file not kept: %v", m)
	}
	if b, _ := os.ReadFile(m[0]); !strings.Contains(string(b), "broken") {
		t.Fatal("kept file changed")
	}
}

// SetEnabled loads plugin code without holding the manager lock: the list stays readable meanwhile.
func TestEnableDoesNotBlockList(t *testing.T) {
	shrink(t, &LoadTimeout, 1500*time.Millisecond)
	f := newMgr(t)
	slow := src(nil, `const t0 = Date.now(); while (Date.now() - t0 < 600) {} module.exports = { search() { return []; } };`)
	f.install(t, slow, OriginFile)
	if _, err := f.m.SetEnabled("demo", false, "user"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = f.m.SetEnabled("demo", true, "user")
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	t0 := time.Now()
	_ = f.m.List()
	if d := time.Since(t0); d > 200*time.Millisecond {
		t.Fatalf("List blocked %v while a plugin loaded", d)
	}
	<-done
	if info, _ := f.m.Get("demo"); !info.Running {
		t.Fatalf("not running after enable: %+v", info)
	}
}
