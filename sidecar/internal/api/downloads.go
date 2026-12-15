package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// errMappingRequired is a download of a song the current platform cannot play,
// with no confirmed playable mapping. A trial does not count.
var errMappingRequired = errors.New("mapping_required")

func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.downloads.List())
	case http.MethodPost:
		s.createDownload(w, r)
	default:
		http.Error(w, "method", 405)
	}
}

// handleEvents is the one live channel for downloads and exports: a snapshot of both lists,
// then "task" events carrying the full task (its kind tells which list) and "removed" events.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	download.ServeSSE(w, r, s.downloads.Hub(), func() any {
		return map[string]any{"downloads": s.downloads.List(), "exports": s.downloads.ListExports()}
	})
}

func (s *Server) handleDownloadID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/downloads/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		http.Error(w, "missing id", 400)
		return
	}
	parts := strings.Split(rest, "/")
	id := parts[0]
	if len(parts) == 2 && parts[1] == "retry" {
		if r.Method != http.MethodPost {
			http.Error(w, "method", 405)
			return
		}
		if !s.downloads.Retry(id) {
			http.Error(w, "not found", 404)
			return
		}
		writeJSON(w, 200, map[string]string{"id": id})
		return
	}
	if len(parts) == 2 && parts[1] == "notified" {
		s.handleDownloadNotified(w, r, id)
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "method", 405)
		return
	}
	deleteFile := r.URL.Query().Get("deleteFile") == "1"
	if !s.downloads.Delete(id, deleteFile, actorOf(r)) {
		http.Error(w, "not found", 404)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExports(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.downloads.ListExports())
	case http.MethodPost:
		s.createExport(w, r)
	default:
		http.Error(w, "method", 405)
	}
}

func (s *Server) createDownload(w http.ResponseWriter, r *http.Request) {
	song, raw, err := readSongPayload(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	target, err := s.resolveDownloadSong(song, raw)
	if errors.Is(err, errMappingRequired) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "mapping_required"})
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	res, err := s.downloads.Enqueue(*target)
	if errors.Is(err, download.ErrNotDownloadable) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported", "message": err.Error()})
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, res)
}

// resolveDownloadSong returns the song to download.
// playable != false (a missing playable field counts as playable) is unchanged.
// Otherwise a confirmed map whose target is playable replaces it.
// A trial is ignored. With no usable map the song is stored as pending.
func (s *Server) resolveDownloadSong(song *util.Song, raw json.RawMessage) (*util.Song, error) {
	if song == nil {
		return nil, errors.New("missing song")
	}
	if _, ok := mappedPlayable(raw); ok {
		return song, nil
	}
	key := song.Source + ":" + song.ID
	m, err := s.db.GetSourceMap(key)
	if err != nil {
		return nil, err
	}
	if m != nil {
		if target, ok := mappedPlayable(m.ToSong); ok {
			return target, nil
		}
	}
	pending, err := pendingSongJSON(song)
	if err != nil {
		return nil, err
	}
	n, err := s.db.UpsertSourceMapPending([]json.RawMessage{pending})
	if err != nil {
		return nil, err
	}
	if n > 0 {
		s.pokeFill()
	}
	return nil, errMappingRequired
}

func (s *Server) createExport(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req download.ExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	ids, err := s.downloads.EnqueueExport(req)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if len(ids) == 1 {
		writeJSON(w, 200, map[string]string{"id": ids[0]})
		return
	}
	writeJSON(w, 200, map[string]any{"ids": ids, "id": ids[0]})
}
