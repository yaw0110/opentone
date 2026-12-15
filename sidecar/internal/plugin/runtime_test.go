package plugin

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

const okBody = `
module.exports = {
  stream: { ext: "m4a", headers: { Referer: "https://x.example/" } },
  settings: [{ key: "cookie", label: "Cookie", type: "password" }, { key: "region", label: "地区", type: "select", options: ["cn","global"], default: "cn" }],
  async search(q, page, size) { return { songs: [{ id: 1, name: q, artist: "A", duration: 200.4, extra: { k: "v", playable: "false" } }], hasMore: page < 2 }; },
  async url(song, quality) { return { url: "https://cdn.x.example/" + song.id + ".mp3?q=" + quality + "&k=" + song.extra.k, headers: { Cookie: "a=1" } }; },
  async lyrics(song) { return "[00:01.00]hi"; },
};`

func TestLoadAndCall(t *testing.T) {
	env := newEnv()
	p := mustLoad(t, src(map[string]string{"hosts": "cdn.x.example"}, okBody), env.Env)
	if !p.Exports["search"] || !p.Exports["url"] || p.Exports["toplists"] || len(p.Settings) != 2 || p.Stream.Ext != "m4a" {
		t.Fatalf("decls: %+v %+v %+v", p.Exports, p.Settings, p.Stream)
	}
	c := CapsOf(p.Exports)
	if !c.Search || !c.URL || !c.Download || !c.Lyrics || c.Toplist || c.Playlist {
		t.Fatalf("caps %+v", c)
	}
	a := NewProvider(p)
	songs, more, err := a.Search(context.Background(), "晴天", 1, 30)
	if err != nil || !more || len(songs) != 1 {
		t.Fatalf("search: %v %v %v", songs, more, err)
	}
	s := songs[0]
	if s.ID != "1" || s.Name != "晴天" || s.Source != "demo" || s.Duration != 200 || s.Extra["k"] != "v" || s.Extra["playable"] != "" {
		t.Fatalf("song %+v", s)
	}
	ur, err := a.URLWithQuality(&s, "high")
	if err != nil || ur.URL != "https://cdn.x.example/1.mp3?q=high&k=v" || ur.Headers["Cookie"] != "a=1" {
		t.Fatalf("url %+v %v", ur, err)
	}
	if l, err := a.Lyrics(&s); err != nil || l != "[00:01.00]hi" {
		t.Fatalf("lyrics %q %v", l, err)
	}
	if sp := a.StreamPolicy(); sp.DefaultExt != "m4a" || sp.CacheFirst {
		t.Fatalf("policy %+v", sp)
	}
	if h := a.ProxyHeaders(); h["Referer"] != "https://x.example/" || h["User-Agent"] == "" {
		t.Fatalf("headers %v", h)
	}
	if tl, err := a.Toplists(); err != nil || len(tl) != 0 {
		t.Fatalf("toplists of a plugin without them: %v %v", tl, err)
	}
}

func TestLoadRejects(t *testing.T) {
	shrink(t, &LoadTimeout, 200*time.Millisecond)
	cases := map[string]string{
		"syntax":          src(nil, "module.exports = {"),
		"neither":         src(nil, "module.exports = { lyrics(){} }"),
		"loop":            src(nil, "for(;;){}"),
		"net at load":     src(map[string]string{"hosts": "x.example"}, "ot.http.get('https://x.example/'); module.exports={search(){}}"),
		"setting at load": src(nil, "ot.settings.get('a'); module.exports={search(){}}"),
		"throw":           src(nil, "throw new Error('boom')"),
		"bad stream":      src(nil, "module.exports={search(){}, stream:{ext:'../x'}}"),
		"bad header":      src(nil, "module.exports={search(){}, stream:{headers:{'Bad Name':'x'}}}"),
		"bad setting":     src(nil, "module.exports={search(){}, settings:[{key:'a',label:'A',type:'color'}]}"),
		"select no opts":  src(nil, "module.exports={search(){}, settings:[{key:'a',label:'A',type:'select'}]}"),
		"exports null":    src(nil, "module.exports = null"),
	}
	for name, s := range cases {
		t0 := time.Now()
		_, err := Load(s, newEnv().Env)
		if err == nil {
			t.Errorf("%s: want error", name)
		} else if _, ok := err.(*ParseError); !ok {
			t.Errorf("%s: want *ParseError, got %T %v", name, err, err)
		}
		if time.Since(t0) > 2*time.Second {
			t.Errorf("%s: took %v", name, time.Since(t0))
		}
	}
}

func TestSandboxGlobals(t *testing.T) {
	p := mustLoad(t, src(nil, `module.exports = { async search() {
		return { songs: [{ id: "x", name: [typeof require, typeof fetch, typeof setTimeout, typeof XMLHttpRequest, typeof process].join(",") }] };
	} }`), newEnv().Env)
	songs, _, err := NewProvider(p).Search(context.Background(), "", 1, 1)
	if err != nil || songs[0].Name != "undefined,undefined,undefined,undefined,undefined" {
		t.Fatalf("%v %v", songs, err)
	}
}

func TestTimeoutsAndReuse(t *testing.T) {
	shrink(t, &SearchTimeout, 200*time.Millisecond)
	p := mustLoad(t, src(nil, `
	let n = 0;
	module.exports = { async search(q) {
		if (q === "spin") for(;;){}
		if (q === "spinAfterAwait") { await ot.sleep(10); for(;;){} }
		if (q === "hang") await new Promise(() => {});
		if (q === "recurse") { const f = () => f(); f(); }
		if (q === "regex") { await ot.sleep(1); /^(a+)+$/.test("a".repeat(40) + "b"); }
		return { songs: [{ id: "ok", name: "ok" }] };
	} }`), newEnv().Env)
	a := NewProvider(p)
	BreakerFailures = 100
	t.Cleanup(func() { BreakerFailures = 5 })
	for _, q := range []string{"spin", "spinAfterAwait", "hang"} {
		t0 := time.Now()
		_, _, err := a.Search(context.Background(), q, 1, 1)
		if CodeOf(err) != CodeTimeout {
			t.Errorf("%s: want timeout, got %v", q, err)
		}
		if d := time.Since(t0); d > time.Second {
			t.Errorf("%s: returned after %v", q, d)
		}
		if _, _, err := a.Search(context.Background(), "fine", 1, 1); err != nil {
			t.Errorf("after %s: %v", q, err)
		}
	}
	if _, _, err := a.Search(context.Background(), "recurse", 1, 1); CodeOf(err) != CodeScript {
		t.Errorf("recursion: want script error, got %v", err)
	}
	// regex: the caller returns at the deadline; the VM is stuck until the 1 s match bound, then exits.
	t0 := time.Now()
	_, _, err := a.Search(context.Background(), "regex", 1, 1)
	if CodeOf(err) != CodeTimeout || time.Since(t0) > time.Second {
		t.Fatalf("regex: %v after %v", err, time.Since(t0))
	}
	if p.Stuck() != 1 {
		t.Fatalf("stuck = %d", p.Stuck())
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.Stuck() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if p.Stuck() != 0 {
		t.Fatal("regex VM never finished: regexp2.DefaultMatchTimeout not applied?")
	}
}

func TestStuckLimit(t *testing.T) {
	shrink(t, &SearchTimeout, 100*time.Millisecond)
	old := MaxStuckVMs
	MaxStuckVMs = 1
	t.Cleanup(func() { MaxStuckVMs = old })
	p := mustLoad(t, src(nil, `module.exports = { async search() { /^(a+)+$/.test("a".repeat(40) + "b"); return []; } }`), newEnv().Env)
	a := NewProvider(p)
	_, _, _ = a.Search(context.Background(), "", 1, 1)
	if _, _, err := a.Search(context.Background(), "", 1, 1); CodeOf(err) != CodeBusy {
		t.Fatalf("want busy, got %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if p.Stuck() != 0 {
		t.Fatal("still stuck")
	}
}

func TestCancelIsNotTimeout(t *testing.T) {
	p := mustLoad(t, src(nil, `module.exports = { async search() { await new Promise(() => {}); } }`), newEnv().Env)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, _, err := NewProvider(p).Search(ctx, "", 1, 1)
	if CodeOf(err) != CodeCanceled {
		t.Fatalf("want canceled, got %v", err)
	}
}

func TestErrorsAndRecovery(t *testing.T) {
	p := mustLoad(t, src(nil, `module.exports = {
		async search(q) {
			if (q === "vip") throw ot.error("vip_required", "需要会员 secret-detail");
			if (q === "odd") throw ot.error("whatever", "x");
			if (q === "plain") throw new Error("plain failure");
			if (q === "str") throw "a string";
			if (q === "bad") return { songs: [{ name: "no id" }] };
			if (q === "big") return { songs: [{ id: "1", name: "x", extra: { a: "x".repeat(3000) } }] };
			return [{ id: "1", name: "ok" }];
		},
		async url(song) { if (song.id === "f") return "ftp://x"; return { url: "" }; },
	}`), newEnv().Env)
	a := NewProvider(p)
	BreakerFailures = 100
	t.Cleanup(func() { BreakerFailures = 5 })
	for q, code := range map[string]string{"vip": CodeVIPRequired, "odd": CodeScript, "plain": CodeScript, "str": CodeScript,
		"bad": CodeBadResult, "big": CodeBadResult} {
		_, _, err := a.Search(context.Background(), q, 1, 1)
		if CodeOf(err) != code {
			t.Errorf("%s: want %s, got %v", q, code, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-detail") {
			t.Errorf("%s: plugin detail leaked into the user message", q)
		}
	}
	if s, _, err := a.Search(context.Background(), "", 1, 1); err != nil || s[0].Name != "ok" {
		t.Fatalf("plain array result: %v %v", s, err)
	}
	if _, err := a.URL(&songF); CodeOf(err) != CodeBadResult {
		t.Errorf("ftp url: %v", err)
	}
	if _, err := a.URL(&songX); CodeOf(err) != CodeNotFound {
		t.Errorf("empty url: %v", err)
	}
}

func TestPoolConcurrency(t *testing.T) {
	p := mustLoad(t, src(nil, `let calls = 0;
	module.exports = { async search(q) { calls++; await ot.sleep(30); return [{ id: q, name: q }]; } }`), newEnv().Env)
	a := NewProvider(p)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := string(rune('a' + i))
			s, _, err := a.Search(context.Background(), q, 1, 1)
			if err == nil && s[0].ID != q {
				err = context.DeadlineExceeded
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	p.mu.Lock()
	n := len(p.idle)
	p.mu.Unlock()
	if n > MaxVMs {
		t.Fatalf("%d idle VMs > %d", n, MaxVMs)
	}
}

func TestBreaker(t *testing.T) {
	p := mustLoad(t, src(nil, `module.exports = { async search(q) {
		if (q === "nf") throw ot.error("not_found", "none");
		if (q === "ok") return [];
		throw new Error("down");
	} }`), newEnv().Env)
	a := NewProvider(p)
	now := time.Now()
	a.now = func() time.Time { return now }
	for i := 0; i < 10; i++ {
		_, _, _ = a.Search(context.Background(), "nf", 1, 1)
	}
	if _, _, err := a.Search(context.Background(), "ok", 1, 1); err != nil {
		t.Fatalf("not_found must not trip the breaker: %v", err)
	}
	for i := 0; i < BreakerFailures; i++ {
		_, _, _ = a.Search(context.Background(), "x", 1, 1)
	}
	if _, _, err := a.Search(context.Background(), "ok", 1, 1); CodeOf(err) != CodePaused {
		t.Fatalf("want paused, got %v", err)
	}
	now = now.Add(BreakerPause + time.Second)
	if _, _, err := a.Search(context.Background(), "ok", 1, 1); err != nil {
		t.Fatalf("after pause: %v", err)
	}
}

func TestResetDropsState(t *testing.T) {
	p := mustLoad(t, src(nil, `let n = 0; module.exports = { async search() { n++; return [{ id: String(n), name: "x" }]; } }`), newEnv().Env)
	a := NewProvider(p)
	s1, _, _ := a.Search(context.Background(), "", 1, 1)
	s2, _, _ := a.Search(context.Background(), "", 1, 1)
	if s1[0].ID != "1" || s2[0].ID != "2" {
		t.Fatalf("same VM reused: %s %s", s1[0].ID, s2[0].ID)
	}
	p.Reset()
	s3, _, _ := a.Search(context.Background(), "", 1, 1)
	if s3[0].ID != "1" {
		t.Fatalf("reset should start a fresh VM, got %s", s3[0].ID)
	}
}

var (
	songF = songWithID("f")
	songX = songWithID("x")
)
