package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

type trialView struct {
	FromKey   string          `json:"fromKey"`
	FromSong  json.RawMessage `json:"fromSong"`
	ToSong    json.RawMessage `json:"toSong"`
	CreatedAt int64           `json:"createdAt"`
	ConfirmAt int64           `json:"confirmAt"`
}

// GET /api/source-maps/trials — in-trial substitutes.
// DELETE /api/source-maps/trials?key= — drop the trial and put the song back in pending.
func (s *Server) handleTrials(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.db.ListSourceMapTrials()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out := make([]trialView, 0, len(list))
		for _, tr := range list {
			out = append(out, trialView{
				FromKey: tr.FromKey, FromSong: tr.FromSong, ToSong: tr.ToSong,
				CreatedAt: tr.CreatedAt, ConfirmAt: s.trialConfirmAt(tr.CreatedAt),
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"trials": out})
	case http.MethodDelete:
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if key == "" {
			http.Error(w, "need key", http.StatusBadRequest)
			return
		}
		tr, err := s.db.DeleteSourceMapTrial(key, actorOf(r))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if tr == nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err := s.repend(tr.FromSong); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// POST /api/source-maps/trials/confirm {key} — trial becomes a confirmed map.
func (s *Server) handleTrialConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Key) == "" {
		http.Error(w, "need key", http.StatusBadRequest)
		return
	}
	tr, err := s.db.GetSourceMapTrial(strings.TrimSpace(req.Key))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if tr == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := s.db.UpsertSourceMap(tr.FromSong, tr.ToSong, actorOf(r)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) repend(from json.RawMessage) error {
	raw := from
	if song, err := util.DecodeSongJSON(from); err == nil && song != nil {
		if pending, err := pendingSongJSON(song); err == nil {
			raw = pending
		}
	}
	n, err := s.db.UpsertSourceMapPending([]json.RawMessage{raw})
	if err != nil {
		return err
	}
	if n > 0 {
		s.pokeFill()
	}
	return nil
}

// GET /api/source-maps/search?q=&recent=1&limit=50
func (s *Server) handleSourceMapSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query().Get("q")
	recent := r.URL.Query().Get("recent") == "1"
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.db.SearchSourceMaps(q, recent, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
