package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/update"
	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// Update check (docs/wiki/platform/update-check.md). The sidecar decides when to ask GitHub and
// whether the answer is news; the window only shows it and lets the user choose. Nothing is
// downloaded or installed here.

const (
	updateLastKey = "update.last" // updateRecord
	updateSkipKey = "update.skip" // the version the user chose to skip, a JSON string
)

// updateRecord is the last attempt, kept in kv so a restart neither asks again nor forgets the news.
type updateRecord struct {
	AttemptAt int64           `json:"attemptAt"` // ms
	CheckedAt int64           `json:"checkedAt"` // ms of the last attempt that succeeded
	Latest    *update.Release `json:"latest,omitempty"`
	Error     string          `json:"error,omitempty"` // the last attempt's failure, "" when it worked
}

// updateState is GET /api/update and every update route's answer.
type updateState struct {
	Current   string          `json:"current"`
	Auto      bool            `json:"auto"`   // config checkUpdates
	Latest    *update.Release `json:"latest"` // null before the first good check
	Available bool            `json:"available"`
	Skipped   string          `json:"skipped,omitempty"`
	// Notify: a newer version the user has not skipped. The window offers it once per run.
	Notify    bool   `json:"notify"`
	CheckedAt int64  `json:"checkedAt,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (s *Server) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/update", s.auth(s.handleUpdateGet))
	mux.HandleFunc("POST /api/update/check", s.auth(s.handleUpdateCheck))
	mux.HandleFunc("POST /api/update/skip", s.auth(s.handleUpdateSkip))
}

func (s *Server) handleUpdateGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.updateState())
}

// POST /api/update/check {"force":bool}. Without force (the window's timer) it asks GitHub only
// when automatic checks are on and one is due; force is the user's 检查更新 button.
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad body", 400)
			return
		}
	}
	s.updMu.Lock()
	defer s.updMu.Unlock()
	rec := s.updateRecord()
	now := s.now()
	due := update.Due(now, time.UnixMilli(rec.AttemptAt), rec.AttemptAt == 0, rec.Error != "")
	if body.Force || (s.cfg.Get().AutoCheckUpdates() && due) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		rel, err := update.Fetch(ctx, s.updClient, s.updateURL, s.updGOOS, s.updGOARCH)
		cancel()
		rec.AttemptAt = now.UnixMilli()
		if err != nil {
			log.Printf("update check: %v", err)
			rec.Error = updateError(err)
		} else {
			rec.Error = ""
			rec.CheckedAt = rec.AttemptAt
			rec.Latest = rel
		}
		if raw, err := json.Marshal(rec); err == nil {
			_ = s.db.SetState(updateLastKey, raw)
		}
	}
	writeJSON(w, 200, s.updateState())
}

// POST /api/update/skip {"version":"1.3.6"}: no more prompts for that version (a newer one prompts
// again). An empty version clears it.
func (s *Server) handleUpdateSkip(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body", 400)
		return
	}
	v := strings.TrimPrefix(strings.TrimSpace(body.Version), "v")
	if len(v) > 40 {
		http.Error(w, "bad version", 400)
		return
	}
	raw, _ := json.Marshal(v)
	if err := s.db.SetState(updateSkipKey, raw); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, s.updateState())
}

func (s *Server) updateRecord() updateRecord {
	var rec updateRecord
	if raw, err := s.db.GetState(updateLastKey); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &rec)
	}
	return rec
}

func (s *Server) updateState() updateState {
	rec := s.updateRecord()
	var skip string
	if raw, err := s.db.GetState(updateSkipKey); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &skip)
	}
	st := updateState{
		Current:   version.App,
		Auto:      s.cfg.Get().AutoCheckUpdates(),
		Latest:    rec.Latest,
		Skipped:   skip,
		CheckedAt: rec.CheckedAt,
		Error:     rec.Error,
	}
	if rec.Latest != nil {
		st.Available = update.Newer(rec.Latest.Version, version.App)
		st.Notify = st.Available && rec.Latest.Version != skip
	}
	return st
}

// updateError is the short reason shown under 检查更新. The full error goes to the log.
func updateError(err error) string {
	var ne net.Error
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return "连接 GitHub 超时，请检查网络或代理"
	case strings.HasPrefix(msg, "HTTP 403"), strings.HasPrefix(msg, "HTTP 429"):
		return "GitHub 暂时限制了查询次数，稍后再试"
	case strings.HasPrefix(msg, "HTTP 404"):
		return "还没有找到已发布的版本"
	case strings.HasPrefix(msg, "HTTP "):
		return "GitHub 返回了错误（" + msg + "）"
	case errors.As(err, &ne), strings.Contains(msg, "dial"), strings.Contains(msg, "connect"):
		return "连不上 GitHub，请检查网络或代理"
	default:
		return "没能读懂 GitHub 返回的版本信息"
	}
}

// newUpdateClient uses the default transport, so an HTTPS_PROXY in the environment is honoured.
func newUpdateClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, Transport: http.DefaultTransport.(*http.Transport).Clone()}
}
