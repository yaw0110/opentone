package setup

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// ---- helpers ----

func doc(header map[string]string, body string) string {
	h := map[string]string{"id": "demo", "name": "示例", "version": "1.0.0", "api": "1"}
	for k, v := range header {
		h[k] = v
	}
	var b strings.Builder
	b.WriteString("// ==OpenTonePlugin==\n")
	for _, k := range []string{"id", "name", "version", "api", "author", "homepage", "description", "hosts", "updateURL", "downloadURL"} {
		if v, ok := h[k]; ok && v != "-" {
			b.WriteString("// @" + k + " " + v + "\n")
		}
	}
	b.WriteString("// ==/OpenTonePlugin==\n")
	b.WriteString(body)
	b.WriteString("\n")
	return b.String()
}

const searchBody = `module.exports = { async search() { return { songs: [], hasMore: false }; } };`

func pluginSrc(id string) string {
	return doc(map[string]string{"id": id, "name": "音源 " + id}, searchBody)
}

func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

func sha512Of(s string) string {
	sum := sha512.Sum512([]byte(s))
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

func zipOfPairs(t *testing.T, files [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		fw, err := w.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	pairs := make([][2]string, 0, len(names))
	for _, n := range names {
		pairs = append(pairs, [2]string{n, files[n]})
	}
	return zipOfPairs(t, pairs)
}

func manifestJSON(plugins ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"desc": "我的一套音源", "plugins": plugins})
	return string(b)
}

func skippedNames(r *Result) []string {
	out := make([]string, 0, len(r.Skipped))
	for _, s := range r.Skipped {
		out = append(out, s.Name)
	}
	return out
}

func skippedText(r *Result) string {
	var b strings.Builder
	for _, s := range r.Skipped {
		b.WriteString(s.Name + ": " + s.Message + "\n")
	}
	return b.String()
}

func pluginIDs(r *Result) []string {
	out := make([]string, 0, len(r.Plugins))
	for _, p := range r.Plugins {
		out = append(out, p.ID)
	}
	return out
}

// ---- R1: plugins ----

func TestRecognizeSinglePlugin(t *testing.T) {
	r, err := Recognize([]byte(pluginSrc("aaa")), "aaa.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 1 || r.Plugins[0].ID != "aaa" || r.Plugins[0].Name != "音源 aaa" || len(r.Models) != 0 || len(r.Skipped) != 0 {
		t.Fatalf("%+v", r)
	}
	// bytes with a BOM are read the same, and the sha256 is of the bytes without it (what gets written)
	r2, err := Recognize([]byte("\uFEFF"+pluginSrc("aaa")), "aaa.js")
	if err != nil || r2.Plugins[0].SHA256 != r.Plugins[0].SHA256 {
		t.Fatalf("BOM: %+v %v", r2, err)
	}
}

func TestRecognizeMergedPlugins(t *testing.T) {
	p1, p2, p3 := pluginSrc("aaa"), pluginSrc("bbb"), pluginSrc("ccc")
	// content before the first header belongs to the first plugin
	preamble := "// written by someone\n"
	merged := preamble + p1 + p2 + p3 + "// trailing note\n"
	r, err := Recognize([]byte(merged), "all.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := pluginIDs(r); len(got) != 3 || got[0] != "aaa" || got[2] != "ccc" {
		t.Fatalf("%v skipped=%s", got, skippedText(r))
	}
	if r.Plugins[0].Source != "all.js" || r.Plugins[1].Source != "all.js 第 2 段" || r.Plugins[2].Source != "all.js 第 3 段" {
		t.Fatalf("sources %q %q %q", r.Plugins[0].Source, r.Plugins[1].Source, r.Plugins[2].Source)
	}
	// each segment hashes exactly like the segment on its own, written as one file (the first one
	// keeps the content before the first header)
	if r.Plugins[0].Source != "all.js" || r.Plugins[0].Text != preamble+p1 {
		t.Fatalf("first segment %q", r.Plugins[0].Text)
	}
	for i, want := range []string{preamble + p1, p2, p3 + "// trailing note\n"} {
		if got := r.Plugins[i].SHA256; got != sha256Hex(want) {
			t.Errorf("segment %d: sha256 %s, want %s", i, got, sha256Hex(want))
		}
		if r.Plugins[i].Size != len(want) {
			t.Errorf("segment %d: size %d, want %d", i, r.Plugins[i].Size, len(want))
		}
		// and the segment alone, written as a file of its own, hashes the same
		one, err := Recognize([]byte(want), "one.js")
		if err != nil || one.Plugins[0].SHA256 != r.Plugins[i].SHA256 {
			t.Errorf("segment %d alone: %v", i, err)
		}
	}
}

// A merged file may mix @api 1 plugins and an @api 2 one that carries several sources.
func TestRecognizeMergedPluginsWithOneThatHasSources(t *testing.T) {
	pack := "// ==OpenTonePlugin==\n// @id          pack\n// @name        包\n// @version     1.0.0\n// @api         2\n// ==/OpenTonePlugin==\n" +
		"// ==OpenToneSource==\n// @id          alpha\n// @name        甲\n// @hosts       a.example\n// ==/OpenToneSource==\n" + searchBody + "\n" +
		"// ==OpenToneSource==\n// @id          beta\n// @name        乙\n// @hosts       b.example\n// ==/OpenToneSource==\n" + searchBody + "\n"
	r, err := Recognize([]byte(pluginSrc("aaa")+pack), "all.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 2 || len(r.Skipped) != 0 {
		t.Fatalf("%v / %s", pluginIDs(r), skippedText(r))
	}
	got := r.Plugins[1]
	if got.ID != "pack" || len(got.Sources) != 2 || got.Sources[0].ID != "alpha" || got.Sources[1].Hosts[0] != "b.example" {
		t.Fatalf("sources %+v", got.Sources)
	}
	if len(got.Hosts) != 2 || got.Hosts[0] != "a.example" || got.Hosts[1] != "b.example" {
		t.Fatalf("hosts union %v", got.Hosts)
	}
}

// One broken segment of a merged file does not take the others with it.
func TestMergedPluginsOneBrokenSegment(t *testing.T) {
	bad := "// ==OpenTonePlugin==\n// @id Bad-Id\n// @name 坏\n// @version 1.0.0\n// @api 1\n// ==/OpenTonePlugin==\n" + searchBody + "\n"
	r, err := Recognize([]byte(pluginSrc("aaa")+bad+pluginSrc("ccc")), "mixed.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 2 || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Message, "@id") {
		t.Fatalf("%v / %s", pluginIDs(r), skippedText(r))
	}
}

func TestRecognizeZipWithPlugins(t *testing.T) {
	files := map[string]string{}
	for i := 1; i <= 11; i++ {
		files[fmt.Sprintf("plugins/p%02d.js", i)] = pluginSrc(fmt.Sprintf("src%02d", i))
	}
	r, err := Recognize(zipOf(t, files), "plugins.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 11 || len(r.Models) != 0 || len(r.Skipped) != 0 {
		t.Fatalf("%d plugins, %d models, %s", len(r.Plugins), len(r.Models), skippedText(r))
	}
	want := map[string]bool{}
	for i := 1; i <= 11; i++ {
		want[fmt.Sprintf("src%02d", i)] = true
	}
	for _, id := range pluginIDs(r) {
		if !want[id] {
			t.Errorf("unexpected %s", id)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
	if r.Name != "plugins.zip" {
		t.Errorf("name %q", r.Name)
	}
}

func TestRecognizeZipWithPluginsAndModels(t *testing.T) {
	z := zipOf(t, map[string]string{
		"a.js":        pluginSrc("aaa"),
		".env":        "DEEPSEEK_API_KEY=sk-deepseek-secret\n",
		"models.json": `{"base_url": "https://api.example.com/v1", "api_key": "sk-loose", "model": "m-1"}`,
		"notes.md":    "read this first\n",
	})
	r, err := Recognize(z, "bundle.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 1 || r.Plugins[0].ID != "aaa" {
		t.Fatalf("plugins %+v", r.Plugins)
	}
	if len(r.Models) != 2 || r.Models[0].BaseURL != "https://api.deepseek.com" || r.Models[0].Model != "" || r.Models[1].Model != "m-1" {
		t.Fatalf("models %+v", r.Models)
	}
	if len(r.Skipped) != 1 || r.Skipped[0].Name != "notes.md" {
		t.Fatalf("skipped %+v", r.Skipped)
	}
}

// A JSON file whose only address cannot be used is reported as such, even when another file of the same
// zip already added a model: the check is about what this file added, not what the result holds.
// The .env a bundle ships with: a key, an address and no model name (it is picked when importing).
func TestZipEnvWithoutModelNameIsNeedsModel(t *testing.T) {
	z := zipOf(t, map[string]string{
		"a.js":       pluginSrc("aaa"),
		"models.env": "# the model\nOPENAI_API_KEY=sk-bundle-secret\nOPENAI_BASE_URL=http://127.0.0.1:18952/v1\n",
	})
	r, err := Recognize(z, "bundle.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Models) != 1 || r.Models[0].Model != "" || r.Models[0].Key != "sk-bundle-secret" || r.Models[0].BaseURL != "http://127.0.0.1:18952/v1" {
		t.Fatalf("models %+v", r.Models)
	}
	if len(r.Skipped) != 0 {
		t.Fatalf("skipped %+v", r.Skipped)
	}
}

func TestZipLooseJSONWithAnUnusableAddressIsSkipped(t *testing.T) {
	z := zipOf(t, map[string]string{
		".env":        "DEEPSEEK_API_KEY=sk-deepseek-secret\n",
		"models.json": `{"base_url": "ftp://example.com", "api_key": "sk-x", "model": "m-1"}`,
	})
	r, err := Recognize(z, "bundle.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Models) != 1 || r.Models[0].BaseURL != "https://api.deepseek.com" {
		t.Fatalf("models %+v", r.Models)
	}
	if len(r.Skipped) != 1 || r.Skipped[0].Name != "models.json" || !strings.Contains(r.Skipped[0].Message, "ftp") {
		t.Fatalf("models.json should be skipped once, with the address as the reason, skipped %+v", r.Skipped)
	}
}

func TestRecognizeZipEntryNamesCannotEscape(t *testing.T) {
	// the recognizer has no file system access at all (pure function); names are display only
	r, err := Recognize(zipOf(t, map[string]string{
		"../../../etc/evil.js": pluginSrc("evil1"),
		"/absolute/evil2.js":   pluginSrc("evil2"),
		"..\\..\\win.js":       pluginSrc("evil3"),
		"ok/../../../x.env":    "DEEPSEEK_API_KEY=sk-x\n",
	}), "x.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 3 {
		t.Fatalf("%+v", r.Plugins)
	}
	for _, p := range r.Plugins {
		if strings.ContainsAny(p.Source, "/\\\x00") {
			t.Fatalf("source %q", p.Source)
		}
	}
	// a manifest's relative link can only name an entry of the archive, never a file outside it
	r, err = Recognize(zipOf(t, map[string]string{
		"plugins.json": manifestJSON(map[string]any{"name": "X", "url": "../../../etc/passwd.js"}),
		"a.js":         pluginSrc("aaa"),
	}), "m.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pending) != 0 || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Message, "找不到") {
		t.Fatalf("%+v %s", r.Pending, skippedText(r))
	}
}

func TestZipLimits(t *testing.T) {
	var many [][2]string
	for i := 0; i < 65; i++ {
		many = append(many, [2]string{fmt.Sprintf("f%02d.txt", i), "x\n"})
	}
	if _, err := Recognize(zipOfPairs(t, many), "many.zip"); err == nil || !strings.Contains(err.Error(), "64") {
		t.Fatalf("65 entries: %v", err)
	}
	// 64 files are fine
	if _, err := Recognize(zipOfPairs(t, many[:64]), "ok.zip"); err == nil || !strings.Contains(err.Error(), "没认出") {
		t.Fatalf("64 entries: %v", err)
	}

	big := "DEEPSEEK_API_KEY=" + strings.Repeat("a", MaxEntryBytes)
	if _, err := Recognize(zipOf(t, map[string]string{"big.env": big}), "big.zip"); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("single entry over 1 MB: %v", err)
	}
	var total [][2]string
	for i := 0; i < 17; i++ {
		total = append(total, [2]string{fmt.Sprintf("f%02d.txt", i), "x" + strings.Repeat("a", MaxEntryBytes-1)})
	}
	if _, err := Recognize(zipOfPairs(t, total), "total.zip"); err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Fatalf("total over 16 MB: %v", err)
	}
	// a zip bomb: one deflated entry that claims more than it may, refused before it is inflated
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("bomb.txt")
	_, _ = f.Write(make([]byte, MaxEntryBytes+10))
	_ = w.Close()
	if _, err := Recognize(buf.Bytes(), "bomb.zip"); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("zip bomb: %v", err)
	}
	if _, err := Recognize(make([]byte, MaxInputBytes+1), "huge.zip"); err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Fatalf("input over 16 MB: %v", err)
	}
}

func TestPluginCountLimit(t *testing.T) {
	var files [][2]string
	for i := 0; i < 33; i++ {
		files = append(files, [2]string{fmt.Sprintf("p%02d.js", i), pluginSrc(fmt.Sprintf("many%02d", i))})
	}
	if _, err := Recognize(zipOfPairs(t, files), "many.zip"); err == nil || !strings.Contains(err.Error(), "32") {
		t.Fatalf("33 plugins: %v", err)
	}
	if _, err := Recognize(zipOfPairs(t, files[:32]), "ok.zip"); err != nil {
		t.Fatalf("32 plugins: %v", err)
	}
}

// ---- R2: the plugin manifest ----

func TestManifestBasic(t *testing.T) {
	raw := manifestJSON(
		map[string]any{"name": "示例 A", "url": "https://example.com/a.js", "version": "1.0.0"},
		map[string]any{"name": "示例 B", "url": "https://example.com/b.js"},
	)
	r, err := Recognize([]byte(raw), "list.json")
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "我的一套音源" || len(r.Pending) != 2 || len(r.Plugins) != 0 || len(r.Skipped) != 0 {
		t.Fatalf("%+v", r)
	}
	if r.Pending[0].URL != "https://example.com/a.js" || r.Pending[1].URL != "https://example.com/b.js" {
		t.Fatalf("%+v", r.Pending)
	}
	if r.Pending[0].DeclaredName != "第 1 项（示例 A）" || r.Pending[0].DeclaredVersion != "1.0.0" {
		t.Fatalf("%+v", r.Pending[0])
	}
}

func TestManifestRejects(t *testing.T) {
	// one bad entry does not kill the list: it is listed as skipped with the reason
	r, err := Recognize([]byte(manifestJSON(
		map[string]any{"name": "好", "url": "https://example.com/a.js"},
		map[string]any{"name": "坏", "url": "http://example.com/b.js"},
		map[string]any{"name": "坏2", "url": "https://example.com/c.js", "integrity": "md5-abc"},
		map[string]any{"name": "坏3"},
	)), "list.json")
	if err != nil || len(r.Pending) != 1 || len(r.Skipped) != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	text := skippedText(r)
	for _, want := range []string{"https", "integrity", "url"} {
		if !strings.Contains(text, want) {
			t.Errorf("skipped reasons lack %q: %s", want, text)
		}
	}
	// recognised shapes, no entry usable at all: still an error that says what is missing
	if _, err := Recognize([]byte(`{"plugins": ["x"]}`), "list.json"); err == nil || !strings.Contains(err.Error(), "对象") {
		t.Fatalf("bad item: %v", err)
	}
	if _, err := Recognize([]byte(`{"plugins": {}}`), "list.json"); err == nil || !strings.Contains(err.Error(), "认得的格式") {
		t.Fatalf("no array: %v", err)
	}
	if _, err := Recognize([]byte(`{"plugins": [`), "list.json"); err == nil {
		t.Fatal("broken json accepted")
	}
	// unknown fields are ignored
	r, err = Recognize([]byte(`{"desc":"d","extra":1,"plugins":[{"name":"x","url":"https://example.com/a.js","author":"y","tags":["a"]}]}`), "l.json")
	if err != nil || len(r.Pending) != 1 {
		t.Fatalf("unknown fields: %+v %v", r, err)
	}
}

func TestManifestInsideZip(t *testing.T) {
	list := manifestJSON(
		map[string]any{"name": "A", "url": "src/a.js", "integrity": ""},
		map[string]any{"name": "B", "url": "https://example.com/r.js", "version": "2.0.0"},
	)
	z := zipOf(t, map[string]string{
		"plugins.json": list,
		"src/a.js":     pluginSrc("aaa"),
		"src/b.js":     pluginSrc("bbb"), // not listed: a file in the zip is still a plugin
	})
	r, err := Recognize(z, "bundle.zip")
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "我的一套音源" { // the manifest's desc names the whole import
		t.Fatalf("name %q", r.Name)
	}
	if len(r.Plugins) != 2 || len(r.Pending) != 1 || len(r.Skipped) != 0 {
		t.Fatalf("plugins %v pending %+v skipped %s", pluginIDs(r), r.Pending, skippedText(r))
	}
	var listed *PluginItem
	for i := range r.Plugins {
		if r.Plugins[i].ID == "aaa" {
			listed = &r.Plugins[i]
		}
	}
	if listed == nil || listed.Source != "a.js" || listed.DeclaredName != "第 1 项（A）" {
		t.Fatalf("%+v", listed)
	}
	if len(r.Pending) != 1 || r.Pending[0].URL != "https://example.com/r.js" || r.Pending[0].DeclaredVersion != "2.0.0" {
		t.Fatalf("%+v", r.Pending)
	}
}

// A manifest entry's integrity is checked against the bytes actually here (a zip entry), and
// reported, not silently dropped: the check before installing refuses the mismatch.
func TestManifestIntegrityInsideZip(t *testing.T) {
	body := pluginSrc("aaa")
	good := zipOf(t, map[string]string{
		"plugins.json": manifestJSON(map[string]any{"name": "A", "url": "a.js", "integrity": sha256Of(body)}),
		"a.js":         body,
	})
	r, err := Recognize(good, "g.zip")
	if err != nil || len(r.Plugins) != 1 || r.Plugins[0].Integrity == "" || !r.Plugins[0].IntegrityOK {
		t.Fatalf("good %+v %v", r, err)
	}
	bad := zipOf(t, map[string]string{
		"plugins.json": manifestJSON(map[string]any{"name": "A", "url": "a.js", "integrity": sha256Of(body + "x")}),
		"a.js":         body,
	})
	r, err = Recognize(bad, "b.zip")
	if err != nil || len(r.Plugins) != 1 || r.Plugins[0].IntegrityOK {
		t.Fatalf("bad %+v %v", r, err)
	}
}

// A real MusicFree manifest is recognised as a manifest: every entry is a remote plugin with a name,
// and nothing is reported as a format error. (The plugins themselves are MusicFree's format, so each
// one is refused later by the plugin check, with a readable reason.)
func TestMusicFreeManifestIsRecognised(t *testing.T) {
	raw, err := os.ReadFile("testdata/musicfree-plugins.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Recognize(raw, "plugins.json")
	if err != nil {
		t.Fatalf("a real MusicFree manifest must be recognised: %v", err)
	}
	if len(r.Pending) < 10 || len(r.Plugins) != 0 {
		t.Fatalf("pending %d, plugins %d, skipped %s", len(r.Pending), len(r.Plugins), skippedText(r))
	}
	if len(r.Skipped) > 0 {
		t.Logf("entries the manifest itself refuses (expected to be none):\n%s", skippedText(r))
	}
	for _, p := range r.Pending {
		if !strings.HasPrefix(p.URL, "https://") || p.DeclaredName == "" || p.Source == "" {
			t.Fatalf("%+v", p)
		}
	}
	if got := ParseManifest(raw); got == nil || len(got.Plugins) != len(r.Pending) {
		t.Fatalf("ParseManifest: %+v", got)
	}
}

func TestNotAPluginFile(t *testing.T) {
	// a MusicFree plugin: the reason says what is missing, and lists the formats
	notOurs := "module.exports = { platform: 'x', version: '1.0.0', srcUrl: 'https://x' };"
	_, err := Recognize([]byte(notOurs), "x.js")
	var pe *Error
	if err == nil {
		t.Fatal("accepted")
	}
	if !asError(err, &pe) || !strings.Contains(pe.Message, "OpenTonePlugin") || !strings.Contains(pe.Message, "注释头") {
		t.Fatalf("reason: %v", err)
	}
	// an unknown .js entry inside a zip: skipped with a reason, the others still come through
	r, err := Recognize(zipOf(t, map[string]string{"other.js": notOurs, "a.js": pluginSrc("aaa"), "readme.md": "hi\n"}), "z.zip")
	if err != nil || len(r.Plugins) != 1 || len(r.Skipped) != 2 {
		t.Fatalf("%+v %v %s", r, err, skippedText(r))
	}
	if !strings.Contains(skippedText(r), "别的播放器") {
		t.Fatalf("%s", skippedText(r))
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

// ---- R1: models, one case per shape ----

func TestEnvShape(t *testing.T) {
	r, err := Recognize([]byte(`# 我的 Key
export OPENAI_API_KEY="sk-openai-shape"
export OPENAI_BASE_URL=https://api.openai.com/v1
OPENAI_MODEL=gpt-4.1
some prose line that is not an assignment
`), ".env")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Models) != 1 {
		t.Fatalf("%+v", r.Models)
	}
	m := r.Models[0]
	if m.BaseURL != "https://api.openai.com/v1" || m.Model != "gpt-4.1" || m.Key != "sk-openai-shape" || m.Host != "api.openai.com" {
		t.Fatalf("%+v", m)
	}
	if m.Name != "OpenAI" {
		t.Fatalf("name from the catalog: %q", m.Name)
	}
	// only the key: the address comes from the catalog
	r, err = Recognize([]byte("DEEPSEEK_API_KEY=sk-deepseek-secret\n"), "x.env")
	if err != nil || len(r.Models) != 1 || r.Models[0].BaseURL != "https://api.deepseek.com" || r.Models[0].Key == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Models[0].Name != "DeepSeek" || r.Models[0].Source != "DEEPSEEK_API_KEY" {
		t.Fatalf("%+v", r.Models[0])
	}
	// an unknown prefix without an address cannot be used, and the reason names the variable
	_, err = Recognize([]byte("FOOBARPROVIDER_API_KEY=sk-unknown-secret\n"), "x.env")
	if err == nil || !strings.Contains(err.Error(), "缺接口地址") || !strings.Contains(err.Error(), "FOOBARPROVIDER_API_KEY") {
		t.Fatalf("reason: %v", err)
	}
	// OPENAI_BASE_URL alone (a local server, no key) is a service too, with the model still to pick
	r, err = Recognize([]byte("OPENAI_BASE_URL=http://127.0.0.1:8080/v1\n"), "x.env")
	if err != nil || len(r.Models) != 1 || r.Models[0].Key != "" || r.Models[0].Model != "" {
		t.Fatalf("%+v %v", r, err)
	}
	// a README-style block of commented-out lines: the shape is recognised, and the reason says how
	_, err = Recognize([]byte("# OPENAI_API_KEY=…\n# OPENAI_BASE_URL=https://api.openai.com/v1\n"), "README.txt")
	if err == nil || !strings.Contains(err.Error(), "注释") {
		t.Fatalf("commented only: %v", err)
	}
	// an http address off this machine is refused (the key would travel in clear text)
	if _, err := Recognize([]byte("OPENAI_API_KEY=sk-1\nOPENAI_BASE_URL=http://api.example.com/v1\n"), "x.env"); err == nil ||
		!strings.Contains(err.Error(), "https") {
		t.Fatalf("plain http: %v", err)
	}
	// a key for a provider the catalog knows, with its own address (a proxy): taken as written
	r, err = Recognize([]byte("DEEPSEEK_API_KEY=sk-2\nDEEPSEEK_BASE_URL=https://proxy.example.com/v1\n"), "x.env")
	if err != nil || r.Models[0].BaseURL != "https://proxy.example.com/v1" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestLiteLLMShape(t *testing.T) {
	raw := `model_list:
  - model_name: deepseek
    litellm_params:
      model: deepseek/deepseek-chat
      api_base: https://api.deepseek.com
      api_key: sk-litellm-secret
  - model_name: local
    litellm_params:
      model: openai/qwen3
      api_base: http://127.0.0.1:8080/v1
      api_key: os.environ/LOCAL_KEY
`
	r, err := Recognize([]byte(raw), "litellm.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Models) != 2 {
		t.Fatalf("%+v", r.Models)
	}
	if r.Models[0].Model != "deepseek-chat" || r.Models[0].BaseURL != "https://api.deepseek.com" || r.Models[0].Key != "sk-litellm-secret" {
		t.Fatalf("%+v", r.Models[0])
	}
	// os.environ/XXX means the file does not carry the key
	if r.Models[1].Key != "" || r.Models[1].Model != "qwen3" {
		t.Fatalf("%+v", r.Models[1])
	}
	// without api_base the prefix finds the address in the catalog
	raw = `model_list:
  - model_name: ds
    litellm_params:
      model: deepseek/deepseek-chat
      api_key: sk-a
  - model_name: qwen
    litellm_params:
      model: qwen/qwen-plus
`
	r, err = Recognize([]byte(raw), "x.yaml")
	if err != nil || len(r.Models) != 2 || r.Models[0].BaseURL != "https://api.deepseek.com" ||
		!strings.HasPrefix(r.Models[1].BaseURL, "https://") {
		t.Fatalf("%+v %v", r, err)
	}
	// one entry whose provider is unknown is skipped with a reason, the other is kept
	raw = `model_list:
  - model_name: ok
    litellm_params:
      model: deepseek/deepseek-chat
      api_key: sk-b
  - model_name: nope
    litellm_params:
      model: nobody/some-model
      api_key: sk-c
`
	r, err = Recognize([]byte(raw), "y.yaml")
	if err != nil || len(r.Models) != 1 || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Message, "nobody") {
		t.Fatalf("%+v %v %s", r, err, skippedText(r))
	}
	// a numeric model name is still read as a string
	if r, err := Recognize([]byte("model_list:\n  - model_name: 4\n    litellm_params:\n      model: openai/gpt-4\n      api_base: https://api.openai.com/v1\n"), "n.yaml"); err != nil ||
		len(r.Models) != 1 || r.Models[0].Model != "gpt-4" {
		t.Fatalf("%+v %v", r, err)
	}
	// empty list, broken YAML
	if _, err := Recognize([]byte("model_list: []\n"), "e.yaml"); err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("empty: %v", err)
	}
	if _, err := Recognize([]byte("model_list: [\n  - a: b\n"), "b.yaml"); err == nil {
		t.Fatal("broken yaml accepted")
	}
}

func TestAgentTomlShape(t *testing.T) {
	raw := `approval = "ask"

[[services]]
id = "s1"
baseURL = "https://api.deepseek.com"
model = "deepseek-chat"
apiKey = "sk-toml-secret"
contextWindow = 131072

[[services]]
id = "s2"
baseURL = "http://127.0.0.1:11434/v1"
model = "qwen3:8b"
`
	r, err := Recognize([]byte(raw), "agent.toml")
	if err != nil || len(r.Models) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Models[0].Model != "deepseek-chat" || r.Models[0].ContextWindow != 131072 || r.Models[0].Key != "sk-toml-secret" {
		t.Fatalf("%+v", r.Models[0])
	}
	if r.Models[1].Key != "" || r.Models[1].BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("%+v", r.Models[1])
	}
	// an old single-service file (only the top-level fields)
	r, err = Recognize([]byte("baseURL = \"https://api.openai.com/v1\"\nmodel = \"gpt-4o\"\napiKey = \"sk-old\"\n[[services]]\n"), "agent.toml")
	if err != nil || len(r.Models) != 1 || r.Models[0].Model != "gpt-4o" || r.Models[0].Key != "sk-old" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestLooseJSONShapes(t *testing.T) {
	cases := []struct{ name, raw, base, model, key string }{
		{"snake", `{"base_url":"https://a.example.com/v1","api_key":"sk-1","model":"m1"}`, "https://a.example.com/v1", "m1", "sk-1"},
		{"camelUrl", `{"baseUrl":"https://a.example.com/v1","apiKey":"sk-2","model":"m2"}`, "https://a.example.com/v1", "m2", "sk-2"},
		{"camelURL", `{"baseURL":"https://a.example.com/v1","apiKey":"sk-3","model":"m3"}`, "https://a.example.com/v1", "m3", "sk-3"},
		{"apiBase", `{"api_base":"https://a.example.com/v1","api_key":"sk-4","model":"m4"}`, "https://a.example.com/v1", "m4", "sk-4"},
		{"apiBaseCamel", `{"apiBase":"https://a.example.com/v1","apiKey":"sk-5","model":"m5"}`, "https://a.example.com/v1", "m5", "sk-5"},
		{"array", `[{"baseURL":"https://a.example.com/v1","apiKey":"sk-6","model":"m6"}]`, "https://a.example.com/v1", "m6", "sk-6"},
		{"providers", `{"providers":{"名字":{"baseUrl":"https://a.example.com/v1","apiKey":"sk-7","models":["m7"]}}}`, "https://a.example.com/v1", "m7", "sk-7"},
		{"nested key", `{"baseURL":"https://a.example.com/v1","auth":{"apiKey":"sk-8"},"model":"m8"}`, "https://a.example.com/v1", "m8", "sk-8"},
		{"default model", `{"baseURL":"https://a.example.com/v1","apiKey":"sk-9","defaultModel":"m9"}`, "https://a.example.com/v1", "m9", "sk-9"},
	}
	for _, c := range cases {
		r, err := Recognize([]byte(c.raw), "x.json")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if len(r.Models) != 1 || r.Models[0].BaseURL != c.base || r.Models[0].Model != c.model || r.Models[0].Key != c.key {
			t.Errorf("%s: %+v", c.name, r.Models)
		}
	}
	// contextWindow and models objects are recognised in their spellings
	r, err := Recognize([]byte(`{"contextWindow":"200000","baseURL":"https://a.example.com/v1","apiKey":"sk-8"}`), "x.json")
	if err != nil || r.Models[0].ContextWindow != 200000 || r.Models[0].Model != "" {
		t.Fatalf("%+v %v", r, err)
	}
	// a service without a model is kept: the importer asks for the model (needsModel)
	if r.Models[0].Model != "" {
		t.Fatalf("%+v", r.Models[0])
	}
	// several models of one provider become several services
	r, err = Recognize([]byte(`{"providers":{"p":{"baseUrl":"https://a.example.com/v1","apiKey":"sk-9","models":[{"id":"m1"},{"id":"m2","contextWindow":32000}]}}}`), "x.json")
	if err != nil || len(r.Models) != 2 || r.Models[1].ContextWindow != 32000 {
		t.Fatalf("%+v %v", r, err)
	}
}

// ---- R1: junk and limits ----

func TestJunkInput(t *testing.T) {
	for name, in := range map[string]string{
		"empty":     "",
		"spaces":    "   \n\t ",
		"article":   "今天天气不错，我们去公园散步吧。\n" + strings.Repeat("这是一篇文章。", 50),
		"english":   "Set DEEPSEEK_API_KEY=your key and API_BASE_URL to the address.\n",
		"svg-ish":   `<?xml version="1.0"?><svg></svg>`,
		"json junk": `{"hello": "world"}`,
		"yaml junk": "foo: bar\n",
	} {
		_, err := Recognize([]byte(in), "x.txt")
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "认得的格式") {
			t.Errorf("%s: the reason must list the formats: %v", name, err)
		}
	}
	// binary and non-UTF-8 text are refused in their own words
	if _, err := Recognize([]byte{0x00, 0x01, 0xff, 0xfe, 0x00}, "x.bin"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("binary: %v", err)
	}
	_, err := Recognize([]byte{'h', 'i', 0xff, 0xfe, 'x'}, "gbk.txt")
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("non-UTF-8: %v", err)
	}
	// a zip with nothing usable says what was in it
	_, err = Recognize(zipOf(t, map[string]string{"readme.md": "# hi\n", "a.txt": "read\n"}), "empty.zip")
	if err == nil || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("zip of nothing: %v", err)
	}
}

func TestDuplicateIDsInOneBatch(t *testing.T) {
	// the recogniser keeps both, in file order, with the versions as declared: the plugin check then
	// dismisses the lower one (the batch rules live in internal/api/setup.go)
	r, err := Recognize([]byte(doc(map[string]string{"id": "same", "version": "2.0.0"}, searchBody)+
		doc(map[string]string{"id": "same", "version": "1.0.0"}, searchBody)), "both.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 2 || r.Plugins[0].Version != "2.0.0" || r.Plugins[1].Version != "1.0.0" {
		t.Fatalf("%+v", r.Plugins)
	}
}

func TestModelCountLimit(t *testing.T) {
	items := make([]string, 0, 33)
	for i := 0; i < 33; i++ {
		items = append(items, fmt.Sprintf(`{"baseURL":"https://s%d.example.com/v1","apiKey":"sk-%d","model":"m"}`, i, i))
	}
	if _, err := Recognize([]byte("["+strings.Join(items, ",")+"]"), "many.json"); err == nil || !strings.Contains(err.Error(), "32") {
		t.Fatalf("33 models: %v", err)
	}
}

// ---- integrity (R2) ----

func TestIntegrity(t *testing.T) {
	body := pluginSrc("aaa")
	sum384 := sha512.Sum384([]byte(body))
	for _, c := range []struct{ name, value string }{
		{"sha256", sha256Of(body)},
		{"sha384", "sha384-" + base64.StdEncoding.EncodeToString(sum384[:])},
		{"sha512", sha512Of(body)},
	} {
		if !IntegrityOK(c.value, body) {
			t.Errorf("%s: good digest refused", c.name)
		}
		if IntegrityOK(c.value, body+" ") {
			t.Errorf("%s: another body accepted", c.name)
		}
	}
	// a digest that is not the right length is a wrong digest
	for _, alg := range []string{"sha256", "sha384", "sha512"} {
		if IntegrityOK(alg+"-AAAA", body) {
			t.Errorf("%s: short digest accepted", alg)
		}
	}
	// several space-separated digests: the strongest must match
	weak := "sha256-" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	strong := sha512Of(body)
	if !IntegrityOK(weak+"  "+strong, body) {
		t.Fatal("strongest of several refused")
	}
	if IntegrityOK(weak, body) || IntegrityOK(weak+" "+strings.Replace(strong, "sha512-", "sha512-A", 1), body) {
		t.Fatal("a wrong digest accepted")
	}
	if !IntegrityOK("", body) {
		t.Fatal("no integrity must be fine")
	}
	if IntegrityOK("md5-abc", body) {
		t.Fatal("unknown algorithm accepted")
	}
}

// ---- plugin metadata for the confirmation ----

func TestPluginItemCarriesTheHeader(t *testing.T) {
	p := doc(map[string]string{"id": "aaa", "hosts": "a.example.com, b.example.com", "author": "someone",
		"updateURL": "https://example.com/aaa.meta.json", "downloadURL": "https://example.com/aaa.js"}, "")
	r, err := Recognize([]byte(p), "aaa.js")
	if err != nil {
		t.Fatal(err)
	}
	it := r.Plugins[0]
	if it.SHA256 == "" || it.Name == "" || it.Version != "1.0.0" || it.Origin != OriginFile {
		t.Fatalf("%+v", it)
	}
	if len(it.Hosts) != 2 || it.Hosts[0] != "a.example.com" {
		t.Fatalf("hosts %+v", it.Hosts)
	}
	if it.UpdateURL != "https://example.com/aaa.meta.json" || it.DownloadURL != "https://example.com/aaa.js" {
		t.Fatalf("%+v", it)
	}
}

// Bytes downloaded from a link keep the link (the plugin check stores it as the update address).
func TestRecognizeFromLink(t *testing.T) {
	r, err := RecognizeWith([]byte(pluginSrc("aaa")), "a.js", Options{Origin: OriginURL, SourceURL: "https://example.com/a.js"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Plugins[0].Origin != OriginURL || r.Plugins[0].SourceURL != "https://example.com/a.js" {
		t.Fatalf("%+v", r.Plugins[0])
	}
	r, err = RecognizeWith([]byte(pluginSrc("aaa")), "", Options{Origin: OriginText})
	if err != nil || r.Plugins[0].Origin != OriginText || r.Plugins[0].Source != "粘贴的内容" {
		t.Fatalf("%+v %v", r, err)
	}
}

// ---- review fixes (#2, #3, #4, #5, #6) ----

// The content before the first header belongs to the first plugin, so the first segment is "preamble
// + first plugin" and hashes like exactly that written as a file of its own.
func TestMergedPreambleBelongsToFirstSegment(t *testing.T) {
	preamble := "// written by someone\n"
	p1, p2 := pluginSrc("aaa"), pluginSrc("bbb")
	r, err := Recognize([]byte(preamble+p1+p2), "all.js")
	if err != nil {
		t.Fatal(err)
	}
	if r.Plugins[0].ID != "aaa" || len(r.Plugins) != 2 {
		t.Fatalf("%v", pluginIDs(r))
	}
	if got, want := r.Plugins[0].Text, preamble+p1; got != want {
		t.Fatalf("first segment:\n%q\nwant\n%q", got, want)
	}
	if r.Plugins[0].SHA256 != sha256Hex(preamble+p1) || r.Plugins[0].Size != len(preamble+p1) {
		t.Fatalf("first segment sha256 %s size %d", r.Plugins[0].SHA256, r.Plugins[0].Size)
	}
	if r.Plugins[1].SHA256 != sha256Hex(p2) || r.Plugins[1].Text != p2 {
		t.Fatalf("second segment %q", r.Plugins[1].Text)
	}
}

// Two plugins written back to back: the end of one header (there is no body line between them) is
// followed directly by the opening line of the next.
func TestMergedPluginsBackToBack(t *testing.T) {
	// written by hand: doc() always ends with a newline, and here the second header starts right after
	// the first one's closing line (no body line in between)
	first := "// ==OpenTonePlugin==\n// @id aaa\n// @name 甲\n// @version 1.0.0\n// @api 1\n// ==/OpenTonePlugin==\n"
	second := "// ==OpenTonePlugin==\n// @id bbb\n// @name 乙\n// @version 1.0.0\n// @api 1\n// ==/OpenTonePlugin==\n" + searchBody + "\n"
	merged := "// head\n" + first + second
	if !strings.Contains(merged, headerEndLine+"\n"+headerLine) {
		t.Fatalf("the fixture is not back to back:\n%s", merged)
	}
	r, err := Recognize([]byte(merged), "two.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plugins) != 2 || r.Plugins[0].ID != "aaa" || r.Plugins[1].ID != "bbb" || len(r.Skipped) != 0 {
		t.Fatalf("%v skipped=%s", pluginIDs(r), skippedText(r))
	}
	if r.Plugins[0].Text != "// head\n"+first || r.Plugins[1].Text != second {
		t.Fatalf("segments:\n%q\n%q", r.Plugins[0].Text, r.Plugins[1].Text)
	}
	// three in a row: the last one has no body either
	third := "// ==OpenTonePlugin==\n// @id ccc\n// @name 丙\n// @version 1.0.0\n// @api 1\n// ==/OpenTonePlugin==\n"
	r, err = Recognize([]byte(first+second+third), "three.js")
	if err != nil || len(r.Plugins) != 3 || len(r.Skipped) != 0 {
		t.Fatalf("%v %v %s", pluginIDs(r), err, skippedText(r))
	}
	// the opening line alone inside a header is not a cut (one plugin stays one plugin)
	hdr := map[string]string{"id": "one", "name": "一"}
	body := "// " + headerLine + " in a comment\n" + searchBody
	r, err = Recognize([]byte(doc(hdr, body)), "one.js")
	if err != nil || len(r.Plugins) != 1 || r.Plugins[0].Text != doc(hdr, body) {
		t.Fatalf("%v %v", pluginIDs(r), err)
	}
}

// zipEntry says what a rewritten zip record declares about one entry.
type zipEntry struct {
	method int    // -1 = leave it
	size   uint32 // 0 = leave it
}

// rewriteZip patches the zip's two records of each named entry: the local header at the start of the
// data and the central directory at the end.
func rewriteZip(t *testing.T, z []byte, edit map[string]zipEntry) []byte {
	t.Helper()
	out := append([]byte(nil), z...)
	set32 := func(at int, v uint32) {
		out[at], out[at+1], out[at+2], out[at+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	patch := func(head, nameOff, sizeOff, compOff, methodOff int) {
		nameLen := int(out[head+nameOff]) | int(out[head+nameOff+1])<<8
		want, ok := edit[string(out[head+nameOff+2:head+nameOff+2+nameLen])]
		if !ok {
			return
		}
		if want.method >= 0 {
			out[head+methodOff], out[head+methodOff+1] = byte(want.method), 0
		}
		if want.size != 0 {
			set32(head+sizeOff, want.size)
			if compOff != 0 {
				set32(head+compOff, want.size)
			}
		}
	}
	found := 0
	for at := 0; ; {
		i := bytes.Index(out[at:], []byte("PK\x03\x04"))
		if i < 0 {
			break
		}
		head := at + i
		at = head + 4
		patch(head, 26, 22, 18, 8)
		found++
	}
	for at := 0; ; {
		i := bytes.Index(out[at:], []byte("PK\x01\x02"))
		if i < 0 {
			break
		}
		head := at + i
		at = head + 4
		patch(head, 28, 24, 20, 10)
		found++
	}
	if found < 2*len(edit) {
		t.Fatalf("rewrote %d records for %d entries", found, len(edit))
	}
	return out
}

// A zip whose headers lie about the size of its entries is refused by what it really inflates: one
// entry over 1 MB, and 17 stored entries of 1 MB each (a declared total of 17 bytes) over 16 MB.
func TestZipLimitsFollowActualBytes(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	body := "DEEPSEEK_API_KEY=" + strings.Repeat("a", MaxEntryBytes)
	f, err := w.Create("liar.env")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lying := rewriteZip(t, buf.Bytes(), map[string]zipEntry{"liar.env": {method: -1, size: 1}})
	if len(lying) > 16<<10 { // 1 MB of 'a' deflates to a kilobyte: the archive itself says nothing
		t.Fatalf("the fixture is %d bytes", len(lying))
	}
	_, err = Recognize(lying, "liar.zip")
	if err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Fatalf("an entry that lies about its size: %v", err)
	}

	var total bytes.Buffer
	tw := zip.NewWriter(&total)
	for i := 0; i < 17; i++ {
		f, err := tw.Create(fmt.Sprintf("f%02d.txt", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("x" + strings.Repeat("a", MaxEntryBytes-1))); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if len(total.Bytes()) > MaxInputBytes {
		t.Fatalf("the fixture is %d bytes, it must fit in the input limit to test the unzipped limit", total.Len())
	}
	lyingTotal := rewriteZip(t, total.Bytes(), map[string]zipEntry{
		"f00.txt": {method: -1, size: 1}, "f01.txt": {method: -1, size: 1}, "f02.txt": {method: -1, size: 1},
		"f03.txt": {method: -1, size: 1}, "f04.txt": {method: -1, size: 1}, "f05.txt": {method: -1, size: 1},
		"f06.txt": {method: -1, size: 1}, "f07.txt": {method: -1, size: 1}, "f08.txt": {method: -1, size: 1},
		"f09.txt": {method: -1, size: 1}, "f10.txt": {method: -1, size: 1}, "f11.txt": {method: -1, size: 1},
		"f12.txt": {method: -1, size: 1}, "f13.txt": {method: -1, size: 1}, "f14.txt": {method: -1, size: 1},
		"f15.txt": {method: -1, size: 1}, "f16.txt": {method: -1, size: 1},
	})
	if _, err := Recognize(lyingTotal, "lying-total.zip"); err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Fatalf("a total that lies about its size: %v", err)
	}
}

// The entry count is read from the end-of-central-directory record, before the central directory is
// parsed: a zip declaring 65 entries is refused even though its records are small.
func TestZipEntryCountCheckedBeforeParsing(t *testing.T) {
	var many [][2]string
	for i := 0; i < 3; i++ {
		many = append(many, [2]string{fmt.Sprintf("f%d.txt", i), "x\n"})
	}
	z := zipOfPairs(t, many)
	lying := append([]byte(nil), z...)
	// EOCD: "PK\x05\x06" + 18 bytes; the entries on this disk are at +8, the total at +10
	eocd := bytes.LastIndex(lying, []byte("PK\x05\x06"))
	if eocd < 0 {
		t.Fatal("no EOCD")
	}
	lying[eocd+8], lying[eocd+9] = 65, 0
	if _, err := Recognize(lying, "n.zip"); err == nil || !strings.Contains(err.Error(), "64") {
		t.Fatalf("EOCD count 65: %v", err)
	}
	// (the three records in the directory still describe a small archive)
	// a zip whose EOCD cannot be read at all is refused with its own words
	if _, err := Recognize(append([]byte("PK\x03\x04"), make([]byte, 10)...), "bad.zip"); err == nil {
		t.Fatal("a zip without a directory was accepted")
	}
}

// An address for a remote service without a key is not imported (a skipped item with the reason, not
// an error: the rest of the file still goes through); an address on this machine needs no key. A key
// takes the address of its own name first, and only then the catalog's address for it.
func TestEnvAddressWithoutKeyOffMachine(t *testing.T) {
	r, err := Recognize([]byte("OPENAI_BASE_URL=https://api.openai.com/v1\n"), "x.env")
	if err == nil || !strings.Contains(err.Error(), "缺 Key") {
		t.Fatalf("a file with nothing else: %v", err)
	}
	r, err = Recognize([]byte("OPENAI_BASE_URL=https://api.openai.com/v1\nDEEPSEEK_API_KEY=sk-ok\n"), "x.env")
	if err != nil {
		t.Fatalf("%v", err)
	}
	// the key belongs to DeepSeek: it takes DeepSeek's address from the catalog, not OPENAI_BASE_URL
	if len(r.Models) != 1 || r.Models[0].BaseURL != "https://api.deepseek.com" || r.Models[0].Key != "sk-ok" {
		t.Fatalf("%+v", r.Models)
	}
	// a file that is only a keyless address: skipped with the reason, and nothing else to import
	_, err = Recognize([]byte("OPENAI_BASE_URL=https://api.openai.com/v1\nOPENAI_API_KEY=os.environ/KEY\n"), "x.env")
	if err == nil || !strings.Contains(err.Error(), "缺 Key") {
		t.Fatalf("skipped: %v", err)
	}
	// the same thing inside a zip is a skipped item beside what the zip does hold
	z := zipOf(t, map[string]string{"a.js": pluginSrc("aaa"), ".env": "OPENAI_BASE_URL=https://api.openai.com/v1\n"})
	r, err = Recognize(z, "bundle.zip")
	if err != nil || len(r.Plugins) != 1 || len(r.Models) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Message, "缺 Key") || !strings.Contains(r.Skipped[0].Message, "api.openai.com") {
		t.Fatalf("skipped %s", skippedText(r))
	}
	// the same name as the key: that address is the one meant
	r, err = Recognize([]byte("DEEPSEEK_BASE_URL=https://proxy.example.com/v1\nDEEPSEEK_API_KEY=sk-ok\n"), "x.env")
	if err != nil || len(r.Models) != 1 || r.Models[0].BaseURL != "https://proxy.example.com/v1" || len(r.Skipped) != 0 {
		t.Fatalf("%+v %v %s", r.Models, err, skippedText(r))
	}
	// this machine's models need no key (any port), other loopback names do not count as https
	for _, c := range []struct {
		env  string
		loop bool
	}{
		{"OPENAI_BASE_URL=http://127.0.0.1:8080/v1\n", true},
		{"OPENAI_BASE_URL=http://localhost:1234/v1\n", true},
		{"OPENAI_BASE_URL=https://127.0.0.1/v1\n", false},
		{"OPENAI_BASE_URL=http://10.0.0.2:8080/v1\n", false}, // plain http off this machine: refused, never skipped
	} {
		r, err := Recognize([]byte(c.env), "x.env")
		if c.loop {
			if err != nil || len(r.Models) != 1 || r.Models[0].Key != "" || len(r.Skipped) != 0 {
				t.Errorf("%q: %+v %v", c.env, r, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q: %+v", c.env, r)
		}
	}
}

// A zip bomb is stopped while it inflates: an entry that would take the archive past 16 MB is cut at
// that point (the reader is handed a budget), not read whole and then measured.
func TestZipBombStopsAtTheByteBudget(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	// 64 entries of exactly 1 MB of zeros: 64 MB unzipped, a few dozen KB on disk
	for i := 0; i < MaxEntries; i++ {
		f, err := w.Create(fmt.Sprintf("f%02d.txt", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(make([]byte, MaxEntryBytes)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if buf.Len() > MaxInputBytes/4 {
		t.Fatalf("the fixture is %d bytes on disk", buf.Len())
	}
	start := time.Now()
	_, err := Recognize(buf.Bytes(), "bomb.zip")
	took := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Fatalf("a 64 MB zip: %v", err)
	}
	// it stops around the 16th entry: reading 64 MB of zeros takes far longer than the first 16
	if took > 2*time.Second {
		t.Fatalf("the archive was inflated whole (%v)", took)
	}
}

// A model named after its service (EXAMPLE_MODEL next to EXAMPLE_BASE_URL / EXAMPLE_API_KEY) is that
// service's model: without it the service comes out 待选 and the user has to name it. The name is no
// convention of any SDK, so it only counts alongside that service — a stray one alone is still no service.
func TestEnvModelNamedForItsService(t *testing.T) {
	for name, tc := range map[string]struct{ text, wantModel, wantBase string }{
		"key, address, model (loopback, no key)": {text: "EXAMPLE_API_KEY=\nEXAMPLE_BASE_URL=http://127.0.0.1:11434/v1\nEXAMPLE_MODEL=m-1\n", wantModel: "m-1", wantBase: "http://127.0.0.1:11434/v1"},
	} {
		r, err := Recognize([]byte(tc.text), ".env")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(r.Models) != 1 || r.Models[0].Model != tc.wantModel || r.Models[0].BaseURL != tc.wantBase {
			t.Fatalf("%s: %+v", name, r.Models)
		}
	}
	// alone, a XXX_MODEL is no service
	if r, err := Recognize([]byte("EXAMPLE_MODEL=m-1\n"), "x.txt"); err == nil && (len(r.Models) != 0) {
		t.Fatalf("a bare model name made a service: %+v", r.Models)
	}
	// the generic OPENAI_MODEL still works, and a service's own name wins over another prefix's
	r, err := Recognize([]byte("OPENAI_API_KEY=k\nOPENAI_BASE_URL=https://api.example.com/v1\nOPENAI_MODEL=a\nDEEPSEEK_MODEL=b\n"), ".env")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Models) != 1 || r.Models[0].Model != "a" {
		t.Fatalf("models %+v", r.Models)
	}
}
