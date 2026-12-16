package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/rules"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// autoSubstituteMinScore is provider.AutoSubstituteMinScore. Weaker matches, and
// non-original recordings, are only listed on the 待映射 page for the user to pick.
const autoSubstituteMinScore = provider.AutoSubstituteMinScore

const matchTimeout = 5 * time.Second

// matchFreshFor is how long a stored candidate list is reused.
const matchFreshFor = 7 * 24 * time.Hour

// fillGap is the pause between background matches. One song at a time.
const fillGap = time.Second

// promoteEvery is how often trials are checked for auto-confirm, besides once at startup.
const promoteEvery = 10 * time.Minute

type matchCand struct {
	Song  util.Song `json:"song"`
	Score int       `json:"score"`
}

type substituteResponse struct {
	Kind       string      `json:"kind"`
	Song       *util.Song  `json:"song,omitempty"`
	Candidates []matchCand `json:"candidates"`
	MatchedAt  int64       `json:"matchedAt"`
}

// POST /api/substitute — one decision for "this song can't be played": a confirmed mapping,
// the in-trial version, a new trial, or nothing confident enough. See decideSubstitute.
func (s *Server) handleSubstitute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	song, err := s.readSongBody(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := s.decideSubstitute(r.Context(), song)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// decideSubstitute resolves what to play instead of song.
//
//	a confirmed, playable mapping → kind "mapped"
//	an existing trial → kind "trial" (same version; no new row, no new search)
//	otherwise the song is recorded as pending, other enabled platforms are matched,
//	and the first candidate at or above autoSubstituteMinScore is stored as a trial
//	→ "substitute", or "none" when nothing clears that bar.
func (s *Server) decideSubstitute(ctx context.Context, song *util.Song) (substituteResponse, error) {
	empty := []matchCand{}
	if song == nil {
		return substituteResponse{Kind: "none", Candidates: empty}, nil
	}
	key := song.Source + ":" + song.ID
	if raw, err := s.db.GetSourceMap(key); err != nil {
		return substituteResponse{}, err
	} else if raw != nil {
		if target, ok := mappedPlayable(raw.ToSong); ok {
			return substituteResponse{Kind: "mapped", Song: target, Candidates: empty}, nil
		}
	}
	if tr, err := s.db.GetSourceMapTrial(key); err != nil {
		return substituteResponse{}, err
	} else if tr != nil {
		target, err := util.DecodeSongJSON(tr.ToSong)
		if err != nil {
			return substituteResponse{}, err
		}
		// A trial whose version was later hidden is no longer the version to keep playing.
		if target.Playable && !s.hides(*target, song.Name) {
			all, at := s.storedCandidates(key)
			cands := s.presentCandidates(filterExclude(all, []string{song.Source}), song.Name)
			if cands == nil {
				cands = empty
			}
			return substituteResponse{Kind: "trial", Song: target, Candidates: cands, MatchedAt: at}, nil
		}
		if _, err := s.db.DeleteSourceMapTrial(key, store.ActorSystem); err != nil {
			return substituteResponse{}, err
		}
	}

	pending, err := pendingSongJSON(song)
	if err != nil {
		return substituteResponse{}, err
	}
	n, err := s.db.UpsertSourceMapPending([]json.RawMessage{pending})
	if err != nil {
		return substituteResponse{}, err
	}
	if n > 0 {
		s.pokeFill()
	}

	all, at, err := s.cachedMatch(ctx, song, []string{song.Source}, false, false)
	if err != nil {
		return substituteResponse{}, err
	}
	cands := s.presentCandidates(all, song.Name)
	for i := range cands {
		if cands[i].Score >= autoSubstituteMinScore {
			hit := cands[i].Song
			fromRaw, err := json.Marshal(song)
			if err != nil {
				return substituteResponse{}, err
			}
			toRaw, err := json.Marshal(&hit)
			if err != nil {
				return substituteResponse{}, err
			}
			if err := s.db.UpsertSourceMapTrial(fromRaw, toRaw, s.now().Unix()); err != nil {
				return substituteResponse{}, err
			}
			return substituteResponse{Kind: "substitute", Song: &hit, Candidates: cands, MatchedAt: at}, nil
		}
	}
	if cands == nil {
		cands = empty
	}
	return substituteResponse{Kind: "none", Candidates: cands, MatchedAt: at}, nil
}

// mappedPlayable reports a confirmed target the player may use. A missing playable
// field counts as playable, matching the frontend check `playable !== false`.
func mappedPlayable(raw json.RawMessage) (*util.Song, bool) {
	target, err := util.DecodeSongJSON(raw)
	if err != nil {
		return nil, false
	}
	if target.Extra != nil {
		switch target.Extra["playable"] {
		case "false", "0":
			return target, false
		}
	}
	var probe struct {
		Playable *bool `json:"playable"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil && probe.Playable != nil {
		return target, *probe.Playable
	}
	return target, true
}

func pendingSongJSON(song *util.Song) (json.RawMessage, error) {
	cp := *song
	cp.Playable = false
	extra := make(map[string]string, len(song.Extra)+1)
	for k, v := range song.Extra {
		extra[k] = v
	}
	extra["playable"] = "false"
	cp.Extra = extra
	return json.Marshal(&cp)
}

// cachedMatch reads match_candidates and, when missing, stale, or refresh is set, runs
// provider.Match on the enabled platforms only. The stored value is every raw candidate;
// blacklist and priority are applied by the caller. background uses a separate semaphore
// so it does not take a foreground slot. A cancelled ctx returns ctx.Err().
//
// Early-stop (return once a score >= 150 is in from the highest-priority platform that
// has already answered) is not implemented: a lower platform often answers first, and
// stopping then would drop a higher-priority platform that is still in flight.
func (s *Server) cachedMatch(ctx context.Context, song *util.Song, exclude []string, refresh, background bool) ([]matchCand, int64, error) {
	key := song.Source + ":" + song.ID
	if !refresh {
		if all, at, ok, err := s.loadCandidates(key); err != nil {
			return nil, 0, err
		} else if ok && s.candidatesFresh(at) {
			return filterExclude(all, exclude), at, nil
		}
	}
	sem := s.bgSem
	if !background {
		sem = s.matchSem
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	if !refresh {
		if all, at, ok, err := s.loadCandidates(key); err != nil {
			return nil, 0, err
		} else if ok && s.candidatesFresh(at) {
			return filterExclude(all, exclude), at, nil
		}
	}
	mctx, cancel := context.WithTimeout(ctx, matchTimeout)
	defer cancel()
	found := provider.Match(mctx, s.providers, *util.ModelSong(song), nil, s.enabledByPriority())
	out := make([]matchCand, 0, len(found))
	for _, c := range found {
		if us := util.EnsurePlatform([]model.Song{c.Song}, c.Song.Source); len(us) > 0 {
			out = append(out, matchCand{Song: us[0], Score: c.Score})
		}
	}
	blob, err := json.Marshal(out)
	if err != nil {
		return nil, 0, err
	}
	at := s.now().Unix()
	if err := s.db.PutMatchCandidates(key, blob, at); err != nil {
		return nil, 0, err
	}
	return filterExclude(out, exclude), at, nil
}

func (s *Server) loadCandidates(key string) ([]matchCand, int64, bool, error) {
	row, err := s.db.GetMatchCandidates(key)
	if err != nil || row == nil {
		return nil, 0, false, err
	}
	var all []matchCand
	if len(row.Candidates) > 0 && string(row.Candidates) != "null" {
		if err := json.Unmarshal(row.Candidates, &all); err != nil {
			return nil, 0, false, nil
		}
	}
	return all, row.MatchedAt, true, nil
}

func (s *Server) storedCandidates(key string) ([]matchCand, int64) {
	all, at, ok, err := s.loadCandidates(key)
	if err != nil || !ok {
		return nil, 0
	}
	return all, at
}

func (s *Server) candidatesFresh(matchedAt int64) bool {
	if matchedAt <= 0 {
		return false
	}
	return s.now().Unix()-matchedAt < int64(matchFreshFor/time.Second)
}

func filterExclude(all []matchCand, exclude []string) []matchCand {
	if len(exclude) == 0 || len(all) == 0 {
		return all
	}
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[strings.TrimSpace(e)] = true
	}
	out := make([]matchCand, 0, len(all))
	for _, c := range all {
		if !ex[c.Song.Source] {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) presentCandidates(all []matchCand, asked string) []matchCand {
	return prepareCandidates(all, s.engine(), s.enabledByPriority(), asked)
}

// prepareCandidates drops unplayable and hidden rows. Demoted rows stay, with the
// score pressed under the auto-substitute bar (same idea as a non-original recording),
// and sort after every row that was not demoted. Inside each group: earlier in
// priority first, higher score inside one platform. A platform missing from
// priority sorts last (rank 999).
func prepareCandidates(all []matchCand, eng rules.Engine, priority []string, asked string) []matchCand {
	ctx := rules.Context{Query: asked}
	out := make([]matchCand, 0, len(all))
	demoted := map[string]bool{}
	for _, c := range all {
		if !c.Song.Playable {
			continue
		}
		switch eng.Evaluate(ruleSong(c.Song), ctx) {
		case rules.Hide:
			continue
		case rules.Demote:
			if c.Score >= autoSubstituteMinScore {
				c.Score = autoSubstituteMinScore - 1
			}
			demoted[ruleKey(c.Song)] = true
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := demoted[ruleKey(out[i].Song)], demoted[ruleKey(out[j].Song)]
		if di != dj {
			return !di
		}
		pi, pj := platformRank(priority, out[i].Song.Source), platformRank(priority, out[j].Song.Source)
		if pi != pj {
			return pi < pj
		}
		return out[i].Score > out[j].Score
	})
	return out
}

func platformRank(priority []string, source string) int {
	for i, id := range priority {
		if id == source {
			return i
		}
	}
	return 999
}

// platformOrder is every known platform, highest first: saved PlatformOrder, then any
// platform it left out, in registry order. Same list the frontend stores as
// settings.platformOrder after applyPlatformPrefs.
func (s *Server) platformOrder() []string {
	infos := s.providers.Infos()
	ids := make([]string, 0, len(infos))
	known := make(map[string]bool, len(infos))
	for _, info := range infos {
		ids = append(ids, info.ID)
		known[info.ID] = true
	}
	cfg := s.cfg.Get()
	order := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range cfg.PlatformOrder {
		if known[id] && !seen[id] {
			order = append(order, id)
			seen[id] = true
		}
	}
	for _, id := range ids {
		if !seen[id] {
			order = append(order, id)
		}
	}
	return order
}

// enabledByPriority is the enabled platforms, highest first. Same rule as the frontend
// settings.enabledByPriority(): platformOrder, kept only if enabled. An empty enabled
// list means each platform's defaultEnabled.
func (s *Server) enabledByPriority() []string {
	infos := s.providers.Infos()
	known := make(map[string]bool, len(infos))
	var defaults []string
	for _, info := range infos {
		known[info.ID] = true
		if info.DefaultEnabled {
			defaults = append(defaults, info.ID)
		}
	}
	cfg := s.cfg.Get()
	selected := make([]string, 0, len(cfg.Platforms))
	for _, id := range cfg.Platforms {
		if known[id] {
			selected = append(selected, id)
		}
	}
	if len(selected) == 0 {
		selected = defaults
	}
	on := make(map[string]bool, len(selected))
	for _, id := range selected {
		on[id] = true
	}
	order := s.platformOrder()
	out := make([]string, 0, len(order))
	for _, id := range order {
		if on[id] {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) now() time.Time {
	s.mu.Lock()
	fn := s.nowFn
	s.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

// SetNowFunc overrides the clock used for candidate freshness and trial promotion.
func (s *Server) SetNowFunc(fn func() time.Time) {
	s.mu.Lock()
	s.nowFn = fn
	s.mu.Unlock()
}

func (s *Server) startBackground() {
	s.bgCtx, s.bgCancel = context.WithCancel(context.Background())
	s.bgSem = make(chan struct{}, 1)
	s.fillWake = make(chan struct{}, 1)
	s.bgWG.Add(3)
	go func() {
		defer s.bgWG.Done()
		s.promoteLoop()
	}()
	go func() {
		defer s.bgWG.Done()
		s.fillLoop()
	}()
	go func() {
		defer s.bgWG.Done()
		s.stageSweepLoop()
	}()
}

// stageSweepLoop drops what expired in the two stage tables: a plugin check nobody installed and an
// import nobody confirmed (with its model keys) must not sit in memory just because nothing else came
// in. Both tables also prune on every use; this is the timer for the quiet case.
func (s *Server) stageSweepLoop() {
	t := time.NewTicker(setup.SweepEvery)
	defer t.Stop()
	for {
		select {
		case <-s.bgCtx.Done():
			return
		case <-t.C:
			s.setupStages.Sweep()
			s.plugins.Sweep()
		}
	}
}

func (s *Server) pokeFill() {
	if s.fillWake == nil {
		return
	}
	select {
	case s.fillWake <- struct{}{}:
	default:
	}
}

func (s *Server) fillLoop() {
	for {
		if s.bgCtx.Err() != nil {
			return
		}
		worked := s.fillOnce()
		if s.bgCtx.Err() != nil {
			return
		}
		if !worked {
			select {
			case <-s.bgCtx.Done():
				return
			case <-s.fillWake:
			}
			continue
		}
		select {
		case <-s.bgCtx.Done():
			return
		case <-time.After(fillGap):
		case <-s.fillWake:
		}
	}
}

func (s *Server) fillOnce() bool {
	if song, key, ok := s.popRematch(); ok {
		defer s.finishRematch(key)
		_, _, err := s.cachedMatch(s.bgCtx, song, nil, true, true)
		return err == nil || s.bgCtx.Err() == nil
	}
	cutoff := s.now().Unix() - int64(matchFreshFor/time.Second)
	rows, err := s.db.PendingMissingFresh(cutoff)
	if err != nil || len(rows) == 0 {
		return false
	}
	row := rows[0]
	song, err := util.DecodeSongJSON(row.FromSong)
	if err != nil || song == nil {
		_ = s.db.PutMatchCandidates(row.FromKey, []byte("[]"), s.now().Unix())
		return true
	}
	_, _, err = s.cachedMatch(s.bgCtx, song, nil, false, true)
	return err == nil || s.bgCtx.Err() == nil
}

type rematchJob struct {
	key  string
	song *util.Song
}

func (s *Server) enqueueRematch(songs []*util.Song) int {
	s.rematchMu.Lock()
	defer s.rematchMu.Unlock()
	if s.rematchSeen == nil {
		s.rematchSeen = map[string]bool{}
	}
	n := 0
	for _, song := range songs {
		if song == nil {
			continue
		}
		key := song.Source + ":" + song.ID
		if key == ":" || s.rematchSeen[key] || s.rematchRunning == key {
			continue
		}
		s.rematchQ = append(s.rematchQ, rematchJob{key: key, song: song})
		s.rematchSeen[key] = true
		n++
	}
	return n
}

func (s *Server) popRematch() (*util.Song, string, bool) {
	s.rematchMu.Lock()
	defer s.rematchMu.Unlock()
	if len(s.rematchQ) == 0 {
		return nil, "", false
	}
	job := s.rematchQ[0]
	s.rematchQ = s.rematchQ[1:]
	s.rematchRunning = job.key
	return job.song, job.key, true
}

func (s *Server) finishRematch(key string) {
	s.rematchMu.Lock()
	defer s.rematchMu.Unlock()
	if s.rematchRunning == key {
		s.rematchRunning = ""
	}
	delete(s.rematchSeen, key)
}

func (s *Server) rematchStatus() (int, string) {
	s.rematchMu.Lock()
	defer s.rematchMu.Unlock()
	return len(s.rematchQ), s.rematchRunning
}

func (s *Server) promoteLoop() {
	s.promoteDueTrials()
	ticker := time.NewTicker(promoteEvery)
	defer ticker.Stop()
	for {
		select {
		case <-s.bgCtx.Done():
			return
		case <-ticker.C:
			s.promoteDueTrials()
		}
	}
}

// PromoteDueTrials turns due trials into confirmed maps when auto-confirm is on.
func (s *Server) PromoteDueTrials() { s.promoteDueTrials() }

func (s *Server) promoteDueTrials() {
	cfg := s.cfg.Get()
	if !cfg.AutoConfirm {
		return
	}
	hours := cfg.AutoConfirmHours
	if hours < 1 {
		hours = 24
	}
	deadline := s.now().Unix() - int64(hours)*3600
	trials, err := s.db.ListSourceMapTrials()
	if err != nil {
		log.Printf("trial promote: %v", err)
		return
	}
	for _, tr := range trials {
		if tr.CreatedAt > deadline {
			continue
		}
		if err := s.db.UpsertSourceMap(tr.FromSong, tr.ToSong, store.ActorSystem); err != nil {
			log.Printf("trial promote %s: %v", tr.FromKey, err)
		}
	}
}

func (s *Server) trialConfirmAt(createdAt int64) int64 {
	cfg := s.cfg.Get()
	if !cfg.AutoConfirm || cfg.AutoConfirmHours < 1 {
		return 0
	}
	return createdAt + int64(cfg.AutoConfirmHours)*3600
}
