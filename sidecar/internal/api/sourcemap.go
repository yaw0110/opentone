package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// pendingView is one GET /api/source-maps pending row.
// best is the first candidate after the same filter and sort as /api/match.
// Both best and candidateCount are omitted when nothing fresh is stored;
// candidateCount 0 means a fresh search that left nothing playable.
type pendingView struct {
	store.SourceMapPending
	Best           *matchCand `json:"best,omitempty"`
	CandidateCount *int       `json:"candidateCount,omitempty"`
}

func (s *Server) pendingViews(rows []store.SourceMapPending) []pendingView {
	eng := s.engine()
	pri := s.enabledByPriority()
	out := make([]pendingView, len(rows))
	for i, p := range rows {
		out[i].SourceMapPending = p
		all, at := s.storedCandidates(p.FromKey)
		if !s.candidatesFresh(at) {
			continue
		}
		asked := ""
		if song, err := util.DecodeSongJSON(p.FromSong); err == nil && song != nil {
			asked = song.Name
		}
		cands := prepareCandidates(all, eng, pri, asked)
		n := len(cands)
		out[i].CandidateCount = &n
		if n > 0 {
			b := cands[0]
			out[i].Best = &b
		}
	}
	return out
}

// GET /api/source-maps — confirmed maps + pending unplayable songs awaiting user confirm.
// PUT /api/source-maps — {from, to} user-confirmed mapping (clears pending for from).
// DELETE /api/source-maps?key=source:id — remove a confirmed map.
func (s *Server) handleSourceMaps(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		maps, err := s.db.ListSourceMaps()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pending, err := s.db.ListSourceMapPending()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"maps": maps, "pending": s.pendingViews(pending)})
	case http.MethodPut:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var req struct {
			From json.RawMessage `json:"from"`
			To   json.RawMessage `json:"to"`
		}
		if err := json.Unmarshal(body, &req); err != nil || len(req.From) == 0 || len(req.To) == 0 {
			http.Error(w, "need from and to songs", http.StatusBadRequest)
			return
		}
		if err := s.db.UpsertSourceMap(req.From, req.To, actorOf(r)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if key == "" {
			http.Error(w, "need key", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteSourceMap(key); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// POST /api/source-maps/pending — {songs:[...]} enqueue unplayable rows for user confirm.
// DELETE /api/source-maps/pending?key=source:id — dismiss one pending row.
func (s *Server) handleSourceMapPending(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var req struct {
			Songs []json.RawMessage `json:"songs"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		n, err := s.db.UpsertSourceMapPending(req.Songs)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if n > 0 {
			s.pokeFill()
		}
		writeJSON(w, http.StatusOK, map[string]any{"added": n})
	case http.MethodDelete:
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if key == "" {
			http.Error(w, "need key", http.StatusBadRequest)
			return
		}
		if err := s.db.DeleteSourceMapPending(key, actorOf(r)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// POST /api/source-maps/rematch {keys:[]} queues a refresh of match_candidates.
// An empty keys array is every pending, trial, and mapped song.
// GET /api/source-maps/rematch reports the queue. pending does not include running.
func (s *Server) handleRematch(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		n, running := s.rematchStatus()
		body := map[string]any{"pending": n}
		if running != "" {
			body["running"] = running
		}
		writeJSON(w, http.StatusOK, body)
	case http.MethodPost:
		rawBody, ok := readBody(w, r)
		if !ok {
			return
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(rawBody, &raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		keysRaw, ok := raw["keys"]
		if !ok || string(keysRaw) == "null" {
			http.Error(w, "need keys", http.StatusBadRequest)
			return
		}
		var keys []string
		if err := json.Unmarshal(keysRaw, &keys); err != nil {
			http.Error(w, "need keys", http.StatusBadRequest)
			return
		}
		songs, err := s.songsForRematch(keys)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		n := s.enqueueRematch(songs)
		if n > 0 {
			s.pokeFill()
		}
		writeJSON(w, http.StatusOK, map[string]any{"queued": n})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (s *Server) songsForRematch(keys []string) ([]*util.Song, error) {
	pending, err := s.db.ListSourceMapPending()
	if err != nil {
		return nil, err
	}
	trials, err := s.db.ListSourceMapTrials()
	if err != nil {
		return nil, err
	}
	maps, err := s.db.ListSourceMaps()
	if err != nil {
		return nil, err
	}
	type row struct {
		key string
		raw json.RawMessage
	}
	var all []row
	seen := map[string]bool{}
	add := func(key string, raw json.RawMessage) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		all = append(all, row{key, raw})
	}
	for _, p := range pending {
		add(p.FromKey, p.FromSong)
	}
	for _, tr := range trials {
		add(tr.FromKey, tr.FromSong)
	}
	for _, m := range maps {
		add(m.FromKey, m.FromSong)
	}
	want := all
	if len(keys) > 0 {
		by := make(map[string]json.RawMessage, len(all))
		for _, r := range all {
			by[r.key] = r.raw
		}
		want = nil
		dup := map[string]bool{}
		for _, k := range keys {
			k = strings.TrimSpace(k)
			if k == "" || dup[k] {
				continue
			}
			dup[k] = true
			if raw, ok := by[k]; ok {
				want = append(want, row{k, raw})
			}
		}
	}
	out := make([]*util.Song, 0, len(want))
	for _, r := range want {
		song, err := util.DecodeSongJSON(r.raw)
		if err != nil || song == nil {
			continue
		}
		out = append(out, song)
	}
	return out, nil
}
