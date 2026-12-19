// Package plugin runs 音源插件: a JS file holds one plugin, and a plugin holds one or more sources
// (@api 2; an @api 1 file is a plugin with a single source). Each source runs in its own goja sandbox
// and is exposed to the rest of the sidecar as a provider.Provider. The rules are in
// docs/PLUGIN-SPEC.md; the implementation notes are in docs/wiki/platform/plugins.md.
package plugin

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// APIVersion is the @api of a single-source file: the plugin itself is its one source.
const APIVersion = 1

// APIVersionPack is the @api of a file that carries ==OpenToneSource== blocks (a plugin with several
// sources). A build that does not know it refuses the file, as intended.
const APIVersionPack = 2

// MaxSources bounds the sources of one plugin file.
const MaxSources = 32

// MaxSourceBytes bounds a plugin file.
const MaxSourceBytes = 1 << 20

// ReservedIDs cannot be used by plugins (kept for sources built into OpenTone).
var ReservedIDs = map[string]bool{"local": true}

var (
	idRe      = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	versionRe = regexp.MustCompile(`^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})(-[0-9A-Za-z.-]{1,32})?$`)
	hostRe    = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)
	headerKey = regexp.MustCompile(`^//\s*@([a-zA-Z]+)\s*(.*?)\s*$`)
)

// Header is what the ==OpenTonePlugin== comment block declares.
type Header struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	API         int      `json:"api"`
	Author      string   `json:"author,omitempty"`
	Homepage    string   `json:"homepage,omitempty"`
	Description string   `json:"description,omitempty"`
	Hosts       []string `json:"hosts"`
	// UpdateURL and DownloadURL are the user-script keys of the same name: where new versions of the
	// plugin are published. This version only keeps them (a plugin installed from a link without them
	// gets that link instead); nothing fetches them yet.
	UpdateURL   string `json:"updateURL,omitempty"`
	DownloadURL string `json:"downloadURL,omitempty"`
}

// The lines that open and close the comment block.
const (
	headerStart = "// ==OpenTonePlugin=="
	headerEnd   = "// ==/OpenTonePlugin=="
	// The blocks of an @api 2 file: one per source, after the plugin header.
	sourceStart = "// ==OpenToneSource=="
	sourceEnd   = "// ==/OpenToneSource=="
)

// ParseError is a readable reason a plugin file was refused (shown to the user and the model as is).
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

func perr(format string, a ...any) error { return &ParseError{Msg: fmt.Sprintf(format, a...)} }

// ParseHeader reads and validates the header block.
func ParseHeader(src string) (*Header, error) {
	if len(src) > MaxSourceBytes {
		return nil, perr("插件文件超过 1 MB")
	}
	if !utf8.ValidString(src) {
		return nil, perr("插件文件不是 UTF-8 文本")
	}
	src = strings.TrimPrefix(src, "\uFEFF")
	start := strings.Index(src, headerStart)
	closeAt := -1
	if start >= 0 {
		// the closing line of *this* header: a file may hold several plugins one after the other, and
		// must be read as its first one here (setting import cuts the rest off before calling this)
		if i := strings.Index(src[start:], headerEnd); i >= 0 {
			closeAt = start + i
		}
	}
	if start < 0 || closeAt < 0 {
		return nil, perr("缺少 " + headerStart + " … " + headerEnd + " 注释头")
	}
	return parseHeaderKeys(strings.Split(src[start:closeAt], "\n"))
}

// parseHeaderKeys reads the @key lines of one header block.
func parseHeaderKeys(lines []string) (*Header, error) {
	h := &Header{Hosts: []string{}}
	seen := map[string]bool{}
	for _, line := range lines {
		m := headerKey.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		key, val := m[1], m[2]
		if seen[key] {
			return nil, perr("@%s 写了不止一次", key)
		}
		seen[key] = true
		switch key {
		case "id":
			h.ID = val
		case "name":
			h.Name = val
		case "version":
			h.Version = val
		case "api":
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, perr("@api 必须是数字，现在是 %q", val)
			}
			h.API = n
		case "author":
			h.Author = val
		case "homepage":
			h.Homepage = val
		case "description":
			h.Description = val
		case "updateURL":
			h.UpdateURL = val
		case "downloadURL":
			h.DownloadURL = val
		case "hosts":
			for _, part := range strings.Split(val, ",") {
				if p := strings.ToLower(strings.TrimSpace(part)); p != "" {
					h.Hosts = append(h.Hosts, p)
				}
			}
		default:
			// unknown keys are ignored so later @api versions can add fields
		}
	}
	return h, h.validate()
}

func (h *Header) validate() error {
	for _, k := range []struct{ name, v string }{{"id", h.ID}, {"name", h.Name}, {"version", h.Version}} {
		if k.v == "" {
			return perr("缺少必填的 @%s", k.name)
		}
	}
	if !idRe.MatchString(h.ID) {
		return perr("@id %q 不合格：只能用小写字母开头，2～32 位小写字母、数字、- 或 _", h.ID)
	}
	if ReservedIDs[h.ID] {
		return perr("@id %q 是保留名", h.ID)
	}
	if utf8.RuneCountInString(h.Name) > 32 {
		return perr("@name 超过 32 个字")
	}
	if !versionRe.MatchString(h.Version) {
		return perr("@version %q 不是 x.y.z 形式的版本号", h.Version)
	}
	if !seenAPI(h.API) {
		return perr("@api %d 不受支持（这个版本的 OpenTone 只认 @api %d 和 %d）", h.API, APIVersion, APIVersionPack)
	}
	for _, k := range []struct{ name, v string }{{"homepage", h.Homepage}, {"updateURL", h.UpdateURL}, {"downloadURL", h.DownloadURL}} {
		if !httpsURL(k.v) {
			return perr("@%s 必须是 https 地址", k.name)
		}
	}
	if utf8.RuneCountInString(h.Description) > 200 {
		return perr("@description 超过 200 字")
	}
	if utf8.RuneCountInString(h.Author) > 64 {
		return perr("@author 超过 64 字")
	}
	if len(h.Hosts) > 32 {
		return perr("@hosts 最多 32 项")
	}
	for _, host := range h.Hosts {
		if err := checkHostPattern(host); err != nil {
			return err
		}
	}
	return nil
}

// httpsURL is true for "" (not set) and for an absolute https address without a user name or
// password in it (those would be sent to whoever reads the log or the database copy).
func httpsURL(v string) bool {
	if v == "" {
		return true
	}
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func seenAPI(n int) bool { return n == APIVersion || n == APIVersionPack }

func checkHostPattern(p string) error {
	bare := strings.TrimPrefix(p, "*.")
	if p == "*" || strings.Contains(bare, "*") {
		return perr("@hosts 里的 %q 不允许：通配符只能写成 *.example.com", p)
	}
	if _, err := netip.ParseAddr(strings.Trim(bare, "[]")); err == nil {
		return perr("@hosts 里不能写 IP 地址（%q）", p)
	}
	if bare == "localhost" || strings.HasSuffix(bare, ".localhost") || strings.HasSuffix(bare, ".local") {
		return perr("@hosts 里不能写本机或局域网域名（%q）", p)
	}
	if !hostRe.MatchString(p) {
		return perr("@hosts 里的 %q 不是合格的域名", p)
	}
	return nil
}

// HostAllowed reports whether host (lower case, no port) matches one of the patterns.
func HostAllowed(patterns []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, p := range patterns {
		if strings.HasPrefix(p, "*.") {
			if strings.HasSuffix(host, p[1:]) && len(host) > len(p)-1 {
				return true
			}
		} else if host == p {
			return true
		}
	}
	return false
}

// CompareVersions returns -1, 0, 1 comparing x.y.z[-pre] versions (a pre-release sorts before its release).
func CompareVersions(a, b string) int {
	pa, preA, _ := strings.Cut(a, "-")
	pb, preB, _ := strings.Cut(b, "-")
	na, nb := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < 3; i++ {
		x, y := atoiOr0(na, i), atoiOr0(nb, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	case preA < preB:
		return -1
	default:
		return 1
	}
}

func atoiOr0(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	n, _ := strconv.Atoi(parts[i])
	return n
}

// Source is one ==OpenToneSource== block: one runnable 音源 inside a plugin. For an @api 1 file the
// plugin itself is its only source (the plugin's id, name and @hosts).
type Source struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Hosts       []string `json:"hosts"`
}

// File is a whole plugin file: the plugin header and its sources, each with the text compiled for it.
type File struct {
	Header  *Header
	Sources []Source
	// Texts has one entry per source: the shared lead-in (everything before the first source block)
	// plus that source's body. Everything else is blanked, so line numbers match the file.
	Texts []string
}

// SourceHosts is the union of the sources' @hosts, in the order they first appear.
func SourceHosts(ss []Source) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range ss {
		for _, h := range s.Hosts {
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// ParseFile reads a whole plugin file: the plugin header and its sources (@api 2), or the one source
// an @api 1 plugin is.
func ParseFile(src string) (*File, error) {
	if len(src) > MaxSourceBytes {
		return nil, perr("插件文件超过 1 MB")
	}
	if !utf8.ValidString(src) {
		return nil, perr("插件文件不是 UTF-8 文本")
	}
	src = strings.TrimPrefix(src, "\uFEFF")
	lines := strings.SplitAfter(src, "\n")
	hs, he := -1, -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if hs < 0 {
			if strings.HasPrefix(t, headerStart) {
				hs = i
			}
			continue
		}
		if strings.HasPrefix(t, headerEnd) {
			he = i
			break
		}
	}
	if hs < 0 || he < 0 {
		return nil, perr("缺少 " + headerStart + " … " + headerEnd + " 注释头")
	}
	h, err := parseHeaderKeys(lines[hs+1 : he])
	if err != nil {
		return nil, err
	}

	// the source blocks, as pairs of line numbers (the opening and closing marker lines)
	type span struct{ start, end int }
	var spans []span
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, sourceStart):
			j := i + 1
			for ; j < len(lines); j++ {
				tt := strings.TrimSpace(lines[j])
				if strings.HasPrefix(tt, sourceEnd) {
					break
				}
				if strings.HasPrefix(tt, sourceStart) {
					return nil, perr("第 %d 行的音源段没有用 %s 结束", i+1, sourceEnd)
				}
			}
			if j >= len(lines) {
				return nil, perr("第 %d 行的音源段没有用 %s 结束", i+1, sourceEnd)
			}
			spans = append(spans, span{i, j})
			i = j
		case strings.HasPrefix(t, sourceEnd):
			return nil, perr("第 %d 行多了一个 %s", i+1, sourceEnd)
		}
	}

	if h.API == APIVersion {
		if len(spans) > 0 {
			return nil, perr("带音源段（%s）的插件要写 @api %d", sourceStart, APIVersionPack)
		}
		return &File{Header: h, Sources: []Source{{ID: h.ID, Name: h.Name, Hosts: h.Hosts}}, Texts: []string{src}}, nil
	}
	if len(spans) == 0 {
		return nil, perr("@api %d 的插件至少要有一个音源段（%s … %s）；只有一个音源就写 @api %d",
			APIVersionPack, sourceStart, sourceEnd, APIVersion)
	}
	if len(spans) > MaxSources {
		return nil, perr("一个插件最多 %d 个音源", MaxSources)
	}
	if len(h.Hosts) > 0 {
		return nil, perr("@api %d 的插件头不写 @hosts：网站写在各音源头的 @hosts 上", APIVersionPack)
	}

	f := &File{Header: h}
	seen := map[string]bool{}
	for i, sp := range spans {
		s, err := parseSourceKeys(lines[sp.start+1 : sp.end])
		if err != nil {
			return nil, err
		}
		if seen[s.ID] {
			return nil, perr("音源 @id %q 写了不止一次", s.ID)
		}
		seen[s.ID] = true
		bodyEnd := len(lines)
		if i+1 < len(spans) {
			bodyEnd = spans[i+1].start
		}
		f.Sources = append(f.Sources, *s)
		f.Texts = append(f.Texts, unitText(lines, spans[0].start, sp.end, bodyEnd))
	}
	return f, nil
}

// unitText is what one source compiles: the shared lead-in (lines before the first source block) and
// this source's body (after its closing marker, up to the next block), the other lines blanked so an
// error reports the line number it has in the file.
func unitText(lines []string, leadIn, markerEnd, bodyEnd int) string {
	var b strings.Builder
	for i, ln := range lines {
		switch {
		case i < leadIn, i > markerEnd && i < bodyEnd:
			b.WriteString(ln)
		case strings.HasSuffix(ln, "\n"):
			b.WriteString("\n")
		}
	}
	return b.String()
}

// parseSourceKeys reads the @key lines of one ==OpenToneSource== block.
func parseSourceKeys(lines []string) (*Source, error) {
	s := &Source{Hosts: []string{}}
	seen := map[string]bool{}
	for _, line := range lines {
		m := headerKey.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		key, val := m[1], m[2]
		if seen[key] {
			return nil, perr("音源头里 @%s 写了不止一次", key)
		}
		seen[key] = true
		switch key {
		case "id":
			s.ID = val
		case "name":
			s.Name = val
		case "description":
			s.Description = val
		case "hosts":
			for _, part := range strings.Split(val, ",") {
				if p := strings.ToLower(strings.TrimSpace(part)); p != "" {
					s.Hosts = append(s.Hosts, p)
				}
			}
		default:
			// unknown keys are ignored, as in the plugin header
		}
	}
	return s, s.validate()
}

func (s *Source) validate() error {
	if s.ID == "" {
		return perr("音源缺必填的 @id")
	}
	if s.Name == "" {
		return perr("音源 %s 缺必填的 @name", s.ID)
	}
	if !idRe.MatchString(s.ID) {
		return perr("音源 @id %q 不合格：只能用小写字母开头，2～32 位小写字母、数字、- 或 _", s.ID)
	}
	if ReservedIDs[s.ID] {
		return perr("音源 @id %q 是保留名", s.ID)
	}
	if utf8.RuneCountInString(s.Name) > 32 {
		return perr("音源 %s 的 @name 超过 32 个字", s.ID)
	}
	if utf8.RuneCountInString(s.Description) > 200 {
		return perr("音源 %s 的 @description 超过 200 字", s.ID)
	}
	if len(s.Hosts) > 32 {
		return perr("音源 %s 的 @hosts 最多 32 项", s.ID)
	}
	for _, host := range s.Hosts {
		if err := checkHostPattern(host); err != nil {
			return perr("音源 %s：%s", s.ID, err.(*ParseError).Msg)
		}
	}
	return nil
}
