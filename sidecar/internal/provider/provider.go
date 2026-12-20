package provider

import (
	"context"
	"sort"
	"sync"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// OriginBuiltin is the origin of a plugin that ships with the build (jamendo-cc). The plugin
// manager records where a plugin came from; the default priority reads it to put these last.
const OriginBuiltin = "builtin"

// Caps describes what a platform supports.
type Caps struct {
	Search           bool `json:"search"`
	Toplist          bool `json:"toplist"`
	Lyrics           bool `json:"lyrics"`
	URL              bool `json:"url"`
	Download         bool `json:"download"`
	Playlist         bool `json:"playlist"`
	PlaylistSearch   bool `json:"playlistSearch"`
	PlaylistCategory bool `json:"playlistCategory"`
	Album            bool `json:"album"`
}

// Info is the public platform descriptor. Plugin, Version and PluginID are set only for 音源插件.
// DefaultEnabled: a source counts as enabled until the user unticks it (plugins are on once installed).
type Info struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Caps           Caps   `json:"caps"`
	DefaultEnabled bool   `json:"defaultEnabled"`
	Plugin         bool   `json:"plugin,omitempty"`
	Version        string `json:"version,omitempty"`
	// PluginID is the id of the installed plugin that provides this source (the unit installed,
	// upgraded and uninstalled); a source id is what songs and playlists refer to.
	PluginID string `json:"pluginId,omitempty"`
	// Origin is how a plugin came in (file, url, text, feed, builtin); empty for the local library.
	Origin string `json:"origin,omitempty"`
}

// URLResult is a playable URL plus best-effort preview flag. Headers (plugins only) are sent
// with the audio request on top of ProxyHeaders, see FetchHeaders.
type URLResult struct {
	URL     string
	Preview bool
	Ext     string
	Headers map[string]string
}

// PluginProvider is implemented by 音源插件 (internal/plugin). Their songs are fetched with
// the guarded client (internal/netguard): a plugin's URL must not reach this machine or the LAN.
type PluginProvider interface {
	Provider
	PluginVersion() string
	// PluginID is the plugin (the file) this source came from.
	PluginID() string
	// PluginOrigin is how the plugin came in (OriginBuiltin, file, url, text, feed).
	PluginOrigin() string
}

// IsPlugin reports whether p is a 音源插件.
func IsPlugin(p Provider) bool {
	_, ok := p.(PluginProvider)
	return ok
}

// CodedError is an error that carries a stable code (音源插件 errors: not_found, vip_required,
// rate_limited, network, unsupported, plugin_*). Download and tool error mapping read it first.
type CodedError interface {
	error
	ErrorCode() string
}

// StreamPolicer is how a provider declares its StreamPolicy (音源插件: the `stream` export).
type StreamPolicer interface {
	StreamPolicy() StreamPolicy
}

// FetchHeaders are the request headers for fetching ur's audio: ProxyHeaders, then ur.Headers on top.
func FetchHeaders(p Provider, ur *URLResult) map[string]string {
	base := p.ProxyHeaders()
	if ur == nil || len(ur.Headers) == 0 {
		return base
	}
	out := make(map[string]string, len(base)+len(ur.Headers))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range ur.Headers {
		out[k] = v
	}
	return out
}

// Playlist is the unified playlist/album JSON for the API.
type Playlist struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Cover     string `json:"cover,omitempty"`
	Creator   string `json:"creator,omitempty"`
	Count     int    `json:"count,omitempty"`
	Desc      string `json:"desc,omitempty"`
	Platform  string `json:"platform"`
	PlayCount int64  `json:"playCount,omitempty"`
}

// Provider abstracts a music platform for the sidecar.
type Provider interface {
	ID() string
	Name() string
	Caps() Caps
	// Search returns one page of songs. page is 1-based; pageSize default 30 max 50.
	Search(ctx context.Context, keyword string, page, pageSize int) ([]model.Song, bool, error)
	Toplists() ([]model.TopList, error)
	ToplistSongs(id string) ([]model.Song, error)
	Lyrics(song *model.Song) (string, error)
	URL(song *model.Song) (*URLResult, error)
	URLWithQuality(song *model.Song, quality string) (*URLResult, error)
	Download(song *model.Song, path string) error
	ProxyHeaders() map[string]string

	SearchPlaylists(keyword string) ([]Playlist, error)
	RecommendPlaylists() ([]Playlist, error)
	PlaylistCategories() ([]model.PlaylistCategory, error)
	CategoryPlaylists(categoryID string, page int) ([]Playlist, error)
	PlaylistSongs(id string) ([]model.Song, error)
	SearchAlbums(keyword string) ([]Playlist, error)
	AlbumSongs(id string) ([]model.Song, error)
}

// Registry holds providers keyed by id. Safe for concurrent use.
type Registry struct {
	mu    sync.RWMutex
	order []string
	byID  map[string]Provider
}

func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{byID: make(map[string]Provider, len(providers))}
	for _, p := range providers {
		if p == nil {
			continue
		}
		id := p.ID()
		r.byID[id] = p
		r.order = append(r.order, id)
	}
	return r
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byID[id]
	return p, ok
}

func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id])
	}
	return out
}

// Infos lists every provider in default priority order: the local library first, then the plugin
// sources as registered (the order they were written in), then the plugins that ship with the build
// (origin builtin) last. A saved config.platformOrder still wins for the ids it names; this is only
// the order of what it leaves out (sidecar/internal/api/substitute.go:platformOrder).
func (r *Registry) Infos() []Info {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Info, 0, len(r.order))
	for _, id := range r.order {
		p := r.byID[id]
		info := Info{
			ID: p.ID(), Name: p.Name(), Caps: p.Caps(),
			DefaultEnabled: true,
		}
		if pp, ok := p.(PluginProvider); ok {
			info.Plugin, info.Version, info.PluginID = true, pp.PluginVersion(), pp.PluginID()
			info.Origin = pp.PluginOrigin()
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool { return defaultTier(out[i]) < defaultTier(out[j]) })
	return out
}

// defaultTier is the default priority group: 0 the local library (the only provider that is not a
// plugin), 2 the plugins that ship with the build, 1 every other source.
func defaultTier(info Info) int {
	switch {
	case info.Plugin && info.Origin == OriginBuiltin:
		return 2
	case !info.Plugin:
		return 0
	default:
		return 1
	}
}

// Remove drops id from the registry (a 音源插件 that was disabled or uninstalled). Calls already
// holding the provider finish normally.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[id]; !ok {
		return
	}
	delete(r.byID, id)
	for i, o := range r.order {
		if o == id {
			r.order = append(r.order[:i:i], r.order[i+1:]...)
			break
		}
	}
}

// IDs is the set of registered ids.
func (r *Registry) IDs() map[string]bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]bool, len(r.byID))
	for id := range r.byID {
		out[id] = true
	}
	return out
}

func (r *Registry) Replace(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.ID()
	if _, ok := r.byID[id]; !ok {
		r.order = append(r.order, id)
	}
	r.byID[id] = p
}

// LocalFiler is a provider whose songs are files on this machine (the 本地音乐 library):
// /api/stream serves the file directly instead of fetching a URL.
type LocalFiler interface {
	LocalPath(song *model.Song) (path, ext string, err error)
}
