package plugin

import (
	"context"
	"strings"
	"testing"
)

// packSource builds one ==OpenToneSource== block of a test plugin.
type packSource struct{ id, name, hosts, desc, body string }

// packJS builds a whole @api 2 plugin file: header, shared lead-in, then the source blocks.
func packJS(version, prelude string, srcs ...packSource) string {
	return packJSAs("demo-pack", "示例音源包", version, prelude, srcs...)
}

// packJSAs is packJS with another plugin id and name.
func packJSAs(id, name, version, prelude string, srcs ...packSource) string {
	var b strings.Builder
	b.WriteString("// ==OpenTonePlugin==\n// @id          " + id + "\n// @name        " + name + "\n// @version     " + version + "\n// @api         2\n// @author      someone\n// ==/OpenTonePlugin==\n")
	if prelude != "" {
		b.WriteString(prelude)
		if !strings.HasSuffix(prelude, "\n") {
			b.WriteString("\n")
		}
	}
	for _, s := range srcs {
		b.WriteString("// ==OpenToneSource==\n// @id          " + s.id + "\n// @name        " + s.name + "\n")
		if s.hosts != "" {
			b.WriteString("// @hosts       " + s.hosts + "\n")
		}
		if s.desc != "" {
			b.WriteString("// @description " + s.desc + "\n")
		}
		b.WriteString("// ==/OpenToneSource==\n")
		b.WriteString(s.body)
		if !strings.HasSuffix(s.body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func TestParseFileWithSeveralSources(t *testing.T) {
	prelude := "function tag(s) { return 'p-' + s; }\n"
	alpha := `var alphaOnly = "a";
module.exports = {
  settings: [{ key: "cookie", label: "Cookie", type: "password" }],
  async search() { return [{ id: "1", name: tag("a") + "|" + (typeof betaOnly) }]; },
};`
	beta := `var betaOnly = "b";
module.exports = { async search() { return [{ id: "2", name: tag("b") + "|" + (typeof alphaOnly) }]; } };`
	text := packJS("1.0.0", prelude,
		packSource{id: "alpha", name: "甲音源", hosts: "api.alpha.example, *.cdn.alpha.example", desc: "甲的说明", body: alpha},
		packSource{id: "beta", name: "乙音源", hosts: "beta.example", body: beta})

	f, err := ParseFile(text)
	if err != nil {
		t.Fatal(err)
	}
	if f.Header.ID != "demo-pack" || f.Header.API != 2 || f.Header.Version != "1.0.0" || len(f.Header.Hosts) != 0 {
		t.Fatalf("header %+v", f.Header)
	}
	if len(f.Sources) != 2 || f.Sources[0].ID != "alpha" || f.Sources[0].Name != "甲音源" ||
		f.Sources[0].Description != "甲的说明" || len(f.Sources[0].Hosts) != 2 || f.Sources[1].ID != "beta" {
		t.Fatalf("sources %+v", f.Sources)
	}
	if got := SourceHosts(f.Sources); len(got) != 3 || got[2] != "beta.example" {
		t.Fatalf("union %v", got)
	}

	// the line numbers of the file are kept: the other source's lines are blank, not removed
	lines := strings.SplitAfter(text, "\n")
	lineOf := func(ls []string, needle string) int {
		for i, ln := range ls {
			if strings.Contains(ln, needle) {
				return i
			}
		}
		return -1
	}
	i := lineOf(lines, `var betaOnly = "b";`)
	if i < 0 {
		t.Fatal("fixture")
	}
	for n, body := range f.Texts {
		got := strings.SplitAfter(body, "\n")
		if len(got) != len(lines) {
			t.Fatalf("source %d has %d lines, the file %d", n, len(got), len(lines))
		}
		if n == 1 && got[i] != lines[i] {
			t.Fatalf("beta's line moved: %q", got[i])
		}
		if n == 0 && strings.TrimSpace(got[i]) != "" {
			t.Fatalf("another source's line leaked into alpha: %q", got[i])
		}
	}

	env := newEnv()
	pack, err := LoadPack(text, env.Env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pack.Close)
	if len(pack.Units) != 2 || pack.Units[0].Plugin.PluginID != "demo-pack" || pack.Units[0].Plugin.Version != "1.0.0" ||
		pack.Units[0].ID != "alpha" || pack.Units[1].ID != "beta" {
		t.Fatalf("units %+v", pack.Units)
	}
	if len(pack.Units[0].Plugin.Settings) != 1 || len(pack.Units[1].Plugin.Settings) != 0 {
		t.Fatal("settings are per source")
	}
	songs, _, err := NewProvider(pack.Units[1].Plugin).Search(context.Background(), "q", 1, 1)
	if err != nil || songs[0].Name != "p-b|undefined" {
		t.Fatalf("beta search %v %v", songs, err)
	}
}

func TestPackSourcesKeepTheirOwnState(t *testing.T) {
	env := newEnv()
	env.mu.Lock()
	env.sets["alpha.cookie"] = "A"
	env.sets["beta.cookie"] = "B"
	env.mu.Unlock()
	prelude := "var n = 0;\nfunction bump() { return ++n; }\n"
	alpha := `module.exports = {
	settings: [{ key: "cookie", label: "Cookie", type: "password" }],
	async search() {
		ot.store.set("k", "from-" + ot.settings.get("cookie"));
		return [{ id: "1", name: bump() + "|" + ot.settings.get("cookie") + "|" + String(ot.store.get("k")) }];
	} };`
	beta := `module.exports = {
	settings: [{ key: "cookie", label: "Cookie", type: "password" }],
	async search() {
		return [{ id: "2", name: bump() + "|" + ot.settings.get("cookie") + "|" + String(ot.store.get("k")) }];
	} };`
	text := packJS("1.0.0", prelude,
		packSource{id: "alpha", name: "甲", hosts: "api.alpha.example", body: alpha},
		packSource{id: "beta", name: "乙", hosts: "beta.example", body: beta})
	pack, err := LoadPack(text, env.Env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pack.Close)
	call := func(p *Plugin) string {
		t.Helper()
		songs, _, err := NewProvider(p).Search(context.Background(), "q", 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return songs[0].Name
	}
	if got := call(pack.Units[0].Plugin); got != "1|A|from-A" {
		t.Fatalf("alpha: %q", got)
	}
	if got := call(pack.Units[0].Plugin); got != "2|A|from-A" {
		t.Fatalf("alpha again: %q", got)
	}
	if got := call(pack.Units[1].Plugin); got != "1|B|null" {
		t.Fatalf("beta must have its own state and settings: %q", got)
	}
	if _, ok, _ := env.KV.Get("plugin:alpha:k"); !ok {
		t.Fatal("alpha's store key is not prefixed with its source id")
	}
	if _, ok, _ := env.KV.Get("plugin:beta:k"); ok {
		t.Fatal("beta found alpha's store key")
	}
}

func TestPackSourceCannotReachAnotherSourcesHosts(t *testing.T) {
	alpha := `module.exports = { async search() {
		try { await ot.http.get("http://beta.example/x"); return [{ id: "1", name: "no error" }]; }
		catch (e) { return [{ id: "1", name: "caught:" + e.message }]; }
	} };`
	beta := `module.exports = { async search() { return [{ id: "2", name: "ok" }]; } };`
	pack, err := LoadPack(packJS("1.0.0", "",
		packSource{id: "alpha", name: "甲", hosts: "api.alpha.example", body: alpha},
		packSource{id: "beta", name: "乙", hosts: "beta.example", body: beta}), newEnv().Env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pack.Close)
	songs, _, err := NewProvider(pack.Units[0].Plugin).Search(context.Background(), "q", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(songs[0].Name, "caught:") || !strings.Contains(songs[0].Name, "beta.example") {
		t.Fatalf("alpha reached beta's host: %q", songs[0].Name)
	}
}

func TestPackOneSourceFailingLeavesTheOthersRunning(t *testing.T) {
	ok := func(id string) packSource {
		return packSource{id: id, name: id, hosts: id + ".example", body: `module.exports = { async search() { return [{ id: "1", name: "` + id + `" }]; } };`}
	}
	bad := packSource{id: "bad", name: "坏的", hosts: "bad.example", body: `throw new Error("boom");`}
	pack, err := LoadPack(packJS("1.0.0", "", ok("alpha"), bad, ok("gamma")), newEnv().Env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pack.Close)
	if len(pack.Units) != 3 || pack.Units[0].Plugin == nil || pack.Units[2].Plugin == nil {
		t.Fatalf("a failed source stopped the others: %+v", pack.Units)
	}
	if pack.Units[1].Plugin != nil || !strings.Contains(pack.Units[1].Err, "boom") {
		t.Fatalf("failed unit %+v", pack.Units[1])
	}
}

func TestParseFileRejects(t *testing.T) {
	okBody := packSource{id: "alpha", name: "甲", hosts: "a.example",
		body: `module.exports = { async search() { return [{ id: "1", name: "x" }]; } };`}
	ok := packJS("1.0.0", "", okBody)
	cases := map[string]struct{ src, want string }{
		"api 2 without a source": {packJS("1.0.0", ""), "@api 2 的插件至少要有一个音源段"},
		"api 1 with a source":    {strings.Replace(ok, "// @api         2", "// @api         1", 1), "要写 @api 2"},
		"api 2 with hosts":       {strings.Replace(ok, "// @api         2\n", "// @api         2\n// @hosts       x.example\n", 1), "插件头不写 @hosts"},
		"duplicate source": {packJS("1.0.0", "",
			packSource{id: "alpha", name: "甲", body: okBody.body},
			packSource{id: "alpha", name: "又甲", body: okBody.body}), "写了不止一次"},
		"bad source id":      {packJS("1.0.0", "", packSource{id: "Bad", name: "甲", body: okBody.body}), "不合格"},
		"reserved source id": {packJS("1.0.0", "", packSource{id: "local", name: "本机", body: okBody.body}), "保留名"},
		"unclosed":           {strings.Replace(ok, "// ==/OpenToneSource==\n", "", 1), "没有用 // ==/OpenToneSource== 结束"},
		"extra end":          {ok + "// ==/OpenToneSource==\n", "多了一个"},
		"duplicate source key": {strings.Replace(ok, "// @id          alpha\n", "// @id          alpha\n// @id          alpha\n", 1),
			"写了不止一次"},
		"source without a name":       {strings.Replace(ok, "// @name        甲\n", "", 1), "缺必填的 @name"},
		"source name too long":        {packJS("1.0.0", "", packSource{id: "alpha", name: strings.Repeat("名", 33), body: okBody.body}), "超过 32 个字"},
		"source description too long": {packJS("1.0.0", "", packSource{id: "alpha", name: "甲", desc: strings.Repeat("说", 201), body: okBody.body}), "超过 200 字"},
	}
	var hosts []string
	for i := 0; i < 33; i++ {
		hosts = append(hosts, "h"+string(rune('a'+i%26))+".example")
	}
	cases["too many hosts"] = struct{ src, want string }{
		packJS("1.0.0", "", packSource{id: "alpha", name: "甲", hosts: strings.Join(hosts, ","), body: okBody.body}), "最多 32 项"}
	var many []packSource
	for i := 0; i < MaxSources+1; i++ {
		many = append(many, packSource{id: "s" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "x", name: "音源", body: okBody.body})
	}
	cases["too many sources"] = struct{ src, want string }{packJS("1.0.0", "", many...), "最多 32 个音源"}
	for name, c := range cases {
		_, err := ParseFile(c.src)
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		if _, ok := err.(*ParseError); !ok {
			t.Errorf("%s: want *ParseError, got %T", name, err)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not name %q", name, err, c.want)
		}
	}
}

func TestLoadOfAWholePackIsRefused(t *testing.T) {
	pack := packJS("1.0.0", "",
		packSource{id: "alpha", name: "甲", body: `module.exports = { async search() { return []; } };`},
		packSource{id: "beta", name: "乙", body: `module.exports = { async search() { return []; } };`})
	if _, err := Load(pack, newEnv().Env); err == nil || !strings.Contains(err.Error(), "LoadPack") {
		t.Fatalf("Load of a multi-source file: %v", err)
	}
}
