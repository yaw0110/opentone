package api

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

const maxUserDataBody = 8 << 20

var stateKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUserDataBody))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// POST /api/downloads/{id}/notified {"status":"done"|"error"}
func (s *Server) handleDownloadNotified(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Status download.Status `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !s.downloads.MarkNotified(id, req.Status) {
		// Gone, retried meanwhile, or not a final status: nothing to record.
		http.Error(w, "task not in that status", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/library — the user's own playlists ("我的歌单"), live ones only, in order. They are
// written through the operations in playlists.go, never as a whole list.
func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	list, err := s.db.Playlists()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if list == nil {
		list = []store.Playlist{}
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/history?limit=N · POST /api/history {song} · DELETE /api/history
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 1000 {
			limit = 200
		}
		list, err := s.db.RecentPlays(limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var req struct {
			Song json.RawMessage `json:"song"`
		}
		if err := json.Unmarshal(body, &req); err != nil || len(req.Song) == 0 {
			http.Error(w, "need song", http.StatusBadRequest)
			return
		}
		if err := s.db.AddPlay(req.Song, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if err := s.db.ClearHistory(actorOf(r)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// GET/PUT /api/state/{key} — small JSON app state (e.g. the player queue). GET of an unset key is null.
func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/api/state/")
	if !stateKey.MatchString(key) {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		v, err := s.db.GetState(key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if v == nil {
			v = json.RawMessage("null")
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(v)
	case http.MethodPut:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		if !json.Valid(body) {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.db.SetState(key, body); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.cfg.Get())
	case http.MethodPut:
		defer r.Body.Close()
		// Fields left out of the body keep their current value, so a caller can save
		// just what it changed.
		// One config write at a time: each is read-modify-write, and a folder change also rescans.
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		f := s.cfg.Get()
		before := slices.Clone(f.LocalFolders)
		if err := json.NewDecoder(r.Body).Decode(&f); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.LocalFolders = config.CleanFolders(f.LocalFolders)
		foldersChanged := !slices.Equal(before, f.LocalFolders)
		if foldersChanged {
			if err := checkLocalFolders(f.LocalFolders); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_folder", "message": err.Error()})
				return
			}
		}
		if err := s.cfg.Put(f); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		s.syncMCPFile()
		if foldersChanged {
			s.syncLocal(len(f.LocalFolders) > len(before))
		}
		writeJSON(w, 200, s.cfg.Get())
	default:
		http.Error(w, "method", 405)
	}
}
