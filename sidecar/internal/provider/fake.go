package provider

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// Fake is an in-memory provider for unit tests (no network).
type Fake struct {
	IDVal            string
	NameVal          string
	CapsVal          Caps
	SearchFn         func(keyword string, page, pageSize int) ([]model.Song, bool, error)
	ToplistsFn       func() ([]model.TopList, error)
	SongsFn          func(id string) ([]model.Song, error)
	LyricsFn         func(song *model.Song) (string, error)
	URLFn            func(song *model.Song) (*URLResult, error)
	URLWithQualityFn func(song *model.Song, quality string) (*URLResult, error)
	DownloadFn       func(song *model.Song, path string) error
	Stream           StreamPolicy
	Headers          map[string]string
	SearchDelay      time.Duration
}

func (f *Fake) ID() string   { return f.IDVal }
func (f *Fake) Name() string { return f.NameVal }
func (f *Fake) Caps() Caps {
	if f.CapsVal == (Caps{}) {
		return Caps{Search: true, Toplist: true, Lyrics: true, URL: true, Download: true}
	}
	return f.CapsVal
}
func (f *Fake) ProxyHeaders() map[string]string {
	if f.Headers == nil {
		return map[string]string{"User-Agent": "fake"}
	}
	return f.Headers
}

func (f *Fake) Search(ctx context.Context, keyword string, page, pageSize int) ([]model.Song, bool, error) {
	if f.SearchDelay > 0 {
		select {
		case <-time.After(f.SearchDelay):
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	if f.SearchFn != nil {
		return f.SearchFn(keyword, page, pageSize)
	}
	return nil, false, fmt.Errorf("search not implemented")
}

func (f *Fake) Toplists() ([]model.TopList, error) {
	if f.ToplistsFn != nil {
		return f.ToplistsFn()
	}
	return nil, fmt.Errorf("toplists not implemented")
}

func (f *Fake) ToplistSongs(id string) ([]model.Song, error) {
	if f.SongsFn != nil {
		return f.SongsFn(id)
	}
	return nil, fmt.Errorf("toplist songs not implemented")
}

func (f *Fake) Lyrics(song *model.Song) (string, error) {
	if f.LyricsFn != nil {
		return f.LyricsFn(song)
	}
	return "", fmt.Errorf("lyrics not implemented")
}

func (f *Fake) URL(song *model.Song) (*URLResult, error) {
	if f.URLFn != nil {
		return f.URLFn(song)
	}
	return nil, fmt.Errorf("url not implemented")
}

func (f *Fake) URLWithQuality(song *model.Song, quality string) (*URLResult, error) {
	if f.URLWithQualityFn != nil {
		return f.URLWithQualityFn(song, quality)
	}
	return nil, fmt.Errorf("quality url not implemented")
}

func (f *Fake) Download(song *model.Song, path string) error {
	if f.DownloadFn != nil {
		return f.DownloadFn(song, path)
	}
	return os.WriteFile(path, []byte("fake-audio"), 0o644)
}

func (f *Fake) SearchPlaylists(keyword string) ([]Playlist, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) RecommendPlaylists() ([]Playlist, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) PlaylistCategories() ([]model.PlaylistCategory, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) CategoryPlaylists(categoryID string, page int) ([]Playlist, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) PlaylistSongs(id string) ([]model.Song, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) SearchAlbums(keyword string) ([]Playlist, error) {
	return nil, fmt.Errorf("unsupported")
}
func (f *Fake) AlbumSongs(id string) ([]model.Song, error) {
	return nil, fmt.Errorf("unsupported")
}
