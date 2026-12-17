package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"
)

// run evaluates body's search(q) and returns the first song name (the test channel for strings).
func runJS(t *testing.T, header map[string]string, body string, env *testEnv, q string) (string, error) {
	t.Helper()
	p := mustLoad(t, src(header, body), env.Env)
	s, _, err := NewProvider(p).Search(context.Background(), q, 1, 1)
	if err != nil {
		return "", err
	}
	return s[0].Name, nil
}

func ret(expr string) string {
	return `module.exports = { async search(q) { const v = await (async () => ` + expr + `)(); return [{ id: "1", name: typeof v === "string" ? v : JSON.stringify(v) }]; } };`
}

func TestHTTP(t *testing.T) {
	_, client := upstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			w.Header().Add("Set-Cookie", "a=1")
			w.Header().Add("Set-Cookie", "b=2")
			fmt.Fprintf(w, `{"q":%q,"ua":%q,"method":%q}`, r.URL.Query().Get("key"), r.Header.Get("User-Agent"), r.Method)
		case "/echo-query":
			w.Write([]byte(r.URL.RawQuery))
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s|%s", r.Header.Get("Content-Type"), b)
		case "/429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/redirect-out":
			http.Redirect(w, r, "https://evil.example/x", http.StatusFound)
		case "/redirect-in":
			http.Redirect(w, r, "/json?key=in", http.StatusFound)
		case "/big":
			w.Write([]byte(strings.Repeat("x", maxResponseBytes+10)))
		case "/slow":
			time.Sleep(2 * time.Second)
		case "/bin":
			w.Write([]byte{0, 1, 2, 255})
		}
	}))
	allowLoopback(t)
	env := newEnv()
	env.Client = client
	h := map[string]string{"hosts": "api.x.example, *.cdn.x.example"}
	cases := []struct{ expr, want string }{
		{`(await ot.http.request({ url: "http://api.x.example/json", query: { key: "晴 天" }, headers: { "User-Agent": "UA1" }, responseType: "json" })).json`, `{"q":"晴 天","ua":"UA1","method":"GET"}`},
		{`(await ot.http.get("http://api.x.example/json")).headers["set-cookie"]`, "a=1\nb=2"},
		{`(await ot.http.post("http://a.cdn.x.example/echo", { json: { a: 1 } })).text`, `application/json|{"a":1}`},
		{`(await ot.http.post("http://api.x.example/echo", { form: { a: "1 2" } })).text`, `application/x-www-form-urlencoded|a=1+2`},
		{`(await ot.http.request({ method: "PUT", url: "http://api.x.example/echo", body: "raw" })).text`, `|raw`},
		{`(await ot.http.get("http://api.x.example/redirect-in", { responseType: "json" })).json.q`, `in`},
		{`(await ot.http.get("http://api.x.example/bin", { responseType: "base64" })).base64`, `AAEC/w==`},
		{`(await ot.http.get("http://api.x.example/json")).status`, `200`},
		// A 429 with an empty body still reaches the plugin: status and text arrive, json stays unset.
		{`(await ot.http.get("http://api.x.example/429", { responseType: "json" })).status`, `429`},
		{`String((await ot.http.get("http://api.x.example/429", { responseType: "json" })).json)`, `undefined`},
		{`(await ot.http.get("http://api.x.example/echo-query?z=0", { query: { b: 1, a: "x y", c: true } })).text`, `z=0&b=1&a=x+y&c=true`},
		{`(await ot.http.post("http://api.x.example/echo", { form: { z: 1, a: 2 } })).text`, `application/x-www-form-urlencoded|z=1&a=2`},
	}
	for _, c := range cases {
		got, err := runJS(t, h, ret(c.expr), env, "")
		if err != nil || got != c.want {
			t.Errorf("%s\n got %q %v\nwant %q", c.expr, got, err, c.want)
		}
	}
	fails := map[string]string{
		"undeclared host": `ot.http.get("http://other.example/json")`,
		"bare cdn":        `ot.http.get("http://cdn.x.example/json")`,
		"redirect out":    `ot.http.get("http://api.x.example/redirect-out")`,
		"big":             `ot.http.get("http://api.x.example/big")`,
		"port":            `ot.http.get("http://api.x.example:9000/json")`,
		"scheme":          `ot.http.get("file:///etc/passwd")`,
		"method":          `ot.http.request({ method: "DELETE", url: "http://api.x.example/json" })`,
		"two bodies":      `ot.http.post("http://api.x.example/echo", { body: "a", json: {} })`,
		"timeout":         `ot.http.get("http://api.x.example/slow", { timeout: 100 })`,
		"not json":        `ot.http.get("http://api.x.example/echo", { responseType: "json" })`,
	}
	for name, expr := range fails {
		got, err := runJS(t, h, `module.exports = { async search() { try { await `+expr+`; return [{id:"1", name:"no error"}]; } catch (e) { return [{ id: "1", name: "caught:" + e.message }]; } } };`, env, "")
		if err != nil || !strings.HasPrefix(got, "caught:") {
			t.Errorf("%s: want a catchable error, got %q %v", name, got, err)
		}
	}
}

func TestHTTPRefusesLoopback(t *testing.T) {
	_, client := upstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	env := newEnv()
	env.Client = client // dials the 127.0.0.1 test server through the guarded dialer; loopback not allowed here
	got, err := runJS(t, map[string]string{"hosts": "api.x.example"}, `module.exports = { async search() {
		try { await ot.http.get("http://api.x.example/"); return [{id:"1",name:"reached"}]; } catch (e) { return [{id:"1",name:e.message}]; } } };`, env, "")
	if err != nil || !strings.Contains(got, "本机或内网") {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestNoHostsMeansNoNetwork(t *testing.T) {
	got, _ := runJS(t, nil, `module.exports = { async search() {
		try { await ot.http.get("https://example.com/"); return [{id:"1",name:"reached"}]; } catch (e) { return [{id:"1",name:e.message}]; } } };`, newEnv(), "")
	if !strings.Contains(got, "@hosts") {
		t.Fatalf("got %q", got)
	}
}

func TestCrypto(t *testing.T) {
	n, _ := new(big.Int).SetString("e0b509f6259df8642dbc35662901477df22677ec152b5ff68ace615bb7b725152b3ab17a876aea8a5aa76d2e417629ec4ee341f56135fccf695280104e0312ecbda92557c93870114af6c9d05c4f7f0c3685b7a46bee255932575cce10b424d813cfe4875d3e82047b97ddef52741d546b8e289dc6935b3ece0462db0a22b8e7", 16)
	m := new(big.Int).SetBytes([]byte("abc"))
	wantRSA := fmt.Sprintf("%0256x", new(big.Int).Exp(m, big.NewInt(0x10001), n))
	cases := []struct{ expr, want string }{
		{`ot.crypto.md5("abc")`, "900150983cd24fb0d6963f7d28e17f72"},
		{`ot.crypto.sha1("abc")`, "a9993e364706816aba3e25717850c26c9cd0d89d"},
		{`ot.crypto.sha256("abc")`, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{`ot.crypto.md5("abc", "base64")`, "kAFQmDzST7DWlj99KOF/cg=="},
		{`ot.crypto.md5("616263", "hex", "hex")`, "900150983cd24fb0d6963f7d28e17f72"},
		{`ot.crypto.hmacSha256("key", "The quick brown fox jumps over the lazy dog")`, "f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"},
		{`ot.crypto.aesEncrypt({ mode: "ecb", key: "000102030405060708090a0b0c0d0e0f", keyIn: "hex", data: "00112233445566778899aabbccddeeff", in: "hex", out: "hex", padding: "none" })`, "69c4e0d86a7b0430d8cdb78070b4c55a"},
		{`ot.crypto.aesDecrypt({ mode: "cbc", key: "0123456789abcdef", iv: "fedcba9876543210", data: ot.crypto.aesEncrypt({ mode: "cbc", key: "0123456789abcdef", iv: "fedcba9876543210", data: "你好，OpenTone" }) })`, "你好，OpenTone"},
		{`ot.crypto.rsaEncrypt({ modulus: "` + n.Text(16) + `", exponent: "010001", data: "abc" })`, wantRSA},
		{`ot.crypto.rsaEncrypt({ modulus: "` + n.Text(16) + `", exponent: "010001", data: "abc", padding: "pkcs1" }).length`, "256"},
		{`ot.crypto.randomBytes(8).length`, "16"},
		{`ot.encode.base64("你好")`, "5L2g5aW9"},
		{`ot.encode.unbase64("5L2g5aW9")`, "你好"},
		{`ot.encode.unbase64("5L2g5aW9", "hex")`, "e4bda0e5a5bd"},
		{`ot.encode.hex("ÿ\u0001", "binary")`, "ff01"},
		{`ot.encode.unhex("ff01", "binary").charCodeAt(0)`, "255"},
		{`ot.encode.base64("-_8", "base64")`, "+/8="},
	}
	for _, c := range cases {
		got, err := runJS(t, nil, ret(c.expr), newEnv(), "")
		if err != nil || got != c.want {
			t.Errorf("%s\n got %q %v\nwant %q", c.expr, got, err, c.want)
		}
	}
	for _, expr := range []string{
		`ot.crypto.aesEncrypt({ key: "short", iv: "fedcba9876543210", data: "x" })`,
		`ot.crypto.aesDecrypt({ key: "0123456789abcdef", iv: "fedcba9876543210", data: "AAAA" })`,
		`ot.encode.hex("你", "binary")`,
		`ot.crypto.md5("x", "rot13")`,
	} {
		got, _ := runJS(t, nil, `module.exports = { async search() { try { `+expr+`; return [{id:"1",name:"no error"}]; } catch (e) { return [{id:"1",name:"caught"}]; } } };`, newEnv(), "")
		if got != "caught" {
			t.Errorf("%s: want a catchable error, got %q", expr, got)
		}
	}
}

func TestStoreAndSettings(t *testing.T) {
	env := newEnv()
	body := `module.exports = {
	settings: [{ key: "cookie", label: "Cookie", type: "password" }, { key: "region", label: "地区", type: "select", options: ["cn", "global"], default: "cn" }, { key: "hq", label: "高音质", type: "switch" }],
	async search(q) {
		let v;
		if (q === "set") { ot.store.set("tok", "abc"); v = ot.store.get("tok"); }
		else if (q === "get") v = String(ot.store.get("tok"));
		else if (q === "ttl") { ot.store.set("t", "x", 1); v = ot.store.get("t"); }
		else if (q === "ttl2") v = String(ot.store.get("t"));
		else if (q === "del") { ot.store.delete("tok"); v = String(ot.store.get("tok")); }
		else if (q === "big") { try { ot.store.set("b", "x".repeat(70000)); v = "stored"; } catch (e) { v = "refused"; } }
		else if (q === "quota") { try { for (let i = 0; i < 20; i++) ot.store.set("q" + i, "x".repeat(60000)); v = "stored"; } catch (e) { v = "refused"; } }
		else if (q === "settings") v = [ot.settings.get("cookie"), ot.settings.get("region"), ot.settings.get("hq")].join("|");
		else if (q === "undeclared") { try { ot.settings.get("nope"); v = "read"; } catch (e) { v = "refused"; } }
		return [{ id: "1", name: v }];
	} };`
	p := mustLoad(t, src(nil, body), env.Env)
	a := NewProvider(p)
	run := func(q string) string {
		s, _, err := a.Search(context.Background(), q, 1, 1)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s[0].Name
	}
	if run("set") != "abc" || run("get") != "abc" {
		t.Fatal("store set/get")
	}
	if _, ok, _ := env.KV.Get("plugin:demo:tok"); !ok {
		t.Fatal("store key prefix")
	}
	if run("ttl") != "x" {
		t.Fatal("ttl set")
	}
	time.Sleep(1100 * time.Millisecond)
	if run("ttl2") != "null" {
		t.Fatal("ttl expiry")
	}
	if run("del") != "null" {
		t.Fatal("delete")
	}
	if run("big") != "refused" || run("quota") != "refused" {
		t.Fatal("limits")
	}
	if got := run("settings"); got != "|cn|false" {
		t.Fatalf("defaults: %q", got)
	}
	env.mu.Lock()
	env.sets["demo.cookie"], env.sets["demo.region"], env.sets["demo.hq"] = "SESSION=1", "global", "true"
	env.mu.Unlock()
	if got := run("settings"); got != "SESSION=1|global|true" {
		t.Fatalf("values: %q", got)
	}
	if run("undeclared") != "refused" {
		t.Fatal("undeclared setting")
	}
}

func TestLogRateLimitAndEnv(t *testing.T) {
	env := newEnv()
	got, err := runJS(t, nil, `module.exports = { async search() {
		for (let i = 0; i < 100; i++) ot.log.info("line", i);
		console.log("dbg");
		return [{ id: "1", name: JSON.stringify(ot.env) }];
	} };`, env, "")
	if err != nil {
		t.Fatal(err)
	}
	var e map[string]any
	_ = json.Unmarshal([]byte(got), &e)
	if e["app"] != "0.7.0-test" || e["api"] != float64(1) || e["platform"] != "desktop" {
		t.Fatalf("env %v", e)
	}
	lines := env.logs()
	if len(lines) != 61 || lines[0].id != "demo" || lines[0].msg != "line 0" || !strings.Contains(lines[60].msg, "dropping") {
		t.Fatalf("%d lines, first %+v last %+v", len(lines), lines[0], lines[len(lines)-1])
	}
}

func TestHostObjectsFrozen(t *testing.T) {
	got, _ := runJS(t, nil, ret(`(() => { try { ot.http = 1; } catch (e) {} ; ot.store.get = null; return typeof ot.http.get + "," + typeof ot.store.get; })()`), newEnv(), "")
	if got != "function,function" {
		t.Fatalf("got %q", got)
	}
}
