// Package plugin runs 音源插件: one JS file per source, loaded into a goja sandbox and
// exposed to the rest of the sidecar as a provider.Provider. The rules are in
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

// APIVersion is the only @api this build understands.
const APIVersion = 1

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
	h := &Header{Hosts: []string{}}
	seen := map[string]bool{}
	for _, line := range strings.Split(src[start:closeAt], "\n") {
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
		return perr("@api %d 不受支持（这个版本的 OpenTone 只认 @api %d）", h.API, APIVersion)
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

func seenAPI(n int) bool { return n == APIVersion }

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
