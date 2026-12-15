package api

import (
	"context"
	"fmt"
	"sort"

	"github.com/yaw0110/opentone/sidecar/internal/rank"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

const (
	// findMaxQueries is how many songs one find_songs call may look for.
	findMaxQueries = 20
	// findParallel bounds the queries searched at once. Each query already
	// fans out to every enabled platform, so 4 × platforms requests at most.
	findParallel = 4
	// findAlts: alternatives per query besides the best match.
	findAlts = 2
	// findMatch: rank.TitleSimilarity at or above it counts as the song asked
	// for. Below it the best row is still given, flagged unsure.
	findMatch = 0.6
	// findQueryRunes clips a query; nobody types a 60-character song title.
	findQueryRunes = 60
	// findExact: similarity at or above it (the title, or title and artist,
	// as asked) plus a version that fits the preference is an exact match.
	findExact = 0.95
)

// How sure find_songs is of its pick, for the model.
const (
	matchExact  = "exact"  // the title (and the artist, if named) as asked, a version that fits prefer
	matchClose  = "close"  // the same song, but the title/artist differ a little or the version is a second choice
	matchUnsure = "unsure" // the title does not match; check or ask again
)

func (s *Server) findTool() tools.Tool {
	queries := map[string]any{
		"type":        "array",
		"description": "要找的歌，每条是「歌名 歌手」这样的关键词，例如「晴天 周杰伦」。1–20 条。",
		"items":       map[string]any{"type": "string"},
		"minItems":    1,
		"maxItems":    findMaxQueries,
	}
	return tools.Tool{Risk: tools.RiskRead, OpenWorld: true, Name: "find_songs",
		Description: "一次找齐多首已知歌名的歌（1–20 条，每条「歌名 歌手」）。已经想好要哪些歌时用它，不要逐首调用 search_songs。每条返回最匹配的 1 首（song，含专辑 album）和最多 2 个备选（alternatives），都带 song_ref；没找到的条目标 not_found。match 表示把握：exact（歌名、歌手都对上，版本符合偏好）、close（同一首歌，写法或版本略有出入）、unsure（歌名对不上，请换个写法或用 search_songs 核对）。结果已按歌手与录音室版本挑选，exact / close 无需再用 search_songs 或 search_albums 核对，直接使用。prefer 默认 studio：原唱录音室版优先，现场、DJ、翻唱、伴奏、片段排后；用户要现场版时用 live，any 不调整。playable 只在不可播放时出现（false）。",
		Schema: objSchema([]string{"queries"}, map[string]any{
			"queries": queries,
			"prefer": map[string]any{
				"type":        "string",
				"description": "版本偏好，默认 studio",
				"enum":        []string{rank.PreferStudio, rank.PreferLive, rank.PreferAny},
			},
		}),
		Call: s.toolFindSongs}
}

// findPick is one query's answer before it is shaped for the model and the interface.
type findPick struct {
	query  string
	best   *util.Song
	alts   []util.Song
	unsure bool
	match  string // matchExact / matchClose / matchUnsure when best is set
	failed bool   // every platform failed for this query
}

func (s *Server) toolFindSongs(ctx context.Context, args map[string]any) (any, error) {
	queries, err := argStringList(args, "queries")
	if err != nil {
		return nil, err
	}
	switch {
	case len(queries) == 0:
		return nil, errArgs("请提供要找的歌 queries")
	case len(queries) > findMaxQueries:
		return nil, tools.New(tools.CodeTooMany, fmt.Sprintf("一次最多找 %d 首", findMaxQueries), "分几次调用")
	}
	for i, q := range queries {
		queries[i] = clipRunes(q, findQueryRunes)
	}
	prefer := argString(args, "prefer")
	if prefer == "" {
		prefer = rank.PreferStudio
	}
	if !rank.ValidPrefer(prefer) {
		return nil, errArgs("prefer 只能是 studio、live 或 any")
	}
	platforms := s.enabledByPriority()
	if len(platforms) == 0 {
		return nil, tools.New(tools.CodeUnsupported, "没有已启用的平台", "")
	}

	picks := make([]findPick, len(queries))
	sem := make(chan struct{}, findParallel)
	done := make(chan struct{}, len(queries))
	for i, q := range queries {
		go func() {
			defer func() { done <- struct{}{} }()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				picks[i] = findPick{query: q, failed: true}
				return
			}
			defer func() { <-sem }()
			picks[i] = s.findOne(ctx, q, prefer, platforms)
		}()
	}
	for range queries {
		<-done
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	failed := 0
	for _, p := range picks {
		if p.failed {
			failed++
		}
	}
	if failed == len(picks) {
		return nil, tools.New(tools.CodeUpstream, "搜索失败：平台暂时无法访问", "请稍后重试")
	}
	return s.shapeFind(prefer, picks), nil
}

// findOne searches one query on every enabled platform and picks the best
// version for the preference. Platform order, filter rules, the blacklist and
// ranking are the ones search_songs uses (searchRanked + rankView).
func (s *Server) findOne(ctx context.Context, q, prefer string, platforms []string) findPick {
	results, terr := s.searchRanked(ctx, "find_songs", q, platforms)
	if terr != nil {
		return findPick{query: q, failed: true}
	}
	groups := rankedGroups(results, s.rankView(results, q))
	return pickFound(q, prefer, groups)
}

// pickFound is the rule of find_songs, kept pure for tests:
//  1. inside each merge group, playable versions first (pickVersions), then
//     rank.ByPreference (studio: live / DJ / 翻唱 / 伴奏 / 片段 … go last);
//  2. groups whose head matches the query (TitleSimilarity ≥ findMatch) come
//     before the rest; then, when the query names an artist, groups by that
//     artist (a cover upload by someone else goes after the original); then by
//     how well the head fits the preference — all stable, so the search rank
//     decides ties;
//  3. best = first group's head; alternatives = heads of the next matching
//     groups (other recordings), then the best group's other versions.
func pickFound(q, prefer string, groups [][]util.Song) findPick {
	out := findPick{query: q}
	if len(groups) == 0 {
		return out
	}
	type cand struct {
		versions []util.Song
		match    bool
		artist   bool
		pref     float64
	}
	cands := make([]cand, 0, len(groups))
	for _, g := range groups {
		vs := rank.ByPreference(q, prefer, pickVersions(g, len(g)))
		cands = append(cands, cand{
			versions: vs,
			match:    rank.TitleSimilarity(q, vs[0]) >= findMatch,
			artist:   rank.ArtistInQuery(q, vs[0]),
			pref:     rank.PreferenceScore(q, prefer, vs[0]),
		})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].match != cands[j].match {
			return cands[i].match
		}
		if cands[i].artist != cands[j].artist {
			return cands[i].artist
		}
		return cands[i].pref > cands[j].pref
	})
	best := cands[0].versions[0]
	out.best = &best
	out.unsure = !cands[0].match
	out.match = matchLevel(q, prefer, best, cands[0].match)
	for _, c := range cands[1:] {
		if len(out.alts) >= findAlts || !c.match {
			break
		}
		out.alts = append(out.alts, c.versions[0])
	}
	for _, v := range cands[0].versions[1:] {
		if len(out.alts) >= findAlts {
			break
		}
		out.alts = append(out.alts, v)
	}
	return out
}

// matchLevel: unsure when the title does not match; exact when the title (and
// the artist, if the query names one) is as asked and the version fits the
// preference fully (studio: the original; live: a live recording); else close.
func matchLevel(q, prefer string, best util.Song, matched bool) string {
	if !matched {
		return matchUnsure
	}
	if rank.TitleSimilarity(q, best) >= findExact && (prefer == rank.PreferAny || rank.PreferenceScore(q, prefer, best) >= 1) {
		return matchExact
	}
	return matchClose
}

// findUIRow is one row of the interface's table: what was asked → what was found.
type findUIRow struct {
	Query        string      `json:"query"`
	SongRef      string      `json:"song_ref,omitempty"`
	Song         *util.Song  `json:"song,omitempty"`
	Alternatives []findUIAlt `json:"alternatives,omitempty"`
	NotFound     bool        `json:"not_found,omitempty"`
	Unsure       bool        `json:"unsure,omitempty"`
	Match        string      `json:"match,omitempty"`
	Failed       bool        `json:"failed,omitempty"`
}

type findUIAlt struct {
	SongRef string    `json:"song_ref"`
	Song    util.Song `json:"song"`
}

type findModelRow struct {
	Query string    `json:"query"`
	Song  *slimSong `json:"song,omitempty"`
	// Match is exact / close / unsure for a found row (replaces D1's unsure flag).
	Match        string     `json:"match,omitempty"`
	Alternatives []slimSong `json:"alternatives,omitempty"`
	NotFound     bool       `json:"not_found,omitempty"`
	Reason       string     `json:"reason,omitempty"`
}

func (s *Server) shapeFind(prefer string, picks []findPick) tools.Shown {
	modelRows := make([]findModelRow, 0, len(picks))
	uiRows := make([]findUIRow, 0, len(picks))
	found := 0
	for _, p := range picks {
		mr := findModelRow{Query: p.query}
		ur := findUIRow{Query: p.query}
		switch {
		case p.failed:
			mr.NotFound, mr.Reason = true, "平台暂时无法访问"
			ur.NotFound, ur.Failed = true, true
		case p.best == nil:
			mr.NotFound = true
			ur.NotFound = true
		default:
			found++
			bound, song := s.bindFull(*p.best)
			slim := slimOf(bound)
			mr.Song, mr.Match = &slim, p.match
			ur.SongRef, ur.Song, ur.Unsure, ur.Match = bound.Ref, &song, p.unsure, p.match
			for _, a := range p.alts {
				ab, as := s.bindFull(a)
				mr.Alternatives = append(mr.Alternatives, slimOf(ab))
				ur.Alternatives = append(ur.Alternatives, findUIAlt{SongRef: ab.Ref, Song: as})
			}
		}
		modelRows = append(modelRows, mr)
		uiRows = append(uiRows, ur)
	}
	missing := len(picks) - found
	model := map[string]any{"results": modelRows, "found": found, "not_found": missing}
	if missing > 0 {
		model["note"] = "not_found 的条目可换个写法（歌名或歌手）再找，或用 search_songs 探索"
	}
	ui := map[string]any{"prefer": prefer, "results": uiRows, "found": found, "not_found": missing}
	return tools.Shown{Model: model, UI: ui}
}

// bindFull issues the song_ref and returns the normalized song the interface draws.
func (s *Server) bindFull(song util.Song) (mcpSong, util.Song) {
	song.Normalize()
	return s.bindSong(song), song
}
