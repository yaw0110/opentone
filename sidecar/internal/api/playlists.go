package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// The user's playlists are written one operation at a time (H1b): every call inserts, updates or
// soft-deletes the rows it names and records who did it (see actorOf). Nothing rewrites the whole
// list any more.
//
//	POST   /api/library/playlists                      {id, name, sort?, createdAt?, songs?, index?}  → the playlist
//	PUT    /api/library/playlists/{id}                 {name?, sort?}  (PUT, not PATCH: the CORS preflight)  → 204
//	DELETE /api/library/playlists/{id}                 soft-deletes it and its songs together         → 204
//	POST   /api/library/playlists/{id}/songs           {songs, index?}  new rows at the end / index   → {added, skipped}
//	POST   /api/library/playlists/{id}/songs/remove    {keys}           soft-deletes those rows        → {removed}
//	PUT    /api/library/playlists/{id}/order           {keys}           only positions change          → 204
const defaultPlaylistID = "default"

func (s *Server) registerPlaylistRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/library/playlists", s.auth(s.handlePlaylistCreate))
	mux.HandleFunc("PUT /api/library/playlists/{id}", s.auth(s.handlePlaylistPatch))
	mux.HandleFunc("DELETE /api/library/playlists/{id}", s.auth(s.handlePlaylistDelete))
	mux.HandleFunc("POST /api/library/playlists/{id}/songs", s.auth(s.handlePlaylistSongsAdd))
	mux.HandleFunc("POST /api/library/playlists/{id}/songs/remove", s.auth(s.handlePlaylistSongsRemove))
	mux.HandleFunc("PUT /api/library/playlists/{id}/order", s.auth(s.handlePlaylistOrder))
}

func writePlaylistErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrPlaylistMissing):
		http.Error(w, "没有这个歌单", http.StatusNotFound)
	case errors.Is(err, store.ErrPlaylistExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, store.ErrPlaylistName):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func (s *Server) handlePlaylistCreate(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var req struct {
		ID        string            `json:"id"`
		Name      string            `json:"name"`
		Sort      string            `json:"sort"`
		CreatedAt int64             `json:"createdAt"`
		Songs     []json.RawMessage `json:"songs"`
		Index     *int              `json:"index"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in := store.NewPlaylist{ID: req.ID, Name: req.Name, Sort: req.Sort, CreatedAt: req.CreatedAt, Songs: req.Songs, Index: -1}
	if req.Index != nil {
		in.Index = *req.Index
	}
	p, err := s.db.CreatePlaylist(in, actorOf(r))
	if err != nil {
		writePlaylistErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePlaylistPatch(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Name *string `json:"name"`
		Sort *string `json:"sort"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.db.UpdatePlaylist(r.PathValue("id"), store.PlaylistPatch{Name: req.Name, Sort: req.Sort}, actorOf(r)); err != nil {
		writePlaylistErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePlaylistDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == defaultPlaylistID {
		http.Error(w, "默认歌单不能删除", http.StatusConflict)
		return
	}
	if err := s.db.DeletePlaylist(id, actorOf(r)); err != nil {
		writePlaylistErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePlaylistSongsAdd(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Songs []json.RawMessage `json:"songs"`
		Index *int              `json:"index"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Songs) == 0 {
		http.Error(w, "need songs", http.StatusBadRequest)
		return
	}
	index := -1
	if req.Index != nil {
		index = *req.Index
	}
	added, skipped, err := s.db.AddPlaylistSongs(r.PathValue("id"), req.Songs, index, actorOf(r))
	if err != nil {
		writePlaylistErr(w, err)
		return
	}
	if skipped == nil {
		skipped = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "skipped": skipped})
}

func (s *Server) handlePlaylistSongsRemove(w http.ResponseWriter, r *http.Request) {
	keys, ok := readKeys(w, r)
	if !ok {
		return
	}
	n, err := s.db.RemovePlaylistSongs(r.PathValue("id"), keys, actorOf(r))
	if err != nil {
		writePlaylistErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": n})
}

func (s *Server) handlePlaylistOrder(w http.ResponseWriter, r *http.Request) {
	keys, ok := readKeys(w, r)
	if !ok {
		return
	}
	if err := s.db.ReorderPlaylistSongs(r.PathValue("id"), keys, actorOf(r)); err != nil {
		writePlaylistErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readKeys(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	body, ok := readBody(w, r)
	if !ok {
		return nil, false
	}
	var req struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, false
	}
	return req.Keys, true
}
