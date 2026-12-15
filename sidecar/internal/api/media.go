package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/stream"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

func (s *Server) handleLyrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	song, err := s.readSongBody(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	resp, status, err := s.loadLyrics(r.Context(), song)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, status, resp)
}

// loadLyrics is the /api/lyrics body: own-platform synced lyrics, else the cache, else a fallback search.
func (s *Server) loadLyrics(ctx context.Context, song *util.Song) (map[string]string, int, error) {
	p, ok := s.providers.Get(song.Source)
	if !ok {
		return nil, 400, fmt.Errorf("unknown platform")
	}
	ms := util.ModelSong(song)
	lrc, err := p.Lyrics(ms)
	if err == nil && provider.HasSyncedLyrics(lrc) {
		return map[string]string{"lrc": lrc}, 200, nil
	}
	key := ms.Source + ":" + ms.ID
	if v, ok := s.lyricsCache.Get(key); ok {
		if m, ok := v.(map[string]string); ok {
			return m, 200, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if alt, from := provider.FallbackLyrics(ctx, s.providers, s.enabledByPriority(), *ms); alt != "" {
		resp := map[string]string{"lrc": alt, "from": from.Source, "fromSong": from.Name + " - " + from.Artist}
		s.lyricsCache.Set(key, resp)
		return resp, 200, nil
	}
	if err != nil {
		return nil, 502, err
	}
	if ctx.Err() == nil {
		s.lyricsCache.Set(key, map[string]string{"lrc": lrc})
	}
	return map[string]string{"lrc": lrc}, 200, nil
}

func (s *Server) handleURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	song, err := s.readSongBody(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	ur, err := s.resolveURL(song)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	writeJSON(w, 200, map[string]any{"url": ur.URL, "preview": ur.Preview})
}

func (s *Server) resolveURL(song *util.Song) (*provider.URLResult, error) {
	song.Normalize()
	key := song.Source + ":" + song.ID
	if cached, ok := s.urlCache.Get(key); ok {
		return cached, nil
	}
	p, ok := s.providers.Get(song.Source)
	if !ok {
		return nil, fmt.Errorf("unknown platform")
	}
	ur, err := p.URL(util.ModelSong(song))
	if err != nil {
		return nil, err
	}
	s.urlCache.Set(key, ur)
	return ur, nil
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("s")
	song, err := util.DecodeSongB64(raw)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	mode := r.URL.Query().Get("mode")
	p, ok := s.providers.Get(song.Source)
	if !ok {
		http.Error(w, "unknown platform", 400)
		return
	}

	// A file of the local library is served from disk.
	if lf, ok := p.(provider.LocalFiler); ok {
		path, ext, err := lf.LocalPath(util.ModelSong(song))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		s.serveLocalFile(w, r, song, path, ext)
		return
	}
	// The source's StreamPolicy decides whether it cannot be proxied and must be cached first.
	if mode == "cache" || provider.StreamPolicyOf(p).CacheFirst {
		s.serveCached(w, r, song, p)
		return
	}
	ur, err := s.resolvePlayableURL(song, p)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	ext := stream.ResolveExt(ur.Ext, ur.URL)
	if stream.IsWebKitPlayable(ext) {
		// Some CDNs (bilibili) send application/octet-stream, which WebKit won't play.
		w.Header().Set("Content-Type", contentTypeForExt("."+ext))
		stream.ProxyGET(w, r, provider.FetchClient(p, provider.StreamClient), ur.URL, provider.FetchHeaders(p, ur))
		return
	}
	// Still non-playable (e.g. only ogg): ffmpeg → m4a cache, else 415.
	ff := stream.FindFFmpeg()
	if ff == "" {
		http.Error(w, "unsupported audio format for WebKit playback (got "+ext+"); install ffmpeg or choose mp3/m4a/flac", http.StatusUnsupportedMediaType)
		return
	}
	s.serveTranscoded(w, r, song, ur, p, ff)
}

// resolvePlayableURL gets the auto URL, then if it's ogg/etc. tries mp3/m4a/flac quality tiers.
func (s *Server) resolvePlayableURL(song *util.Song, p provider.Provider) (*provider.URLResult, error) {
	ur, err := s.resolveURL(song)
	if err != nil {
		return nil, err
	}
	ext := stream.ResolveExt(ur.Ext, ur.URL)
	if stream.IsWebKitPlayable(ext) {
		ur.Ext = ext
		return ur, nil
	}
	ms := util.ModelSong(song)
	for _, q := range stream.PlayableQualities {
		alt, err := p.URLWithQuality(ms, q)
		if err != nil || alt == nil || alt.URL == "" {
			continue
		}
		altExt := stream.ResolveExt(alt.Ext, alt.URL)
		if stream.IsWebKitPlayable(altExt) {
			alt.Ext = altExt
			alt.Preview = ur.Preview
			return alt, nil
		}
	}
	ur.Ext = ext
	return ur, nil
}

func (s *Server) serveTranscoded(w http.ResponseWriter, r *http.Request, song *util.Song, ur *provider.URLResult, p provider.Provider, ffmpeg string) {
	path := s.streamCache.Path(song.Source, song.ID, "m4a")
	key := song.Source + ":" + song.ID + ":transcode-m4a"
	_, err := s.streamCache.Ensure(key, path, func() error {
		srcExt := stream.ResolveExt(ur.Ext, ur.URL)
		if srcExt == "" {
			srcExt = "ogg"
		}
		srcPath := path + ".src." + srcExt
		defer func() { _ = os.Remove(srcPath) }()
		if err := fetchToFile(r.Context(), provider.FetchClient(p, provider.StreamClient), ur.URL, srcPath, provider.FetchHeaders(p, ur)); err != nil {
			return err
		}
		tmp := path + ".part"
		if err := stream.TranscodeToM4A(ffmpeg, srcPath, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return os.Rename(tmp, path)
	})
	if err != nil {
		http.Error(w, "transcode failed: "+err.Error(), 502)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "audio/mp4")
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

func (s *Server) serveCached(w http.ResponseWriter, r *http.Request, song *util.Song, p provider.Provider) {
	ext := song.Ext
	if ur, err := s.resolveURL(song); err == nil && ur.Ext != "" {
		ext = ur.Ext
	}
	if ext == "" {
		ext = provider.StreamPolicyOf(p).DefaultExt
	}
	path := s.streamCache.Path(song.Source, song.ID, ext)
	key := song.Source + ":" + song.ID
	_, err := s.streamCache.Ensure(key, path, func() error {
		ur, err := s.resolveURL(song)
		if err != nil {
			return err
		}
		return fetchToFile(r.Context(), provider.FetchClient(p, provider.StreamClient), ur.URL, path, provider.FetchHeaders(p, ur))
	})
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", contentTypeForExt(filepath.Ext(path)))
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

func fetchToFile(ctx context.Context, client *http.Client, url, path string, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upstream %d", resp.StatusCode)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, path)
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".flac":
		return "audio/flac"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	default:
		return "audio/mpeg"
	}
}
