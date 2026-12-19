package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/logsink"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// Subscriptions (订阅音源): plugins fetched from a subscription address on every start and kept in memory
// only. See docs/wiki/platform/plugins.md「订阅」.

// feedRetry is when a start-up fetch is tried again after it failed (the first entry is the first try).
var feedRetry = []time.Duration{0, 10 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute}

const feedStageTTL = 10 * time.Minute

// feedStatus is what the settings page shows of one subscription. It never carries the address.
type feedStatus struct {
	ID        string            `json:"id"`
	Host      string            `json:"host"`
	State     string            `json:"state"` // loading | ok | error
	Error     string            `json:"error,omitempty"`
	Attention bool              `json:"attention"` // some plugin waits for the user's confirmation
	Plugins   []plugin.FeedLoad `json:"plugins"`
	LoadedAt  int64             `json:"loadedAt,omitempty"`
	Attempt   int               `json:"attempt,omitempty"`
}

// feedStage is a subscription the user is looking at in the confirmation: the plugin sources it would load.
type feedStage struct {
	url     string
	sources []string
	expires time.Time
}

type feedState struct {
	mu     sync.Mutex
	status map[string]*feedStatus
	stages map[string]*feedStage
	cancel map[string]context.CancelFunc // the running (re)load of each subscription
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
}

func newFeedState() *feedState {
	ctx, stop := context.WithCancel(context.Background())
	return &feedState{status: map[string]*feedStatus{}, stages: map[string]*feedStage{}, cancel: map[string]context.CancelFunc{}, ctx: ctx, stop: stop}
}

func (f *feedState) close() {
	f.stop()
	f.wg.Wait()
}

func feedStageID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// feedHost is what is shown of an address: its host.
func feedHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "订阅"
	}
	return u.Hostname()
}

// scrub removes the address from a message: it is a secret and must not reach the window or the log.
func scrub(msg, raw string) string {
	if raw = strings.TrimSpace(raw); raw != "" {
		msg = strings.ReplaceAll(msg, raw, feedHost(raw))
	}
	return msg
}

// startFeeds loads every subscription in the background. What the previous run's plugins cached is cleared
// first, in case that run did not end cleanly.
func (s *Server) startFeeds() {
	s.feeds = newFeedState()
	var ids []string
	for _, rec := range s.feedFile.List() {
		logsink.AddSecret(rec.URL)
		for id := range rec.Approved {
			ids = append(ids, id)
		}
	}
	s.plugins.PurgeStore(ids)
	for _, rec := range s.feedFile.List() {
		s.feedLoad(rec.ID)
	}
}

func (s *Server) feedClose() {
	if s.feeds != nil {
		s.feeds.close()
	}
}

// feedLoad (re)loads one subscription in the background, cancelling a load still running for it.
func (s *Server) feedLoad(id string) {
	f := s.feeds
	f.mu.Lock()
	if c := f.cancel[id]; c != nil {
		c()
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.cancel[id] = cancel
	if f.status[id] == nil {
		rec, _ := s.feedFile.Get(id)
		f.status[id] = &feedStatus{ID: id, Host: feedHost(rec.URL), Plugins: []plugin.FeedLoad{}}
	}
	f.status[id].State = "loading"
	f.mu.Unlock()
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		defer cancel()
		for attempt, wait := range feedRetry {
			if wait > 0 {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return
				}
			}
			rec, ok := s.feedFile.Get(id)
			if !ok || ctx.Err() != nil {
				return
			}
			f.set(id, func(st *feedStatus) { st.Attempt = attempt + 1 })
			if s.feedLoadOnce(ctx, rec) {
				return
			}
		}
	}()
}

// feedLoadOnce fetches the subscription and loads what it gives; false means "try again later".
func (s *Server) feedLoadOnce(ctx context.Context, rec plugin.FeedRecord) bool {
	sources, notes, err := s.fetchFeed(ctx, rec.URL)
	if ctx.Err() != nil {
		return true
	}
	if err != nil {
		s.feeds.set(rec.ID, func(st *feedStatus) { st.State, st.Error = "error", scrub(errMessage(err), rec.URL) })
		s.pluginsChanged(rec.ID, "feed")
		return false
	}
	s.cfgMu.Lock()
	res, _, added := s.plugins.ReplaceFeed(ctx, rec.ID, sources, rec.Approved, false)
	for _, id := range added {
		s.enableNewPlatform(id)
	}
	s.cfgMu.Unlock()
	// unsubscribed while this load was running: what it just loaded must not stay (handleFeedDelete forgets the
	// record first, then removes the plugins, so one of the two always sees the other)
	if _, still := s.feedFile.Get(rec.ID); !still {
		s.plugins.RemoveFeed(rec.ID)
		return true
	}
	s.feeds.set(rec.ID, func(st *feedStatus) { feedDone(st, append(res, notes...)) })
	s.pluginsChanged(rec.ID, "feed")
	return true
}

func feedDone(st *feedStatus, res []plugin.FeedLoad) {
	st.State, st.Error, st.Plugins, st.LoadedAt, st.Attention = "ok", "", res, time.Now().UnixMilli(), false
	for _, r := range res {
		if r.Status == plugin.FeedNeedsApproval {
			st.Attention = true
		}
	}
}

func (f *feedState) set(id string, fn func(*feedStatus)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st := f.status[id]; st != nil {
		fn(st)
	}
}

// fetchFeed downloads the subscription and returns the plugin sources in it. Model services in it are
// ignored on purpose: a subscription must not be able to hand over an API address or a key.
func (s *Server) fetchFeed(ctx context.Context, raw string) (sources []string, notes []plugin.FeedLoad, err error) {
	body, err := s.plugins.FetchFile(ctx, raw, plugin.MaxZipBytes, "订阅")
	if err != nil {
		return nil, nil, err
	}
	res, err := s.recognizeWithLinks(ctx, setupInput{Raw: []byte(body), DisplayName: feedHost(raw), Origin: setup.OriginURL, SourceURL: raw})
	if err != nil {
		return nil, nil, err
	}
	for _, p := range res.Plugins {
		sources = append(sources, p.Text)
	}
	for _, sk := range res.Skipped {
		notes = append(notes, plugin.FeedLoad{Name: sk.Name, Hosts: []string{}, Status: plugin.FeedError, Message: sk.Message})
	}
	if len(sources) == 0 {
		msg := "这个订阅里没有音源插件"
		if len(notes) > 0 {
			msg = notes[0].Message
		}
		return nil, nil, &setup.Error{Message: msg}
	}
	return sources, notes, nil
}

func (s *Server) feedRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/feeds", s.auth(s.handleFeedsList))
	mux.HandleFunc("POST /api/feeds/inspect", s.auth(s.handleFeedInspect))
	mux.HandleFunc("POST /api/feeds", s.auth(s.handleFeedAdd))
	mux.HandleFunc("DELETE /api/feeds/{id}", s.auth(s.handleFeedDelete))
	mux.HandleFunc("POST /api/feeds/{id}/refresh", s.auth(s.handleFeedRefresh))
}

func (s *Server) handleFeedsList(w http.ResponseWriter, r *http.Request) {
	out := []feedStatus{}
	s.feeds.mu.Lock()
	for _, rec := range s.feedFile.List() {
		if st := s.feeds.status[rec.ID]; st != nil {
			out = append(out, *st)
		}
	}
	s.feeds.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"feeds": out})
}

type feedInspectView struct {
	StageID   string            `json:"stageId"`
	ID        string            `json:"id"` // the subscription's id (the same address gives the same id)
	Host      string            `json:"host"`
	Existing  bool              `json:"existing"` // already subscribed: this is a re-confirmation
	Plugins   []*plugin.Preview `json:"plugins"`
	Skipped   []plugin.FeedLoad `json:"skipped"`
	ExpiresAt int64             `json:"expiresAt"`
}

// handleFeedInspect fetches a subscription and checks every plugin in the sandbox, for the confirmation.
// Body: {url} for a new address, or {id} to look again at one already subscribed (to re-confirm it).
func (s *Server) handleFeedInspect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
		ID  string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请求格式不对", "")
		return
	}
	raw, existing := strings.TrimSpace(req.URL), false
	var rec plugin.FeedRecord
	switch {
	case raw != "" && strings.TrimSpace(req.ID) == "":
		rec, existing = s.feedFile.Get(plugin.FeedID(raw))
	case raw == "" && strings.TrimSpace(req.ID) != "":
		var ok bool
		if rec, ok = s.feedFile.Get(strings.TrimSpace(req.ID)); !ok {
			writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个订阅", "")
			return
		}
		raw, existing = rec.URL, true
	default:
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "url 与 id 必须给且只给一个", "")
		return
	}
	logsink.AddSecret(raw)
	sources, notes, err := s.fetchFeed(r.Context(), raw)
	if err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, scrub(errMessage(err), raw), "")
		return
	}
	previews, failed := s.plugins.PreviewFeed(r.Context(), sources, rec.Approved)
	st := &feedStage{url: raw, sources: sources, expires: time.Now().Add(feedStageTTL)}
	view := feedInspectView{StageID: feedStageID(), ID: plugin.FeedID(raw), Host: feedHost(raw), Existing: existing,
		Plugins: previews, Skipped: append(failed, notes...), ExpiresAt: st.expires.UnixMilli()}
	s.feeds.mu.Lock()
	for id, old := range s.feeds.stages {
		if time.Now().After(old.expires) {
			delete(s.feeds.stages, id)
		}
	}
	s.feeds.stages[view.StageID] = st
	s.feeds.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

// handleFeedAdd confirms what handleFeedInspect showed: the subscription is recorded, with exactly these
// plugins and sites approved, and loaded from the sources that were shown (nothing is fetched again).
func (s *Server) handleFeedAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StageID string `json:"stageId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || strings.TrimSpace(req.StageID) == "" {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "缺少 stageId", "")
		return
	}
	s.feeds.mu.Lock()
	st := s.feeds.stages[req.StageID]
	delete(s.feeds.stages, req.StageID)
	s.feeds.mu.Unlock()
	if st == nil || time.Now().After(st.expires) {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "这次订阅的检查结果已过期或已经用过，请重新添加", "")
		return
	}
	id := plugin.FeedID(st.url)
	s.feedStop(id) // a load still running for it must not overwrite what is confirmed here
	s.cfgMu.Lock()
	res, approved, added := s.plugins.ReplaceFeed(r.Context(), id, st.sources, nil, true)
	for _, pid := range added {
		s.enableNewPlatform(pid)
	}
	s.cfgMu.Unlock()
	if err := s.feedFile.Put(plugin.FeedRecord{ID: id, URL: st.url, Approved: approved}); err != nil {
		s.plugins.RemoveFeed(id)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInvalidArgs, "没能保存订阅", "")
		return
	}
	logsink.AddSecret(st.url)
	s.feeds.mu.Lock()
	cur := &feedStatus{ID: id, Host: feedHost(st.url), Plugins: []plugin.FeedLoad{}}
	s.feeds.status[id] = cur
	feedDone(cur, res)
	view := *cur
	s.feeds.mu.Unlock()
	s.pluginsChanged(id, "feed")
	writeJSON(w, http.StatusOK, view)
}

// feedStop cancels the load running for a subscription.
func (s *Server) feedStop(id string) {
	s.feeds.mu.Lock()
	if c := s.feeds.cancel[id]; c != nil {
		c()
		delete(s.feeds.cancel, id)
	}
	s.feeds.mu.Unlock()
}

func (s *Server) handleFeedDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.feedFile.Get(id); !ok {
		writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个订阅", "")
		return
	}
	// the record goes first: a load that finishes after the plugins are removed sees it is gone and removes
	// what it loaded (feedLoadOnce)
	if err := s.feedFile.Delete(id); err != nil {
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInvalidArgs, "没能取消订阅", "")
		return
	}
	s.feedStop(id)
	s.plugins.RemoveFeed(id)
	s.feeds.mu.Lock()
	delete(s.feeds.status, id)
	s.feeds.mu.Unlock()
	s.pluginsChanged(id, "feed")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleFeedRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.feedFile.Get(id); !ok {
		writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个订阅", "")
		return
	}
	s.feedLoad(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}
