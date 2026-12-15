package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func isUnsupported(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unsupported")
}

// catalog builds the handler shared by every browse route (toplists, playlists, albums):
// resolve ?platform=, answer an empty list when the platform lacks the capability or reports
// "unsupported", require the listed query params, and cache successful answers for 5 minutes.
func catalog[T any](s *Server, name string, has func(provider.Caps) bool, params []string,
	fetch func(p provider.Provider, arg map[string]string) ([]T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		platform := strings.TrimSpace(q.Get("platform"))
		if platform == "" {
			http.Error(w, "missing platform", 400)
			return
		}
		p, ok := s.providers.Get(platform)
		if !ok {
			http.Error(w, "unknown platform", 400)
			return
		}
		if !has(p.Caps()) {
			writeJSON(w, 200, []T{})
			return
		}
		arg := map[string]string{"page": strconv.Itoa(max(atoi(q.Get("page")), 1))}
		key := name + ":" + platform + ":" + arg["page"]
		for _, name := range params {
			v := strings.TrimSpace(q.Get(name))
			if v == "" {
				http.Error(w, "missing "+name, 400)
				return
			}
			arg[name] = v
			key += ":" + v
		}
		list, err := catalogCached(s, key, func() ([]T, error) { return fetch(p, arg) })
		switch {
		case isUnsupported(err):
			writeJSON(w, 200, []T{})
		case err != nil:
			http.Error(w, err.Error(), 502)
		default:
			writeJSON(w, 200, list)
		}
	}
}

// catalogCached is the shared 5-minute cache for toplist / playlist / album fetches.
// Unsupported and other errors are not cached. A nil list is stored as an empty slice.
func catalogCached[T any](s *Server, key string, fetch func() ([]T, error)) ([]T, error) {
	if v, ok := s.toplistCache.Get(key); ok {
		if list, ok := v.([]T); ok {
			return list, nil
		}
	}
	list, err := fetch()
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []T{}
	}
	s.toplistCache.Set(key, list)
	return list, nil
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// songsOf tags songs with their platform and play flags for the API.
func songsOf(p provider.Provider, songs []model.Song, err error) ([]util.Song, error) {
	if err != nil {
		return nil, err
	}
	return util.EnsurePlatform(songs, p.ID()), nil
}

func (s *Server) catalogRoutes(mux *http.ServeMux) {
	type args = map[string]string
	toplist := func(c provider.Caps) bool { return c.Toplist }
	playlist := func(c provider.Caps) bool { return c.Playlist }
	plSearch := func(c provider.Caps) bool { return c.PlaylistSearch }
	plCategory := func(c provider.Caps) bool { return c.PlaylistCategory }
	album := func(c provider.Caps) bool { return c.Album }
	id, kw := []string{"id"}, []string{"q"}

	route := func(path string, h http.HandlerFunc) { mux.HandleFunc(path, s.auth(h)) }
	route("/api/toplists", catalog(s, "lists", toplist, nil,
		func(p provider.Provider, _ args) ([]model.TopList, error) { return p.Toplists() }))
	route("/api/toplists/songs", catalog(s, "songs", toplist, id,
		func(p provider.Provider, a args) ([]util.Song, error) {
			l, err := p.ToplistSongs(a["id"])
			return songsOf(p, l, err)
		}))
	route("/api/playlists/search", catalog(s, "plsearch", plSearch, kw,
		func(p provider.Provider, a args) ([]provider.Playlist, error) { return p.SearchPlaylists(a["q"]) }))
	route("/api/playlists/recommend", catalog(s, "plrec", playlist, nil,
		func(p provider.Provider, _ args) ([]provider.Playlist, error) { return p.RecommendPlaylists() }))
	route("/api/playlists/categories", catalog(s, "plcat", plCategory, nil,
		func(p provider.Provider, _ args) ([]model.PlaylistCategory, error) { return p.PlaylistCategories() }))
	route("/api/playlists/category", catalog(s, "plcatitems", plCategory, id,
		func(p provider.Provider, a args) ([]provider.Playlist, error) {
			return p.CategoryPlaylists(a["id"], atoi(a["page"]))
		}))
	route("/api/playlists/songs", catalog(s, "plsongs", playlist, id,
		func(p provider.Provider, a args) ([]util.Song, error) {
			l, err := p.PlaylistSongs(a["id"])
			return songsOf(p, l, err)
		}))
	route("/api/albums/search", catalog(s, "albsearch", album, kw,
		func(p provider.Provider, a args) ([]provider.Playlist, error) { return p.SearchAlbums(a["q"]) }))
	route("/api/albums/songs", catalog(s, "albsongs", album, id,
		func(p provider.Provider, a args) ([]util.Song, error) {
			l, err := p.AlbumSongs(a["id"])
			return songsOf(p, l, err)
		}))
}
