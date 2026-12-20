// Package setup recognises a file or a text the user brings in: 音源插件 (one, several merged into one
// file, a plugin manifest, a zip of any of those) and model services (an environment file, LiteLLM's
// model_list, this app's agent.toml, loose JSON). It is a pure function of the bytes: no network, no
// plugin code runs here. The API that uses it (POST /api/setup/inspect) then checks each plugin the
// normal way (plugin.Manager.InspectBatch).
//
// What it reads follows public conventions instead of a format of our own (docs/PLUGIN-SPEC.md §7.6);
// docs/wiki/platform/setup-import.md has the rules and the code map.
package setup

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
)

// Limits of one import (R1).
const (
	MaxInputBytes = 16 << 20 // the whole input, a zip included
	MaxEntryBytes = 1 << 20  // one item unzipped (= plugin.MaxSourceBytes)
	MaxTotalBytes = 16 << 20 // everything unzipped
	MaxEntries    = 64       // files in a zip
	MaxPlugins    = 32
	MaxModels     = 32
)

// zipMagic starts every zip file.
var zipMagic = []byte("PK\x03\x04")

// headerLine starts each plugin of a merged file; headerEndLine closes one.
const (
	headerLine    = "// ==OpenTonePlugin=="
	headerEndLine = "// ==/OpenTonePlugin=="
)

// Error is a readable reason the input was refused (shown to the user as is).
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func badf(format string, a ...any) error { return &Error{Message: fmt.Sprintf(format, a...)} }

// knownFormats is what the reason on junk input lists.
const knownFormats = "认得的格式：OpenTone 音源插件（.js，带 // ==OpenTonePlugin== 注释头；多个插件可以合并在一个文件里）、" +
	"插件清单（.json，顶层有 plugins 数组）、zip 压缩包（里面放插件、清单、.env 或 YAML）、" +
	"模型服务（.env 环境变量、LiteLLM 的 model_list、OpenTone 的 agent.toml、带接口地址与 Key 的 JSON）"

// modelFormats is what a file that is not a plugin, a manifest or a model service says.
const modelFormats = "模型服务的写法：环境变量（OPENAI_API_KEY=… 与 OPENAI_BASE_URL=…，或 DEEPSEEK_API_KEY 这样的常见名字）、" +
	"LiteLLM 的 model_list、OpenTone 的 agent.toml、带 base_url / api_key / model 的 JSON"

// LinkZip is the Kind of a Pending whose link names a zip: read again as one more input.
const LinkZip = "zip"

// Source of a staged plugin.
const (
	OriginFile    = "file"
	OriginText    = "text"
	OriginURL     = "url"
	OriginBuiltin = "builtin" // a plugin carried in the binary (R10), imported like a file
)

// Result is what the input was found to contain.
type Result struct {
	Name string // the manifest's desc, the zip file name, else ""
	// NameFromFile is true while Name is only the given file name, so a manifest's desc inside the zip
	// can still name the import.
	NameFromFile bool
	Plugins      []PluginItem // plugins whose text is here (a file, a zip entry, a segment of a merged file)
	Pending      []Pending    // plugins named by a manifest that have to be downloaded first
	Models       []Model
	Skipped      []Skipped
}

// PluginItem is one plugin's source, ready to be checked in the sandbox.
type PluginItem struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	UpdateURL       string   `json:"updateURL,omitempty"`
	DownloadURL     string   `json:"downloadURL,omitempty"`
	SHA256          string   `json:"sha256"`
	Size            int      `json:"size"`
	Source          string   `json:"source"`                    // the zip entry name or "文件名 第 N 段"; where it came from
	Origin          string   `json:"origin"`                    // file | text | url
	SourceURL       string   `json:"sourceUrl,omitempty"`       // the link it was downloaded from
	Integrity       string   `json:"integrity,omitempty"`       // the manifest entry's W3C SRI value, when it had one
	IntegrityOK     bool     `json:"integrityOk"`               // ...and it matched this text
	DeclaredName    string   `json:"declaredName,omitempty"`    // the manifest's name, for display only
	DeclaredVersion string   `json:"declaredVersion,omitempty"` // the manifest's version, for display only
	Hosts           []string `json:"hosts"`                     // what the header declares, for display before the check
	Sources         []Source `json:"sources"`                   // the 音源 it provides, for display before the check
	Text            string   `json:"-"`
	path            string   // the zip entry, for a manifest's relative link
}

// Source is one 音源 a plugin provides (the runtime's view of it), for display before the check.
type Source = plugin.Source

// Pending is a link the input names and that has to be downloaded before it can be used: a plugin, or
// (when a manifest or a link leads to a zip) the zip itself, read again as one more input.
type Pending struct {
	URL             string `json:"url"`
	DeclaredName    string `json:"declaredName,omitempty"`
	DeclaredVersion string `json:"declaredVersion,omitempty"`
	Integrity       string `json:"integrity,omitempty"`
	Source          string `json:"source"`         // the manifest entry it came from, for messages
	Kind            string `json:"kind,omitempty"` // "" = a plugin file; "zip" = read as an archive
}

// Model is one model service found in the input. The key stays in the sidecar's staging area and never
// in a response; HasKey says only whether the input carried one.
type Model struct {
	Name          string `json:"name"`
	BaseURL       string `json:"baseURL"`
	Host          string `json:"host"`
	Model         string `json:"model"`
	Key           string `json:"-"`
	ContextWindow int    `json:"contextWindow,omitempty"`
	Source        string `json:"source,omitempty"` // where in the input it was (entry name, "DEEPSEEK_API_KEY")
}

// Skipped is something the input contained that is not used, and why.
type Skipped struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// Options say where an input came from. The zero value is a file or pasted text.
type Options struct {
	Origin    string // OriginFile (default) | OriginText | OriginURL | OriginBuiltin
	SourceURL string // OriginURL: the link the bytes were downloaded from
}

// Recognize reads raw (text, or a zip) with the given file name, which is only used for display.
func Recognize(raw []byte, filename string) (*Result, error) {
	return RecognizeWith(raw, filename, Options{})
}

// RecognizeWith is Recognize with where the bytes came from.
func RecognizeWith(raw []byte, filename string, o Options) (*Result, error) {
	if len(raw) > MaxInputBytes {
		return nil, badf("文件超过 16 MB，一次最多 16 MB")
	}
	if o.Origin == "" {
		o.Origin = OriginFile
	}
	r := &Result{Name: strings.TrimSpace(filename), NameFromFile: true, Plugins: []PluginItem{},
		Pending: []Pending{}, Models: []Model{}, Skipped: []Skipped{}}
	if bytes.HasPrefix(raw, zipMagic) {
		if err := r.readZip(raw, o, o); err != nil {
			return nil, err
		}
	} else {
		if !utf8.Valid(raw) {
			return nil, badf("这不是 UTF-8 文本（可能是别的编码或二进制文件）。%s", knownFormats)
		}
		text := strings.TrimPrefix(string(raw), "\uFEFF")
		if strings.TrimSpace(text) == "" {
			return nil, badf("内容是空的。%s", knownFormats)
		}
		if err := r.readText(text, strings.TrimSpace(filename), o); err != nil {
			return nil, err
		}
	}
	if len(r.Plugins)+len(r.Pending) > MaxPlugins {
		return nil, badf("音源插件超过 %d 个，一次最多导入 %d 个", MaxPlugins, MaxPlugins)
	}
	if len(r.Models) > MaxModels {
		return nil, badf("模型服务超过 %d 个，一次最多导入 %d 个", MaxModels, MaxModels)
	}
	if len(r.Plugins) == 0 && len(r.Pending) == 0 && len(r.Models) == 0 {
		if len(r.Skipped) > 0 {
			return nil, badf("没认出可导入的内容：%s", r.Skipped[0].Name+" "+r.Skipped[0].Message)
		}
		return nil, badf("没认出可导入的内容。%s", knownFormats)
	}
	return r, nil
}

// ---- zip ----

// Manifest is a recognised plugin manifest (PLUGIN-SPEC §7.6: the shape MusicFree uses).
type Manifest struct {
	Name    string
	Plugins []ManifestItem
}

// ManifestItem is one entry of a manifest: a plugin's https link (or a path inside the zip) and what
// the manifest says about it (display only: the plugin's own header wins).
type ManifestItem struct {
	Name      string // display: the name, else "第 N 项"
	Version   string
	URL       string
	Integrity string
	Desc      string // why the entry cannot be used; empty when it is fine
	kind      string // "zip" when the link names an entry of the zip it came in (no https link involved)
}

// ParseManifest reads a plugin manifest, or nil when raw is not one (no plugins array).
func ParseManifest(raw []byte) *Manifest {
	var top struct {
		Desc    *string         `json:"desc"`
		Plugins json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &top); err != nil || top.Plugins == nil {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(top.Plugins, &items); err != nil {
		return &Manifest{} // "plugins" is there but is not an array: a manifest with nothing in it
	}
	mf := &Manifest{}
	if top.Desc != nil {
		mf.Name = oneLine(*top.Desc, 60)
	}
	for i, raw := range items {
		it := ManifestItem{Name: fmt.Sprintf("第 %d 项", i+1)}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			it.Desc = "清单的项不是对象"
			mf.Plugins = append(mf.Plugins, it)
			continue
		}
		it.URL = str(obj, "url", "srcUrl", "src_url")
		it.Version = str(obj, "version")
		it.Integrity = str(obj, "integrity")
		if name := str(obj, "name"); name != "" {
			it.Name = fmt.Sprintf("第 %d 项（%s）", i+1, oneLine(name, 40))
		}
		switch {
		case it.URL == "":
			it.Desc = "缺少 url（插件文件的地址）"
		case it.Integrity != "" && integrityAlg(it.Integrity) == "":
			it.Desc = fmt.Sprintf("integrity %q 不是 sha256- / sha384- / sha512- 加 base64 的写法", oneLine(it.Integrity, 40))
		}
		mf.Plugins = append(mf.Plugins, it)
	}
	return mf
}

// readZip walks the archive. Entry names are used for display only, never to write anything.
//
// Every limit is on what the archive really holds, not on what its headers claim: the entry count comes
// from the end-of-central-directory record (read before the directory is parsed), and the sizes are
// counted while inflating, so a header that lies (or a zip bomb) is caught and stopped at the limit.
//
// origin is how the bytes came in (a link that leads to a zip: its items keep that link as their
// source and update address); links is how the links a manifest inside names came in (a plugin named by
// a manifest of a downloaded zip was named by the link too).
func (r *Result) readZip(raw []byte, origin, links Options) error {
	if n, err := zipEntryCount(raw); err != nil {
		return badf("压缩包读不了：%v", err)
	} else if n > MaxEntries {
		return badf("压缩包里有 %d 个文件，一次最多 %d 个", n, MaxEntries)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return badf("压缩包读不了：%v", err)
	}
	entries := make([]*zip.File, 0, len(zr.File))
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() {
			entries = append(entries, f)
		}
	}
	if len(entries) > MaxEntries {
		return badf("压缩包里有超过 %d 个文件，一次最多 %d 个", MaxEntries, MaxEntries)
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	// byPath lets a manifest's relative link find the entry it names; the entry was read in the loop.
	byPath := map[string]string{}
	var manifests []*Manifest
	total := 0
	for _, f := range entries {
		// what is left of the 16 MB after the entries read so far: an entry that would cross it is
		// stopped while it inflates, not after it has been read
		body, err := readEntry(f, MaxEntryBytes, MaxTotalBytes-total)
		if err != nil {
			return err
		}
		total += len(body)
		name := displayName(f.Name)
		switch extOf(f.Name) {
		case ".js", ".mjs":
			if !utf8.Valid(body) {
				r.skip(name, "不是 UTF-8 文本")
				continue
			}
			text := strings.TrimPrefix(string(body), "\uFEFF")
			if strings.Contains(text, headerLine) {
				r.splitPlugins(text, name, origin.Origin, origin.SourceURL, f.Name)
				byPath[cleanZipPath(f.Name)] = text
				continue
			}
			if bytes.Contains(body, []byte("module.exports")) {
				r.skip(name, notAPluginReason)
				continue
			}
			r.skip(name, "不是 OpenTone 音源插件，已忽略")
		case ".json", ".yaml", ".yml", ".toml", ".env", ".txt", ".properties", ".conf", ".cfg", ".ini":
			if !utf8.Valid(body) {
				r.skip(name, "不是 UTF-8 文本")
				continue
			}
			text := strings.TrimPrefix(string(body), "\uFEFF")
			if mf := ParseManifest([]byte(text)); mf != nil {
				manifests = append(manifests, mf)
				// the manifest's desc names the import, over the zip's file name
				if mf.Name != "" && (r.Name == "" || r.NameFromFile) {
					r.Name, r.NameFromFile = mf.Name, false
				}
				continue
			}
			modelsBefore := len(r.Models)
			added, err := r.readModelText(text, name, modelsBefore)
			if err != nil {
				r.skip(name, err.Error())
			} else if !added && looksJSON(text) {
				added, err = r.readLooseJSON(text, name, modelsBefore) // anything that holds JSON, whatever its name
				if err != nil {
					r.skip(name, err.Error())
				}
			}
			if !added && err == nil {
				r.skip(name, "不是插件、清单或模型服务的文件。"+modelFormats)
			}
		default:
			r.skip(name, "不是插件、清单或模型服务的文件，已忽略")
		}
	}
	for _, mf := range manifests {
		r.addManifest(mf, byPath, links)
	}
	r.orderNamedManifests(manifests)
	return nil
}

// orderNamedManifests puts the plugins a manifest names first, in the order the manifest wrote them:
// a zip is walked in file-name order, but the manifest's order is the one the user chose, and the
// install order follows it (the settings list keeps this order for the default priority).
func (r *Result) orderNamedManifests(manifests []*Manifest) {
	if len(manifests) == 0 {
		return
	}
	named := map[string]bool{}
	out := make([]PluginItem, 0, len(r.Plugins))
	for _, mf := range manifests {
		for _, it := range mf.Plugins {
			p := cleanZipPath(it.URL)
			if named[p] {
				continue
			}
			for _, pi := range r.Plugins {
				if pi.path == p {
					named[p] = true
					out = append(out, pi)
					break
				}
			}
		}
	}
	for _, pi := range r.Plugins {
		if !named[pi.path] {
			out = append(out, pi)
		}
	}
	r.Plugins = out
}

// readEntry reads one entry, never more than limit bytes and never past the budget left: what comes out
// of it is what counts, so a header that claims a small file cannot hide a big one, and an entry that
// would take the whole archive over 16 MB is stopped at that point instead of being read first.
func readEntry(f *zip.File, limit, budget int) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, badf("压缩包里的 %s 读不了：%v", displayName(f.Name), err)
	}
	defer rc.Close()
	allowed := min(limit, max(budget, 0))
	body, err := io.ReadAll(io.LimitReader(rc, int64(allowed)+1))
	if err != nil {
		return nil, badf("压缩包里的 %s 解不开：%v", displayName(f.Name), err)
	}
	if len(body) > limit {
		return nil, badf("压缩包里的 %s 解开后超过 %d MB", displayName(f.Name), max(1, limit>>20))
	}
	if len(body) > allowed || budget <= 0 {
		return nil, badf("压缩包解开后超过 16 MB")
	}
	return body, nil
}

// zipEntryCount is the number of entries the archive's end-of-central-directory record declares. It is
// the last thing in a zip (a comment may follow), so it is read before the central directory is
// parsed: an archive that declares more entries than the limit never gets that far.
func zipEntryCount(raw []byte) (int, error) {
	const (
		eocdLen    = 22
		eocdSig    = "PK\x05\x06"
		maxComment = 1 << 16
	)
	if len(raw) < eocdLen {
		return 0, &zipNoDirectory{}
	}
	// ZIP64: the record's fields are all 0xFFFF and a zip64 locator sits right before it
	start := len(raw) - eocdLen - min(len(raw)-eocdLen, maxComment)
	for i := len(raw) - eocdLen; i >= start; i-- {
		if string(raw[i:i+4]) != eocdSig {
			continue
		}
		n := int(raw[i+10]) | int(raw[i+11])<<8
		if n != 0xFFFF {
			return max(n, int(raw[i+8])|int(raw[i+9])<<8), nil
		}
		// zip64: the real count is in the zip64 end of central directory record the locator names
		if i >= 20 && string(raw[i-20:i-16]) == "PK\x06\x07" {
			off := int64(raw[i-20+8]) | int64(raw[i-20+9])<<8 | int64(raw[i-20+10])<<16 | int64(raw[i-20+11])<<24
			at := off + 32 // the total count sits 32 bytes into that record
			if off >= 0 && at+8 <= int64(len(raw)) && string(raw[off:off+4]) == "PK\x06\x06" {
				n64 := int64(raw[at]) | int64(raw[at+1])<<8 | int64(raw[at+2])<<16 | int64(raw[at+3])<<24
				if n64 > MaxEntries {
					return MaxEntries + 1, nil // only the limit matters here; its models are not used
				}
				return int(n64), nil
			}
		}
		return MaxEntries + 1, nil // says zip64 but does not carry it: nothing to trust, refuse
	}
	return 0, &zipNoDirectory{}
}

// zipNoDirectory is a file that starts like a zip but has no end-of-central-directory record.
type zipNoDirectory struct{}

func (*zipNoDirectory) Error() string {
	return "找不到压缩包的目录（文件不完整或不是压缩包）"
}

// ---- one text ----

// readText recognises one text (a file of its own, pasted, or downloaded from a link).
func (r *Result) readText(text, name string, o Options) error {
	modelsBefore := len(r.Models)
	switch {
	case strings.Contains(text, headerLine):
		r.splitPlugins(text, name, o.Origin, o.SourceURL, "")
		return nil
	case looksJSON(text):
		if mf := ParseManifest([]byte(text)); mf != nil {
			if mf.Name != "" {
				r.Name, r.NameFromFile = mf.Name, false
			}
			r.addManifest(mf, nil, o)
			return nil
		}
	}
	// this text's own models: a model another file of the same zip already added must not make an
	// address-only JSON here look recognised
	added, err := r.readModelText(text, name, modelsBefore)
	if err != nil {
		return err
	}
	if added {
		return nil
	}
	if strings.Contains(text, "module.exports") {
		return badf("%s 不是 OpenTone 音源插件：%s", nameOr(name), notAPluginReason)
	}
	return badf("没认出这是什么。%s", knownFormats)
}

// addManifest adds what a manifest names: links to download later, or entries of the zip it came in.
// byPath is that zip (nil outside one): a relative link resolves inside it only. o says how the bytes
// that hold the manifest came in: a link that names a zip gets the same source and limit as the input.
func (r *Result) addManifest(mf *Manifest, byPath map[string]string, o Options) {
	for _, it := range mf.Plugins {
		switch {
		case it.Desc != "":
			r.skip(it.Name, it.Desc)
		case isHTTPS(it.URL):
			r.Pending = append(r.Pending, Pending{URL: it.URL, DeclaredName: it.Name, DeclaredVersion: it.Version,
				Integrity: it.Integrity, Source: it.Name, Kind: linkKind(it.URL)})
		case byPath == nil:
			r.skip(it.Name, "清单里的链接必须是 https 地址（包里内相对路径只在压缩包里有效）")
		case strings.Contains(it.URL, ":"):
			r.skip(it.Name, "清单里的链接必须是 https 地址")
		default:
			text, ok := byPath[cleanZipPath(it.URL)]
			if !ok {
				r.skip(it.Name, fmt.Sprintf("清单里的相对路径 %s 在压缩包里找不到（只按包内路径解析，不能指向包外）", oneLine(it.URL, 60)))
				continue
			}
			// annotate the plugin this entry names (it was already recognised as a zip entry)
			p := cleanZipPath(it.URL)
			found := false
			for i := range r.Plugins {
				if r.Plugins[i].path != p {
					continue
				}
				if r.Plugins[i].DeclaredName == "" {
					r.Plugins[i].DeclaredName, r.Plugins[i].DeclaredVersion = it.Name, it.Version
				}
				if it.Integrity != "" {
					r.Plugins[i].Integrity, r.Plugins[i].IntegrityOK = it.Integrity, IntegrityOK(it.Integrity, text)
				}
				found = true
				break
			}
			if !found {
				r.skip(it.Name, fmt.Sprintf("%s 不是 OpenTone 音源插件（%s），装不上", oneLine(it.URL, 80), notAPluginReason))
			}
		}
	}
}

const notAPluginReason = "缺 // ==OpenTonePlugin== 注释头，可能是为别的播放器写的插件"

// linkKind is what a manifest's link is expected to lead to: a zip (read as one more input) when the
// link itself says so, else a plugin file.
func linkKind(link string) string {
	if extOf(linkPath(link)) == ".zip" || extOf(linkPath(link)) == ".pk3" {
		return LinkZip
	}
	return ""
}

// linkPath is the path of a link, without the query and fragment (?raw=… says nothing about the type).
func linkPath(link string) string {
	if u, err := url.Parse(link); err == nil {
		return u.Path
	}
	return link
}

// ---- plugins ----

// splitPlugins cuts a text at every // ==OpenTonePlugin== line that starts a header block: one that
// follows no line of a header — neither an opening line (that marker is also inside a header: cutting
// there would split one plugin in two) nor a closing line (two plugins may be written back to back,
// with nothing between the end of one header and the start of the next). What comes before the first
// one belongs to the first plugin, so each segment hashes exactly like that segment written as a file of
// its own.
// zipPath is the entry the text is (for a manifest's relative link to find it); it is "" when the
// text is not a zip entry.
func (r *Result) splitPlugins(text, source, origin, sourceURL, zipPath string) {
	text = strings.TrimPrefix(text, "\uFEFF")
	var start []int
	at := 0
	prev := "" // the last line that was not blank
	for _, line := range strings.SplitAfter(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			if strings.HasPrefix(t, headerLine) && !strings.HasPrefix(prev, headerLine) {
				start = append(start, at)
			}
			prev = t
		}
		at += len(line)
	}
	for i := range start {
		if i == 0 && start[0] > 0 {
			start[0] = 0 // the content before the first header is part of the first plugin
		}
		end := len(text)
		if i+1 < len(start) {
			end = start[i+1]
		}
		seg := text[start[i]:end]
		label := segmentLabel(i, source)
		f, err := plugin.ParseFile(seg)
		if err != nil {
			r.skip(label, err.Error())
			continue
		}
		it := PluginItem{ID: f.Header.ID, Name: f.Header.Name, Version: f.Header.Version,
			UpdateURL: f.Header.UpdateURL, DownloadURL: f.Header.DownloadURL,
			Hosts: plugin.SourceHosts(f.Sources), Sources: f.Sources, SHA256: sha256Hex(seg), Size: len(seg),
			Source: label, Origin: origin, SourceURL: sourceURL, Text: seg}
		if i == 0 {
			it.path = cleanZipPath(zipPath)
		}
		if it.Hosts == nil {
			it.Hosts = []string{}
		}
		if it.Sources == nil {
			it.Sources = []Source{}
		}
		r.Plugins = append(r.Plugins, it)
	}
}

// segmentLabel names where a plugin segment came from.
func segmentLabel(i int, source string) string {
	if source == "" {
		source = "粘贴的内容"
	}
	if i == 0 {
		return source
	}
	return fmt.Sprintf("%s 第 %d 段", source, i+1)
}

func (r *Result) skip(name, msg string) {
	r.Skipped = append(r.Skipped, Skipped{Name: name, Message: msg})
}

// ---- helpers ----

// isHTTPS is true for an https address with a host and no user name in it.
func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && plugin.LinkAllowed(u)
}

func extOf(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	return strings.ToLower(name[i:])
}

func looksJSON(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")
}

// displayName is an entry name as the user sees it: no directories, no backslashes.
func displayName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return "（无名条目）"
	}
	return name
}

// cleanZipPath is the entry name with '/' separators and nothing that climbs out of the archive.
func cleanZipPath(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	var parts []string
	for _, p := range strings.Split(name, "/") {
		switch p {
		case "", ".":
			continue
		case "..":
			return ""
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "/")
}

// oneLine shortens s for a message: one line, at most n runes.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
