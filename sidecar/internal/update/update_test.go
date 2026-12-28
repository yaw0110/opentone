package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.3.6", "1.3.5", true},
		{"v1.4.0", "1.3.9", true},
		{"1.10.0", "1.9.0", true},
		{"2.0", "1.99.99", true},
		{"1.3.5", "1.3.5", false},
		{"1.3.4", "1.3.5", false},
		{"1.3.6-beta", "1.3.5", true},
		{"garbage", "1.3.5", false},
		{"1.3.6", "dev", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q,%q)=%v", c.a, c.b, got)
		}
	}
}

func TestPickAsset(t *testing.T) {
	all := []Asset{
		{Name: "OpenTone_1.3.6_aarch64.app.zip"}, {Name: "OpenTone_1.3.6_aarch64.dmg"},
		{Name: "OpenTone_1.3.6_arm64.apk"}, {Name: "SHA256SUMS.txt"},
	}
	if a := PickAsset(all, "darwin", "arm64"); a == nil || a.Name != "OpenTone_1.3.6_aarch64.dmg" {
		t.Fatalf("mac: %+v", a)
	}
	if a := PickAsset(all[:1], "darwin", "arm64"); a == nil || a.Name != "OpenTone_1.3.6_aarch64.app.zip" {
		t.Fatalf("mac without dmg: %+v", a)
	}
	if a := PickAsset(all, "android", "arm64"); a == nil || a.Name != "OpenTone_1.3.6_arm64.apk" {
		t.Fatalf("android: %+v", a)
	}
	for _, p := range [][2]string{{"darwin", "amd64"}, {"windows", "amd64"}, {"linux", "amd64"}} {
		if a := PickAsset(all, p[0], p[1]); a != nil {
			t.Fatalf("%v gets no package (none is built): %+v", p, a)
		}
	}
}

func serve(t *testing.T, body string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("GitHub's API wants a User-Agent")
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestFetchKeepsOnlyGitHubLinks(t *testing.T) {
	url := serve(t, `{"tag_name":"v1.4.0","html_url":"https://evil.example/x","body":"`+strings.Repeat("长", 5000)+`",
		"assets":[{"name":"OpenTone_1.4.0_aarch64.dmg","browser_download_url":"http://github.com/a.dmg"},
		{"name":"OpenTone_1.4.0_aarch64.app.zip","browser_download_url":"https://github.com/yaw0110/opentone/releases/download/v1.4.0/OpenTone_1.4.0_aarch64.app.zip"}]}`)
	rel, err := Fetch(context.Background(), http.DefaultClient, url, "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if rel.URL != "" || rel.Asset == nil || !strings.HasSuffix(rel.Asset.Name, ".app.zip") {
		t.Fatalf("links: %+v %+v", rel, rel.Asset)
	}
	if n := len([]rune(rel.Notes)); n != maxNotes+1 {
		t.Fatalf("notes clipped to %d runes", n)
	}
	if rel.Version != "1.4.0" || rel.Tag != "v1.4.0" {
		t.Fatalf("version %+v", rel)
	}
}

func TestFetchRejects(t *testing.T) {
	for name, body := range map[string]string{
		"draft":      `{"tag_name":"v1.4.0","draft":true,"html_url":"https://github.com/yaw0110/opentone/releases/tag/v1.4.0"}`,
		"prerelease": `{"tag_name":"v1.4.0","prerelease":true,"html_url":"https://github.com/yaw0110/opentone/releases/tag/v1.4.0"}`,
		"bad tag":    `{"tag_name":"nightly","html_url":"https://github.com/yaw0110/opentone/releases/tag/nightly"}`,
		"no link":    `{"tag_name":"v1.4.0","html_url":"javascript:alert(1)"}`,
		"not json":   `<html>`,
	} {
		if _, err := Fetch(context.Background(), http.DefaultClient, serve(t, body), "darwin", "arm64"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	if !Due(now, time.Time{}, true, false) {
		t.Fatal("never checked")
	}
	if Due(now, now.Add(-6*24*time.Hour), false, false) || !Due(now, now.Add(-7*24*time.Hour), false, false) {
		t.Fatal("a week between good checks")
	}
	if Due(now, now.Add(-59*time.Minute), false, true) || !Due(now, now.Add(-time.Hour), false, true) {
		t.Fatal("an hour after a failure")
	}
	if !Due(now, now.Add(time.Hour), false, false) {
		t.Fatal("clock moved back")
	}
}
