package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/local"
	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/stream"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// newLocal sets up the 本地音乐 library (docs/wiki/business/local-library.md). The source is
// registered only while config.toml has localFolders; a scan runs in the background at start.
func (s *Server) newLocal() {
	s.localLib = local.New(s.db, func(st local.Status) {
		s.agentHub.Publish("local", st)
	})
	s.localProv = local.NewProvider(s.db)
	s.syncLocal(false)
}

// syncLocal registers or removes the local source to match localFolders and rescans. added:
// the user just changed the folders, so a newly registered source goes first in the priority.
// Callers other than New hold s.cfgMu.
func (s *Server) syncLocal(added bool) {
	folders := s.cfg.Get().LocalFolders
	_, had := s.providers.Get(local.ID)
	if len(folders) == 0 {
		if had {
			s.providers.Remove(local.ID)
			s.pluginsChanged(local.ID, "removed")
		}
		s.localLib.ScanAsync(nil) // no folders: every track goes
		return
	}
	s.providers.Replace(s.localProv)
	if !had {
		if added {
			s.putLocalFirst()
		}
		s.pluginsChanged(local.ID, "installed")
	}
	s.localLib.ScanAsync(folders)
}

// putLocalFirst enables the local source and puts it first: a file on this machine is the most
// reliable version of a song, for search and for 换源 alike. The caller holds s.cfgMu.
func (s *Server) putLocalFirst() {
	f := s.cfg.Get()
	if len(f.Platforms) > 0 && !slices.Contains(f.Platforms, local.ID) {
		f.Platforms = append(f.Platforms, local.ID)
	}
	order := f.PlatformOrder
	if len(order) == 0 {
		for _, info := range s.providers.Infos() {
			order = append(order, info.ID)
		}
	}
	f.PlatformOrder = append([]string{local.ID}, slices.DeleteFunc(slices.Clone(order), func(id string) bool { return id == local.ID })...)
	if err := s.cfg.Put(f); err != nil {
		log.Printf("local: priority: %v", err)
	}
}

// checkLocalFolders rejects folders that are not existing directories.
func checkLocalFolders(folders []string) error {
	for _, f := range folders {
		if !filepath.IsAbs(f) {
			return fmt.Errorf("「%s」不是完整路径", f)
		}
		st, err := os.Stat(f)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("文件夹不存在或无法读取：%s", f)
		}
	}
	return nil
}

func (s *Server) localRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/local", s.auth(s.handleLocalStatus))
	mux.HandleFunc("POST /api/local/scan", s.auth(s.handleLocalScan))
	mux.HandleFunc("GET /api/local/tracks", s.auth(s.handleLocalTracks))
	mux.HandleFunc("GET /api/local/cover/{id}", s.auth(s.handleLocalCover))
}

func (s *Server) localStatus() local.Status {
	st := s.localLib.Status()
	st.Folders = s.cfg.Get().LocalFolders
	if st.Folders == nil {
		st.Folders = []string{}
	}
	return st
}

// homeMusicDir is the ~/Music folder the welcome guide offers to add: "" when there is none to add
// (no folder, or Android, where the whole-device library is not read — config.PublicMusicDir is set
// by the shell there). It only looks: nothing here creates or writes the folder.
func homeMusicDir() string {
	if config.PublicMusicDir() != "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	dir := filepath.Join(home, "Music")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

// localStatusView is the status plus the folder the guide may add; the scan's own responses keep
// local.Status, so the SSE / scan shapes do not change.
type localStatusView struct {
	local.Status
	HomeMusic string `json:"homeMusic,omitempty"`
}

func (s *Server) handleLocalStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, localStatusView{Status: s.localStatus(), HomeMusic: homeMusicDir()})
}

func (s *Server) handleLocalScan(w http.ResponseWriter, r *http.Request) {
	folders := s.cfg.Get().LocalFolders
	if len(folders) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no_folders", "message": "还没有添加本地音乐文件夹"})
		return
	}
	s.localLib.ScanAsync(folders)
	st := s.localStatus()
	st.Scanning = true
	writeJSON(w, http.StatusAccepted, st)
}

// handleLocalTracks lists the library for the 本地音乐 page: ?q= filters like search, limit ≤ 5000.
func (s *Server) handleLocalTracks(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	rows, total, err := s.db.SearchLocalTracks(strings.Fields(r.URL.Query().Get("q")), limit, max(offset, 0))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	songs := make([]model.Song, 0, len(rows))
	for _, t := range rows {
		songs = append(songs, local.SongOf(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"songs": util.EnsurePlatform(songs, local.ID), "total": total})
}

func (s *Server) handleLocalCover(w http.ResponseWriter, r *http.Request) {
	b, mime, err := s.localProv.CoverOf(r.PathValue("id"))
	if errors.Is(err, local.ErrNoCover) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(b)
}

// serveLocalFile plays a file of the local library: straight from disk when WebKit can play it,
// else transcoded to m4a through the stream cache (needs ffmpeg).
func (s *Server) serveLocalFile(w http.ResponseWriter, r *http.Request, song *util.Song, path, ext string) {
	if stream.IsWebKitPlayable(ext) {
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		w.Header().Set("Content-Type", contentTypeForExt("."+ext))
		http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
		return
	}
	ff := stream.FindFFmpeg()
	if ff == "" {
		http.Error(w, "unsupported audio format for WebKit playback (got "+ext+"); install ffmpeg", http.StatusUnsupportedMediaType)
		return
	}
	// The cache name carries the file's mtime and size: a replaced file is transcoded again.
	ver := song.ID
	if st, err := os.Stat(path); err == nil {
		ver = fmt.Sprintf("%s-%d-%d", song.ID, st.ModTime().Unix(), st.Size())
	}
	out := s.streamCache.Path(song.Source, ver, "m4a")
	_, err := s.streamCache.Ensure(song.Source+":"+ver+":transcode-m4a", out, func() error {
		tmp := out + ".part"
		if err := stream.TranscodeToM4A(ff, path, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return os.Rename(tmp, out)
	})
	if err != nil {
		http.Error(w, "transcode failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	f, err := os.Open(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "audio/mp4")
	http.ServeContent(w, r, filepath.Base(out), st.ModTime(), f)
}
