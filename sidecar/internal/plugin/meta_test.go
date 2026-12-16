package plugin

import (
	"errors"
	"strings"
	"testing"
)

func TestParseHeaderOK(t *testing.T) {
	h, err := ParseHeader(src(map[string]string{"hosts": "api.example.com, *.CDN.example.com", "homepage": "https://x.example",
		"author": "me", "description": "说明"}, ""))
	if err != nil {
		t.Fatal(err)
	}
	if h.ID != "demo" || h.API != 1 || len(h.Hosts) != 2 || h.Hosts[1] != "*.cdn.example.com" {
		t.Fatalf("%+v", h)
	}
	if !HostAllowed(h.Hosts, "a.b.cdn.example.com") || HostAllowed(h.Hosts, "cdn.example.com") || !HostAllowed(h.Hosts, "API.example.com") ||
		HostAllowed(h.Hosts, "evil-api.example.com") || HostAllowed(h.Hosts, "xcdn.example.com") {
		t.Fatal("host matching")
	}
}

func TestParseHeaderRejects(t *testing.T) {
	cases := map[string]string{
		"no header":   "module.exports = {}",
		"missing id":  src(map[string]string{"id": "-"}, ""),
		"bad id":      src(map[string]string{"id": "Demo"}, ""),
		"short id":    src(map[string]string{"id": "d"}, ""),
		"reserved":    src(map[string]string{"id": "local"}, ""),
		"bad version": src(map[string]string{"version": "1.0"}, ""),
		"api 2":       src(map[string]string{"api": "2"}, ""),
		"api text":    src(map[string]string{"api": "one"}, ""),
		"star host":   src(map[string]string{"hosts": "*"}, ""),
		"ip host":     src(map[string]string{"hosts": "1.2.3.4"}, ""),
		"ipv6 host":   src(map[string]string{"hosts": "[::1]"}, ""),
		"localhost":   src(map[string]string{"hosts": "localhost"}, ""),
		"mdns":        src(map[string]string{"hosts": "printer.local"}, ""),
		"mid star":    src(map[string]string{"hosts": "a.*.example.com"}, ""),
		"http home":   src(map[string]string{"homepage": "http://x.example"}, ""),
		"too big":     src(nil, strings.Repeat("x", MaxSourceBytes)),
		"long name":   src(map[string]string{"name": strings.Repeat("名", 33)}, ""),
		"dup key":     src(nil, "") + "", // replaced below
	}
	cases["dup key"] = strings.Replace(src(nil, ""), "// ==/OpenTonePlugin==", "// @id other\n// ==/OpenTonePlugin==", 1)
	for name, s := range cases {
		_, err := ParseHeader(s)
		if err == nil {
			t.Errorf("%s: want error", name)
			continue
		}
		if _, ok := err.(*ParseError); !ok {
			t.Errorf("%s: want *ParseError, got %T", name, err)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.0.0", "1.0.0", 0}, {"1.0.1", "1.0.0", 1}, {"1.2.0", "1.10.0", -1}, {"2.0.0-beta", "2.0.0", -1}, {"2.0.0", "2.0.0-rc.1", 1}, {"0.9.9", "1.0.0", -1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d want %d", c.a, c.b, got, c.want)
		}
	}
}

// @updateURL / @downloadURL: the user-script keys of the same name, kept for later updates. Both are
// optional and must be https when present.
func TestParseHeaderUpdateAndDownloadURL(t *testing.T) {
	h, err := ParseHeader(src(map[string]string{"updateURL": "https://example.com/demo.meta.json",
		"downloadURL": "https://example.com/demo.js"}, ""))
	if err != nil {
		t.Fatal(err)
	}
	if h.UpdateURL != "https://example.com/demo.meta.json" || h.DownloadURL != "https://example.com/demo.js" {
		t.Fatalf("%+v", h)
	}
	h, err = ParseHeader(src(nil, ""))
	if err != nil || h.UpdateURL != "" || h.DownloadURL != "" {
		t.Fatalf("both are optional: %+v %v", h, err)
	}
	for _, c := range []struct{ key, val string }{
		{"updateURL", "http://example.com/demo.meta.json"},
		{"updateURL", "ftp://example.com/demo.meta.json"},
		{"downloadURL", "http://example.com/demo.js"},
		{"downloadURL", "not a url"},
	} {
		_, err := ParseHeader(src(map[string]string{c.key: c.val}, ""))
		var pe *ParseError
		if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "@"+c.key) {
			t.Errorf("%s=%q: %v", c.key, c.val, err)
		}
	}
}

// A URL with a user name in it (https://user:secret@…) is refused: it would be stored and shown.
func TestParseHeaderRefusesCredentialsInURLs(t *testing.T) {
	_, err := ParseHeader(src(map[string]string{"updateURL": "https://user:secret@example.com/a.js"}, ""))
	var pe *ParseError
	if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "@updateURL") {
		t.Fatalf("got %v", err)
	}
}

// Two plugins one after the other in one file (a merged file the user imports): ParseHeader reads the
// first one, whose header ends at its own closing line, not at the first closing line of the file.
func TestParseHeaderOfMergedFile(t *testing.T) {
	second := src(map[string]string{"id": "bbb", "name": "后一个"}, "")
	h, err := ParseHeader(src(map[string]string{"id": "aaa", "name": "前一个"}, "") + second)
	if err != nil {
		t.Fatal(err)
	}
	if h.ID != "aaa" {
		t.Fatalf("%+v", h)
	}
}
