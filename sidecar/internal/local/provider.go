package local

import (
	"context"
	"os"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// FilePrefix is what URL() answers for a local song: the file is played through LocalPath, and
// its path must not leave the sidecar (/api/url, caches, the model).
const FilePrefix = "otlocal:file/"

// CoverPrefix marks a local song's cover: the frontend turns "otlocal:cover/<id>" into
// /api/local/cover/<id>. It is not a URL anything else can fetch.
const CoverPrefix = "otlocal:cover/"

type codedErr struct{ code, msg string }

func (e codedErr) Error() string     { return e.msg }
func (e codedErr) ErrorCode() string { return e.code }

// Provider is the local library as a provider.Provider. It also implements provider.LocalFiler,
// so /api/stream serves its files straight from disk.
type Provider struct{ db *store.DB }

// NewProvider returns the provider over the scanned tracks in db.
func NewProvider(db *store.DB) *Provider { return &Provider{db: db} }

func (p *Provider) ID() string   { return ID }
func (p *Provider) Name() string { return "本地音乐" }
func (p *Provider) Caps() provider.Caps {
	return provider.Caps{Search: true, Lyrics: true, URL: true}
}
func (p *Provider) ProxyHeaders() map[string]string { return map[string]string{} }

// SongOf is the song a track is known by everywhere (no path: it stays in the sidecar).
func SongOf(t store.LocalTrack) model.Song {
	s := model.Song{ID: t.TrackID, Name: t.Title, Artist: t.Artist, Album: t.Album, Duration: int(t.Duration),
		Size: t.Size, Source: ID, Ext: t.Ext, Extra: map[string]string{"playable": "true"}}
	if t.HasCover {
		s.Cover = CoverPrefix + t.TrackID
	}
	return s
}

func (p *Provider) Search(ctx context.Context, keyword string, page, pageSize int) ([]model.Song, bool, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 50 {
		pageSize = 30
	}
	words := strings.Fields(keyword)
	if len(words) == 0 {
		return nil, false, nil
	}
	rows, total, err := p.db.SearchLocalTracks(words, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, false, err
	}
	out := make([]model.Song, 0, len(rows))
	for _, t := range rows {
		out = append(out, SongOf(t))
	}
	return out, page*pageSize < total, nil
}

// track returns the live track of song whose file still exists.
func (p *Provider) track(song *model.Song) (*store.LocalTrack, error) {
	if song == nil {
		return nil, codedErr{"not_found", "没有这首本地歌曲"}
	}
	t, err := p.db.LocalTrackByID(song.ID)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, codedErr{"not_found", "这首歌已不在本地音乐库里（文件被移走或删除了）"}
	}
	if st, err := os.Stat(t.Path); err != nil || !st.Mode().IsRegular() {
		return nil, codedErr{"not_found", "本地文件找不到了，重新扫描后会从库里去掉"}
	}
	return t, nil
}

// LocalPath is the file to play for song and its extension (provider.LocalFiler).
func (p *Provider) LocalPath(song *model.Song) (string, string, error) {
	t, err := p.track(song)
	if err != nil {
		return "", "", err
	}
	return t.Path, t.Ext, nil
}

func (p *Provider) URL(song *model.Song) (*provider.URLResult, error) {
	t, err := p.track(song)
	if err != nil {
		return nil, err
	}
	return &provider.URLResult{URL: FilePrefix + t.TrackID, Ext: t.Ext}, nil
}

func (p *Provider) URLWithQuality(song *model.Song, _ string) (*provider.URLResult, error) {
	return p.URL(song)
}

func (p *Provider) Lyrics(song *model.Song) (string, error) {
	t, err := p.track(song)
	if err != nil {
		return "", err
	}
	if s := Lyrics(t.Path, t.LyricsFile); s != "" {
		return s, nil
	}
	return "", codedErr{"not_found", "这首本地歌曲没有歌词"}
}

// CoverOf returns the cover image of the track id.
func (p *Provider) CoverOf(id string) ([]byte, string, error) {
	t, err := p.db.LocalTrackByID(id)
	if err != nil {
		return nil, "", err
	}
	if t == nil {
		return nil, "", ErrNoCover
	}
	return Cover(t.Path)
}

var errUnsupported = codedErr{"unsupported", "本地音乐不支持这项操作"}

func (p *Provider) Download(*model.Song, string) error {
	return codedErr{"unsupported", "本地歌曲已经在本机，不用下载"}
}
func (p *Provider) Toplists() ([]model.TopList, error)                  { return nil, errUnsupported }
func (p *Provider) ToplistSongs(string) ([]model.Song, error)           { return nil, errUnsupported }
func (p *Provider) SearchPlaylists(string) ([]provider.Playlist, error) { return nil, errUnsupported }
func (p *Provider) RecommendPlaylists() ([]provider.Playlist, error)    { return nil, errUnsupported }
func (p *Provider) PlaylistCategories() ([]model.PlaylistCategory, error) {
	return nil, errUnsupported
}
func (p *Provider) CategoryPlaylists(string, int) ([]provider.Playlist, error) {
	return nil, errUnsupported
}
func (p *Provider) PlaylistSongs(string) ([]model.Song, error)       { return nil, errUnsupported }
func (p *Provider) SearchAlbums(string) ([]provider.Playlist, error) { return nil, errUnsupported }
func (p *Provider) AlbumSongs(string) ([]model.Song, error)          { return nil, errUnsupported }

var _ provider.Provider = (*Provider)(nil)
var _ provider.LocalFiler = (*Provider)(nil)
