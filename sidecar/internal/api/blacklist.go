package api

import (
	"encoding/json"
	"errors"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"net/http"
)

// GET /api/blacklist → {keywords, songs} in the order they were added.
func (s *Server) handleBlacklist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	s.writeBlacklist(w)
}

// POST /api/blacklist/keywords {keyword} · DELETE /api/blacklist/keywords?k=
// Both respond with the same body as GET.
func (s *Server) handleBlacklistKeywords(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var req struct {
			Keyword string `json:"keyword"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.db.AddBlacklistKeyword(req.Keyword); err != nil {
			writeBlacklistErr(w, err)
			return
		}
	case http.MethodDelete:
		if err := s.db.DeleteBlacklistKeyword(r.URL.Query().Get("k")); err != nil {
			writeBlacklistErr(w, err)
			return
		}
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	s.writeBlacklist(w)
}

// POST /api/blacklist/songs {song} · DELETE /api/blacklist/songs?key=source:id
func (s *Server) handleBlacklistSongs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var req struct {
			Song store.BlacklistSong `json:"song"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.db.AddBlacklistSong(req.Song); err != nil {
			writeBlacklistErr(w, err)
			return
		}
	case http.MethodDelete:
		if err := s.db.DeleteBlacklistSong(r.URL.Query().Get("key")); err != nil {
			writeBlacklistErr(w, err)
			return
		}
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	s.writeBlacklist(w)
}

func writeBlacklistErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, store.ErrEmptyKeyword) || errors.Is(err, store.ErrNeedSong) || errors.Is(err, store.ErrNeedKey) {
		status = http.StatusBadRequest
	}
	http.Error(w, err.Error(), status)
}

func (s *Server) writeBlacklist(w http.ResponseWriter) {
	saved, err := s.db.Blacklist()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
