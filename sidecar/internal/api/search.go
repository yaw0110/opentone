package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/rank"
	"github.com/yaw0110/opentone/sidecar/internal/rules"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

type searchResult struct {
	Platform string      `json:"platform"`
	Songs    []util.Song `json:"songs"`
	HasMore  bool        `json:"hasMore"`
	Error    string      `json:"error"`
	Ms       int64       `json:"ms"`
	// Rank is set on the way out (not cached). Cumulative for a stream line;
	// omitted on non-stream rows, which carry it once at the top level.
	Rank     *rank.View `json:"rank,omitempty"`
	RuleHits []string   `json:"ruleHits,omitempty"`
}

type searchResponse struct {
	Results []searchResult `json:"results"`
	Rank    rank.View      `json:"rank"`
}

const searchTimeout = 12 * time.Second

// A client asking for thousands of pages would fan out that many upstream searches.
const maxSearchPages = 50

// searchOne searches one platform. Successful pages are cached for 5 minutes.
func (s *Server) searchOne(ctx context.Context, id, q string, page, pageSize int) searchResult {
	start := time.Now()
	res := searchResult{Platform: id, Songs: []util.Song{}}
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%d", id, q, page, pageSize)
	if hit, ok := s.searchCache.Get(key); ok {
		hit.Ms = time.Since(start).Milliseconds()
		return hit
	}
	p, ok := s.providers.Get(id)
	if !ok {
		res.Error = "unknown platform"
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	songs, hasMore, err := p.Search(ctx, q, page, pageSize)
	res.Ms = time.Since(start).Milliseconds()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		res.Error = "timeout"
	case err != nil:
		res.Error = err.Error()
	default:
		res.Songs, res.HasMore = util.EnsurePlatform(songs, id), hasMore
		s.searchCache.Set(key, res)
	}
	return res
}

// searchPages concatenates pages 1..n for one platform. hasMore is the last page's.
// A failure on page 1 is the whole result; a later failure keeps the earlier pages.
func (s *Server) searchPages(ctx context.Context, id, q string, n, pageSize int) searchResult {
	if n < 1 {
		n = 1
	}
	if n > maxSearchPages {
		n = maxSearchPages
	}
	if n == 1 {
		return s.searchOne(ctx, id, q, 1, pageSize)
	}
	acc := searchResult{Platform: id, Songs: []util.Song{}}
	for p := 1; p <= n; p++ {
		one := s.searchOne(ctx, id, q, p, pageSize)
		acc.Ms += one.Ms
		if one.Error != "" {
			if p == 1 {
				return one
			}
			acc.HasMore = false
			return acc
		}
		acc.Songs = append(acc.Songs, one.Songs...)
		acc.HasMore = one.HasMore
		if !one.HasMore {
			break
		}
	}
	return acc
}

// searchPlatform is one platform's answer after filter rules and the blacklist.
// pageCounts selects a multi-page fetch; everything else is a single page.
func (s *Server) searchPlatform(ctx context.Context, id, q string, page, pageSize int, pageCounts map[string]int, eng rules.Engine) searchResult {
	var res searchResult
	if n, ok := pageCounts[id]; ok {
		res = s.searchPages(ctx, id, q, n, pageSize)
	} else {
		res = s.searchOne(ctx, id, q, page, pageSize)
	}
	res.Songs, res.RuleHits = applySearchRules(res.Songs, eng, q)
	if res.Songs == nil {
		res.Songs = []util.Song{}
	}
	return res
}

type searchSlot struct {
	idx int
	res searchResult
}

// searchAll waits for every platform. /api/search (non-stream) and MCP search share it.
func (s *Server) searchAll(ctx context.Context, q string, platforms []string, page, pageSize int, pageCounts map[string]int) []searchResult {
	eng := s.engine()
	results := make([]searchResult, len(platforms))
	if len(platforms) == 0 {
		return results
	}
	ch := make(chan searchSlot, len(platforms))
	for i, id := range platforms {
		go func() {
			ch <- searchSlot{i, s.searchPlatform(ctx, id, q, page, pageSize, pageCounts, eng)}
		}()
	}
	for range platforms {
		sl := <-ch
		results[sl.idx] = sl.res
	}
	return results
}

// rankView ranks every successful row in the order they are given.
func (s *Server) rankView(rows []searchResult, q string) rank.View {
	lists := make([][]util.Song, 0, len(rows))
	plats := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Error != "" {
			continue
		}
		songs := row.Songs
		if songs == nil {
			songs = []util.Song{}
		}
		lists = append(lists, songs)
		plats = append(plats, row.Platform)
	}
	demoted := map[string]bool{}
	for _, row := range rows {
		for _, k := range row.RuleHits {
			demoted[k] = true
		}
	}
	return rank.OrderRefs(lists, plats, q, s.platformOrder(), demoted)
}

// handleSearch fans out to the requested platforms. Default: one JSON object once all have
// answered. With stream=1: NDJSON, one searchResult line per platform as it answers, then
// {"done":true}. Each line's rank covers the successful platforms that have arrived so far.
// pages=netease:2,kuwo:3 asks for the first N pages of that platform (concatenated); platforms
// not listed use page as a single page (default 1).
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	if q == "" {
		http.Error(w, "missing q", 400)
		return
	}
	page, _ := strconv.Atoi(query.Get("page"))
	pageSize, _ := strconv.Atoi(query.Get("pageSize"))
	if pageSize <= 0 {
		pageSize, _ = strconv.Atoi(query.Get("limit")) // older clients
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 30
	}
	pageSize = min(pageSize, 50)
	pageCounts := parsePages(query.Get("pages"))
	platforms := parsePlatforms(query.Get("platforms"))
	if len(platforms) == 0 {
		for _, p := range s.providers.All() {
			platforms = append(platforms, p.ID())
		}
	}

	// Applied to each answer on its way out, after the cache, so a rule change shows at once.
	if query.Get("stream") == "1" {
		eng := s.engine()
		ch := make(chan searchSlot, len(platforms))
		for i, id := range platforms {
			go func() {
				ch <- searchSlot{i, s.searchPlatform(r.Context(), id, q, page, pageSize, pageCounts, eng)}
			}()
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		flusher, _ := w.(http.Flusher)
		enc := json.NewEncoder(w)
		arrived := make([]searchResult, 0, len(platforms))
		for range platforms {
			sl := <-ch
			if sl.res.Error == "" {
				arrived = append(arrived, sl.res)
			}
			view := s.rankView(arrived, q)
			sl.res.Rank = &view
			_ = enc.Encode(sl.res)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_ = enc.Encode(map[string]bool{"done": true})
		return
	}
	results := s.searchAll(r.Context(), q, platforms, page, pageSize, pageCounts)
	writeJSON(w, 200, searchResponse{Results: results, Rank: s.rankView(results, q)})
}

func (s *Server) handleRankWeights(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, rank.Weights)
}

func (s *Server) handleMatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	var body struct {
		Song    json.RawMessage `json:"song"`
		Exclude []string        `json:"exclude"`
		Refresh bool            `json:"refresh"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	song, err := util.DecodeSongJSON(body.Song)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	// Cached raw matches; unplayable rows, the blacklist, and platform priority are applied
	// on the way out — the same ordering /api/substitute uses to pick automatically.
	all, at, err := s.cachedMatch(r.Context(), song, body.Exclude, body.Refresh, false)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, map[string]any{"candidates": s.presentCandidates(all, song.Name), "matchedAt": at})
}

func parsePlatforms(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePages(raw string) map[string]int {
	out := map[string]int{}
	for _, part := range strings.Split(raw, ",") {
		id, nstr, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok {
			continue
		}
		id = strings.TrimSpace(id)
		n, err := strconv.Atoi(strings.TrimSpace(nstr))
		if id == "" || err != nil || n < 1 {
			continue
		}
		if n > maxSearchPages {
			n = maxSearchPages
		}
		out[id] = n
	}
	return out
}
