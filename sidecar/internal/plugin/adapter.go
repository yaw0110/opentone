package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/model"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

// Breaker (PLUGIN-SPEC §5): this many search failures in a row pause search for BreakerPause.
var (
	BreakerFailures = 5
	BreakerPause    = 60 * time.Second
)

const (
	maxSongs      = 100
	maxListItems  = 200
	maxExtraBytes = 2048
	maxLyrics     = 1 << 20
)

// reservedExtra are Song.extra keys the host owns (util.Song play flags and the preview marker).
var reservedExtra = map[string]bool{"playable": true, "vip": true, "preview": true, "preview_only": true}

// Provider adapts a Plugin to provider.Provider.
type Provider struct {
	p *Plugin

	mu          sync.Mutex
	failures    int
	pausedUntil time.Time
	now         func() time.Time
}

var (
	_ provider.Provider       = (*Provider)(nil)
	_ provider.PluginProvider = (*Provider)(nil)
	_ provider.StreamPolicer  = (*Provider)(nil)
)

// NewProvider wraps p.
func NewProvider(p *Plugin) *Provider { return &Provider{p: p, now: time.Now} }

// Plugin returns the wrapped plugin.
func (a *Provider) Plugin() *Plugin { return a.p }

func (a *Provider) ID() string            { return a.p.ID }
func (a *Provider) Name() string          { return a.p.Name }
func (a *Provider) PluginVersion() string { return a.p.Version }
func (a *Provider) PluginID() string      { return a.p.PluginID }
func (a *Provider) PluginOrigin() string  { return a.p.Origin }

// Caps follow the exported functions (PLUGIN-SPEC §2).
func (a *Provider) Caps() provider.Caps { return CapsOf(a.p.Exports) }

// CapsOf maps exported function names to provider capabilities.
func CapsOf(ex map[string]bool) provider.Caps {
	return provider.Caps{
		Search:           ex["search"],
		Toplist:          ex["toplists"] && ex["toplistSongs"],
		Lyrics:           ex["lyrics"],
		URL:              ex["url"],
		Download:         ex["url"],
		Playlist:         ex["playlistSongs"],
		PlaylistSearch:   ex["searchPlaylists"] && ex["playlistSongs"],
		PlaylistCategory: ex["playlistCategories"] && ex["categoryPlaylists"],
		Album:            ex["searchAlbums"] && ex["albumSongs"],
	}
}

func (a *Provider) ProxyHeaders() map[string]string {
	out := map[string]string{}
	for k, v := range a.p.Stream.Headers {
		out[k] = v
	}
	if _, ok := out["User-Agent"]; !ok {
		out["User-Agent"] = "Mozilla/5.0"
	}
	return out
}

func (a *Provider) StreamPolicy() provider.StreamPolicy {
	return provider.StreamPolicy{CacheFirst: a.p.Stream.CacheFirst, DefaultExt: a.p.Stream.Ext}
}

func (a *Provider) fail(err error) error {
	if e, ok := err.(*Error); ok && a.p.env.Log != nil {
		a.p.env.Log(a.p.ID, "warn", e.Log())
	}
	return err
}

// ---- search with breaker ----

func (a *Provider) Search(ctx context.Context, keyword string, page, pageSize int) ([]model.Song, bool, error) {
	a.mu.Lock()
	if a.now().Before(a.pausedUntil) {
		until := a.pausedUntil
		a.mu.Unlock()
		return nil, false, newErr(a.p.ID, CodePaused, "search paused until %s", until.Format(time.TimeOnly))
	}
	a.mu.Unlock()
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 30
	}
	songs, more, err := a.search(ctx, keyword, page, pageSize)
	a.record(err)
	if err != nil {
		return nil, false, a.fail(err)
	}
	return songs, more, nil
}

func (a *Provider) record(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	code := CodeOf(err)
	switch {
	case err == nil, code == CodeNotFound, code == CodeCanceled:
		a.failures = 0
	default:
		a.failures++
		if a.failures >= BreakerFailures {
			a.failures = 0
			a.pausedUntil = a.now().Add(BreakerPause)
		}
	}
}

// ResetBreaker clears the pause (重新加载).
func (a *Provider) ResetBreaker() {
	a.mu.Lock()
	a.failures, a.pausedUntil = 0, time.Time{}
	a.mu.Unlock()
}

func (a *Provider) search(ctx context.Context, keyword string, page, pageSize int) ([]model.Song, bool, error) {
	raw, err := a.p.call(ctx, "search", SearchTimeout, keyword, page, pageSize)
	if err != nil {
		return nil, false, err
	}
	var res struct {
		Songs   []jsSong `json:"songs"`
		HasMore bool     `json:"hasMore"`
	}
	if len(raw) > 0 && raw[0] == '[' {
		if err := json.Unmarshal(raw, &res.Songs); err != nil {
			return nil, false, a.bad("search: %v", err)
		}
	} else if err := json.Unmarshal(raw, &res); err != nil {
		return nil, false, a.bad("search: want {songs, hasMore}: %v", err)
	}
	songs, err := a.songs(res.Songs)
	return songs, res.HasMore, err
}

func (a *Provider) bad(format string, args ...any) error {
	return newErr(a.p.ID, CodeBadResult, format, args...)
}

func bg(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d+time.Second)
}

// ---- song conversion ----

// flex accepts a JSON string or number (ids are often numeric).
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*f = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flex(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("want string or number, got %s", truncate(string(b), 40))
	}
	*f = flex(n.String())
	return nil
}

type jsSong struct {
	ID       flex            `json:"id"`
	Name     flex            `json:"name"`
	Artist   flex            `json:"artist"`
	Album    flex            `json:"album"`
	AlbumID  flex            `json:"albumId"`
	Duration float64         `json:"duration"`
	Cover    string          `json:"cover"`
	Link     string          `json:"link"`
	Ext      string          `json:"ext"`
	Playable *bool           `json:"playable"`
	VIP      bool            `json:"vip"`
	Preview  bool            `json:"preview"`
	Extra    map[string]flex `json:"extra"`
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func httpURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 2048 {
		return ""
	}
	return s
}

// fetchAllowed: a URL the host will fetch for this plugin (audio, cover, a redirect of either) must
// be http(s) on an allowed port and inside @hosts, so the install confirmation's site list is the
// whole truth. Tests and e2e (--plugin-allow-loopback) may also use loopback literals.
func (p *Plugin) fetchAllowed(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("只允许 http / https：%s", u.Scheme)
	}
	if netguard.AllowLoopback() {
		if a, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && a.IsLoopback() {
			return nil
		}
	}
	return p.checkURL(u)
}

func (a *Provider) coverURL(s string) string {
	if httpURL(s) == "" {
		return ""
	}
	u, _ := url.Parse(s)
	if a.p.fetchAllowed(u) != nil {
		return ""
	}
	return s
}

// FetchClient is the client for this plugin's audio and covers: guarded (no loopback / LAN) and every
// redirect checked against @hosts. provider.FetchClient picks it up.
func (a *Provider) FetchClient() *http.Client {
	base := netguard.Client(0)
	return &http.Client{
		Transport: base.Transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("跳转太多次")
			}
			return a.p.fetchAllowed(req.URL)
		},
	}
}

func (a *Provider) songs(in []jsSong) ([]model.Song, error) {
	if len(in) > maxSongs {
		in = in[:maxSongs]
	}
	out := make([]model.Song, 0, len(in))
	for i, s := range in {
		m, err := a.toSong(s)
		if err != nil {
			return nil, a.bad("song #%d: %v", i, err)
		}
		out = append(out, m)
	}
	return out, nil
}

func (a *Provider) toSong(s jsSong) (model.Song, error) {
	id := strings.TrimSpace(string(s.ID))
	if id == "" || len(id) > 128 {
		return model.Song{}, fmt.Errorf("id 必填且不超过 128 字节")
	}
	name := strings.TrimSpace(string(s.Name))
	if name == "" {
		return model.Song{}, fmt.Errorf("name 必填")
	}
	m := model.Song{
		ID: id, Name: truncate(name, 256), Artist: truncate(string(s.Artist), 256),
		Album: truncate(string(s.Album), 256), AlbumID: truncate(string(s.AlbumID), 128),
		Source: a.p.ID, Cover: a.coverURL(s.Cover), Link: httpURL(s.Link),
	}
	if s.Duration > 0 && s.Duration < 1e6 {
		m.Duration = int(s.Duration + 0.5)
	}
	if extRe.MatchString(strings.ToLower(s.Ext)) {
		m.Ext = strings.ToLower(s.Ext)
	}
	extra := map[string]string{}
	size := 0
	for k, v := range s.Extra {
		if reservedExtra[k] {
			continue
		}
		size += len(k) + len(v)
		extra[k] = string(v)
	}
	if size > maxExtraBytes {
		return model.Song{}, fmt.Errorf("extra 合计超过 2 KB")
	}
	if s.Playable != nil {
		extra["playable"] = strconv.FormatBool(*s.Playable)
	}
	if s.VIP {
		extra["vip"] = "true"
		m.IsVIP = true
	}
	if s.Preview {
		extra["preview"] = "true"
	}
	if len(extra) > 0 {
		m.Extra = extra
	}
	return m, nil
}

// songArg is the song a plugin receives in url() / lyrics(): its own fields and extra, minus host keys.
func songArg(s *model.Song) map[string]any {
	extra := map[string]string{}
	for k, v := range s.Extra {
		if !reservedExtra[k] {
			extra[k] = v
		}
	}
	return map[string]any{
		"id": s.ID, "name": s.Name, "artist": s.Artist, "album": s.Album, "albumId": s.AlbumID,
		"duration": s.Duration, "cover": s.Cover, "link": s.Link, "ext": s.Ext, "extra": extra,
	}
}

// ---- url / lyrics / download ----

func (a *Provider) URL(song *model.Song) (*provider.URLResult, error) {
	return a.URLWithQuality(song, "")
}

func (a *Provider) URLWithQuality(song *model.Song, quality string) (*provider.URLResult, error) {
	if song == nil {
		return nil, newErr(a.p.ID, CodeNotFound, "nil song")
	}
	ctx, cancel := bg(URLTimeout)
	defer cancel()
	raw, err := a.p.call(ctx, "url", URLTimeout, songArg(song), quality)
	if err != nil {
		return nil, a.fail(err)
	}
	var r struct {
		URL     string            `json:"url"`
		Ext     string            `json:"ext"`
		Preview bool              `json:"preview"`
		Headers map[string]string `json:"headers"`
	}
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &r.URL); err != nil {
			return nil, a.fail(a.bad("url: %v", err))
		}
	} else if err := json.Unmarshal(raw, &r); err != nil {
		return nil, a.fail(a.bad("url: want {url, ext?, preview?, headers?}: %v", err))
	}
	if r.URL == "" {
		return nil, a.fail(newErr(a.p.ID, CodeNotFound, "url() returned no url"))
	}
	if httpURL(r.URL) == "" {
		return nil, a.fail(a.bad("url %q is not http(s)", truncate(r.URL, 80)))
	}
	if u, _ := url.Parse(r.URL); a.p.fetchAllowed(u) != nil {
		return nil, a.fail(a.bad("url host %s is not in @hosts (or its port is not allowed)", u.Host))
	}
	if err := validateHeaders(r.Headers); err != nil {
		return nil, a.fail(a.bad("url headers: %v", err))
	}
	ext := strings.ToLower(r.Ext)
	if !extRe.MatchString(ext) {
		ext = ""
	}
	return &provider.URLResult{URL: r.URL, Ext: ext, Preview: r.Preview, Headers: r.Headers}, nil
}

func (a *Provider) Lyrics(song *model.Song) (string, error) {
	if song == nil {
		return "", newErr(a.p.ID, CodeNotFound, "nil song")
	}
	ctx, cancel := bg(LyricsTimeout)
	defer cancel()
	raw, err := a.p.call(ctx, "lyrics", LyricsTimeout, songArg(song))
	if err != nil {
		return "", a.fail(err)
	}
	var s string
	if len(raw) > 0 && raw[0] == '{' {
		var o struct {
			LRC string `json:"lrc"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return "", a.fail(a.bad("lyrics: %v", err))
		}
		s = o.LRC
	} else if string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", a.fail(a.bad("lyrics: want a string: %v", err))
		}
	}
	if len(s) > maxLyrics {
		return "", a.fail(a.bad("lyrics larger than 1 MB"))
	}
	return s, nil
}

// Download is not native for plugins: the queue fetches URL() with FetchHeaders.
func (a *Provider) Download(*model.Song, string) error {
	return newErr(a.p.ID, CodeUnsupported, "plugins download through url()")
}

// ---- lists ----

type jsList struct {
	ID        flex    `json:"id"`
	Name      flex    `json:"name"`
	Cover     string  `json:"cover"`
	Creator   flex    `json:"creator"`
	Count     float64 `json:"count"`
	Desc      string  `json:"desc"`
	PlayCount float64 `json:"playCount"`
}

func (a *Provider) lists(fn string, args ...any) ([]jsList, error) {
	ctx, cancel := bg(ListTimeout)
	defer cancel()
	raw, err := a.p.call(ctx, fn, ListTimeout, args...)
	if err != nil {
		return nil, a.fail(err)
	}
	var out []jsList
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, a.fail(a.bad("%s: want an array: %v", fn, err))
		}
	}
	if len(out) > maxListItems {
		out = out[:maxListItems]
	}
	for i, l := range out {
		if strings.TrimSpace(string(l.ID)) == "" || strings.TrimSpace(string(l.Name)) == "" {
			return nil, a.fail(a.bad("%s #%d: id and name are required", fn, i))
		}
	}
	return out, nil
}

func (a *Provider) playlists(fn string, args ...any) ([]provider.Playlist, error) {
	if !a.p.Exports[fn] {
		return []provider.Playlist{}, nil
	}
	ls, err := a.lists(fn, args...)
	if err != nil {
		return nil, err
	}
	out := make([]provider.Playlist, len(ls))
	for i, l := range ls {
		out[i] = provider.Playlist{ID: truncate(string(l.ID), 128), Name: truncate(string(l.Name), 256),
			Cover: a.coverURL(l.Cover), Creator: truncate(string(l.Creator), 64), Count: int(l.Count),
			Desc: truncate(l.Desc, 500), Platform: a.p.ID, PlayCount: int64(l.PlayCount)}
	}
	return out, nil
}

func (a *Provider) songList(fn, id string) ([]model.Song, error) {
	if !a.p.Exports[fn] {
		return []model.Song{}, nil
	}
	ctx, cancel := bg(ListTimeout)
	defer cancel()
	raw, err := a.p.call(ctx, fn, ListTimeout, id)
	if err != nil {
		return nil, a.fail(err)
	}
	var in []jsSong
	if len(raw) > 0 && raw[0] == '{' {
		var o struct {
			Songs []jsSong `json:"songs"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, a.fail(a.bad("%s: %v", fn, err))
		}
		in = o.Songs
	} else if string(raw) != "null" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, a.fail(a.bad("%s: want an array of songs: %v", fn, err))
		}
	}
	if len(in) > maxListItems {
		in = in[:maxListItems]
	}
	out := make([]model.Song, 0, len(in))
	for i, s := range in {
		m, err := a.toSong(s)
		if err != nil {
			return nil, a.fail(a.bad("%s song #%d: %v", fn, i, err))
		}
		out = append(out, m)
	}
	return out, nil
}

func (a *Provider) Toplists() ([]model.TopList, error) {
	if !a.p.Exports["toplists"] {
		return []model.TopList{}, nil
	}
	ls, err := a.lists("toplists")
	if err != nil {
		return nil, err
	}
	out := make([]model.TopList, len(ls))
	for i, l := range ls {
		out[i] = model.TopList{ID: truncate(string(l.ID), 128), Name: truncate(string(l.Name), 256),
			Cover: a.coverURL(l.Cover), Description: truncate(l.Desc, 500), TrackCount: int(l.Count),
			PlayCount: int64(l.PlayCount), Source: a.p.ID}
	}
	return out, nil
}

func (a *Provider) ToplistSongs(id string) ([]model.Song, error) {
	return a.songList("toplistSongs", id)
}
func (a *Provider) SearchPlaylists(keyword string) ([]provider.Playlist, error) {
	return a.playlists("searchPlaylists", keyword)
}
func (a *Provider) RecommendPlaylists() ([]provider.Playlist, error) {
	return a.playlists("recommendPlaylists")
}
func (a *Provider) CategoryPlaylists(categoryID string, page int) ([]provider.Playlist, error) {
	return a.playlists("categoryPlaylists", categoryID, page)
}
func (a *Provider) PlaylistSongs(id string) ([]model.Song, error) {
	return a.songList("playlistSongs", id)
}
func (a *Provider) SearchAlbums(keyword string) ([]provider.Playlist, error) {
	return a.playlists("searchAlbums", keyword)
}
func (a *Provider) AlbumSongs(id string) ([]model.Song, error) { return a.songList("albumSongs", id) }

func (a *Provider) PlaylistCategories() ([]model.PlaylistCategory, error) {
	if !a.p.Exports["playlistCategories"] {
		return []model.PlaylistCategory{}, nil
	}
	ctx, cancel := bg(ListTimeout)
	defer cancel()
	raw, err := a.p.call(ctx, "playlistCategories", ListTimeout)
	if err != nil {
		return nil, a.fail(err)
	}
	var in []struct {
		ID    flex   `json:"id"`
		Name  flex   `json:"name"`
		Group string `json:"group"`
		Hot   bool   `json:"hot"`
	}
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, a.fail(a.bad("playlistCategories: %v", err))
		}
	}
	if len(in) > maxListItems {
		in = in[:maxListItems]
	}
	out := make([]model.PlaylistCategory, 0, len(in))
	for _, c := range in {
		if c.ID == "" || c.Name == "" {
			return nil, a.fail(a.bad("playlistCategories: id and name are required"))
		}
		out = append(out, model.PlaylistCategory{ID: truncate(string(c.ID), 128), Name: truncate(string(c.Name), 64),
			Group: truncate(c.Group, 64), Hot: c.Hot, Source: a.p.ID})
	}
	return out, nil
}
