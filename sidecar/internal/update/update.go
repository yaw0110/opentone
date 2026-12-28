// Package update asks GitHub for the newest OpenTone release and says whether it is newer than
// this build. It only reads: nothing is downloaded or installed here — the user picks the
// package from the link it returns (docs/wiki/platform/update-check.md).
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultURL is the GitHub API for the public repository's latest (non-draft, non-prerelease) release.
const DefaultURL = "https://api.github.com/repos/yaw0110/opentone/releases/latest"

// maxNotes caps the release notes kept and shown (runes).
const maxNotes = 4000

// Release is the newest published release as the app shows it.
type Release struct {
	Version     string `json:"version"` // "1.3.6", no leading v
	Tag         string `json:"tag"`
	Name        string `json:"name,omitempty"`
	Notes       string `json:"notes,omitempty"` // markdown, shown as plain text
	URL         string `json:"url"`             // the release page
	PublishedAt string `json:"publishedAt,omitempty"`
	// Asset is the package for this platform, nil when the release has none (then only URL).
	Asset *Asset `json:"asset,omitempty"`
}

// Asset is one downloadable file of a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

type ghRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// Fetch reads the latest release from apiURL and picks the package for goos/goarch.
func Fetch(ctx context.Context, client *http.Client, apiURL, goos, goarch string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "OpenTone-update-check")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var gh ghRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&gh); err != nil {
		return nil, fmt.Errorf("bad response: %w", err)
	}
	if gh.Draft || gh.Prerelease {
		return nil, errors.New("latest release is a draft or prerelease")
	}
	v := strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	if _, ok := parse(v); !ok {
		return nil, fmt.Errorf("unrecognised tag %q", gh.TagName)
	}
	page := gh.HTMLURL
	if !githubLink(page) {
		page = ""
	}
	rel := &Release{
		Version:     v,
		Tag:         gh.TagName,
		Name:        strings.TrimSpace(gh.Name),
		Notes:       clip(strings.TrimSpace(gh.Body), maxNotes),
		URL:         page,
		PublishedAt: gh.PublishedAt,
	}
	var assets []Asset
	for _, a := range gh.Assets {
		if githubLink(a.URL) {
			assets = append(assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size})
		}
	}
	rel.Asset = PickAsset(assets, goos, goarch)
	if rel.URL == "" && rel.Asset == nil {
		return nil, errors.New("release has no usable link")
	}
	return rel, nil
}

// PickAsset is this platform's package: the APK on Android, the dmg (else the app zip) on an Apple
// silicon Mac. Other platforms have no build yet and get nil (the release page only).
func PickAsset(assets []Asset, goos, goarch string) *Asset {
	pick := func(suffix, arch string) *Asset {
		for i := range assets {
			n := strings.ToLower(assets[i].Name)
			if strings.HasSuffix(n, suffix) && strings.Contains(n, arch) {
				a := assets[i]
				return &a
			}
		}
		return nil
	}
	switch {
	case goos == "android" && goarch == "arm64":
		return pick(".apk", "arm64")
	case goos == "darwin" && goarch == "arm64":
		if a := pick(".dmg", "aarch64"); a != nil {
			return a
		}
		return pick(".app.zip", "aarch64")
	}
	return nil
}

// Newer reports whether version a is newer than b. Unparsable versions are never newer.
func Newer(a, b string) bool {
	pa, ok1 := parse(a)
	pb, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// parse reads "1.3.5" (leading v and a "-pre" or "+build" suffix ignored) as three numbers.
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// githubLink: the app opens these links in the browser, so only GitHub's own https pages pass.
func githubLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "github.com" && u.User == nil
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// Interval is the gap between automatic checks that worked: once a week.
const Interval = 7 * 24 * time.Hour

// Due reports whether an automatic check should go out now: never checked, the last good check
// is a week old, or the last attempt failed more than an hour ago.
func Due(now, lastAttempt time.Time, never, lastFailed bool) bool {
	if never {
		return true
	}
	gap := now.Sub(lastAttempt)
	if gap < 0 {
		return true // clock moved back
	}
	if lastFailed {
		return gap >= time.Hour
	}
	return gap >= Interval
}
