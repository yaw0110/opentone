package api

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/rank"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/transcode"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

const mcpSongCap = 100

// Upstream page size matches /api/search's default, so MCP ranking sees the same pool.
const mcpSearchPage = 30

// A merged group can hold dozens of versions. Agents only need the recommended few.
const mcpVersionCap = 6

type mcpSong struct {
	Ref      string `json:"song_ref"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
	Platform string `json:"platform"`
	Playable bool   `json:"playable"`
	Vip      bool   `json:"vip"`
}

type mcpGroup struct {
	Name          string           `json:"name"`
	Artist        string           `json:"artist"`
	Album         string           `json:"album"`
	Duration      int              `json:"duration"`
	Versions      []map[string]any `json:"versions"`
	VersionsTotal int              `json:"versions_total"`
	Note          string           `json:"note,omitempty"`
}

// readTools are the read-only tools. Write and download tiers live in
// mcp_agent.go and mcp_download.go; tools_http.go registers all three.
func (s *Server) readTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskRead, OpenWorld: true, Name: "search_songs",
			Description: "按关键词探索性地搜索已启用的平台（不确定要哪首、想看某歌手有哪些歌时用）。已经知道歌名时用 find_songs 一次找齐，不要逐首调用本工具。返回按相关度合并后的分组。versions 已按 OpenTone 的排序给出，第一个最推荐；最多 3 个，可播放的在前，playable 只在不可播放时出现（false）。与分组主字段相同或为空的歌名、歌手、专辑、时长会省略；versions_total 只在版本被截断时出现。song_ref 用于其它工具，不要编造。",
			Schema: objSchema([]string{"query"}, map[string]any{
				"query": strProp("歌名或歌手关键词"),
				"limit": intProp("返回的分组数量，默认 5，最大 30"),
			}),
			Call: s.toolSearch},
		s.findTool(),
		{Risk: tools.RiskRead, OpenWorld: false, Name: "list_platforms",
			Description: "列出当前已启用的音乐平台及其能力（搜索、榜单、歌单、专辑、歌词）。",
			Schema:      emptySchema(), Call: s.toolPlatforms},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "list_toplists",
			Description: "列出一个平台的排行榜。platform 可省略，省略时用已启用平台里优先级最高且支持榜单的那个，结果里会写明是哪个平台。",
			Schema:      objSchema(nil, map[string]any{"platform": strProp("平台（音源）id，见 list_platforms。可省略")}),
			Call:        s.toolToplists},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "get_toplist_songs",
			Description: "获取一张榜单里的歌，每首带 song_ref。id 来自 list_toplists。超过 100 首只返回前 100 并注明总数。",
			Schema: objSchema([]string{"id"}, map[string]any{
				"platform": strProp("平台 id，可省略"),
				"id":       strProp("榜单 id"),
			}),
			Call: s.toolToplistSongs},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "search_playlists",
			Description: "在歌单广场按关键词搜索歌单。platform 可省略，省略时用已启用平台里优先级最高且支持歌单搜索的那个。",
			Schema: objSchema([]string{"query"}, map[string]any{
				"query":    strProp("歌单关键词"),
				"platform": strProp("平台 id，可省略"),
			}),
			Call: s.toolSearchPlaylists},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "get_playlist_songs",
			Description: "获取一张平台歌单里的歌，每首带 song_ref。id 来自 search_playlists。超过 100 首只返回前 100 并注明总数。",
			Schema: objSchema([]string{"id"}, map[string]any{
				"platform": strProp("平台 id，可省略"),
				"id":       strProp("歌单 id"),
			}),
			Call: s.toolPlaylistSongs},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "search_albums",
			Description: "按关键词搜索专辑。platform 可省略，省略时用已启用平台里优先级最高且支持专辑的那个。",
			Schema: objSchema([]string{"query"}, map[string]any{
				"query":    strProp("专辑或歌手关键词"),
				"platform": strProp("平台 id，可省略"),
			}),
			Call: s.toolSearchAlbums},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "get_album_songs",
			Description: "获取一张专辑里的歌，每首带 song_ref。id 来自 search_albums。超过 100 首只返回前 100 并注明总数。",
			Schema: objSchema([]string{"id"}, map[string]any{
				"platform": strProp("平台 id，可省略"),
				"id":       strProp("专辑 id"),
			}),
			Call: s.toolAlbumSongs},
		{Risk: tools.RiskRead, OpenWorld: true, Name: "get_lyrics",
			Description: "用 search_songs 返回的 song_ref 取歌词纯文本（已去掉 LRC 时间轴）。song_ref 过期时请重新搜索。",
			Schema: objSchema([]string{"song_ref"}, map[string]any{
				"song_ref": strProp("search_songs 返回的 song_ref"),
			}),
			Call: s.toolLyrics},
		{Risk: tools.RiskRead, OpenWorld: false, Name: "list_my_playlists",
			Description: "列出用户在 OpenTone 里的歌单（只有名字和歌曲数，不含歌曲）。",
			Schema:      emptySchema(), Call: s.toolMyPlaylists},
		{Risk: tools.RiskRead, OpenWorld: false, Name: "get_my_playlist",
			Description: "读取用户的一张歌单，每首带 song_ref。返回 sort（default/added/name/artist/duration，与界面排序方式一致）；非 default 时歌曲按该方式排序后返回。playlist_id 来自 list_my_playlists。超过 100 首只返回前 100 并注明总数。",
			Schema:      objSchema([]string{"playlist_id"}, map[string]any{"playlist_id": strProp("歌单 id，来自 list_my_playlists")}),
			Call:        s.toolMyPlaylist},
		{Risk: tools.RiskRead, OpenWorld: false, Name: "get_recent_plays",
			Description: "最近播放过的歌，每首带 song_ref。默认 20 条。",
			Schema:      objSchema(nil, map[string]any{"limit": intProp("条数，默认 20，最大 100")}),
			Call:        s.toolRecent},
		{Risk: tools.RiskRead, OpenWorld: false, Name: "list_downloads",
			Description: "下载任务和进度。status 可省略，或为 queued、running、done、error。只返回文件名，不返回本机目录。",
			Schema: objSchema(nil, map[string]any{
				"status": map[string]any{
					"type":        "string",
					"description": "按状态过滤，可省略",
					"enum":        []string{"queued", "running", "done", "error"},
				},
			}),
			Call: s.toolDownloads},
	}
}

// mcpToolList is tools/list: the registry's view for source mcp, with
// annotations derived from Risk (read → readOnlyHint, destructive → destructiveHint).
// A request from a UI-capable session (ui, read from that request's header) also gets
// _meta.ui.resourceUri on the tools of the card's catalog, and those tools' descriptions say the
// card is drawn in the conversation (tools_http.go:toolDescriptionFor); to every other client the
// list is exactly what it was before MCP Apps.
// 每个工具还带手写的 outputSchema（B4），说明 tools/call 返回什么。
func (s *Server) mcpToolList(ui bool) []map[string]any {
	list := s.toolReg.Visible(tools.Caller{Source: tools.SourceMCP})
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		ann := map[string]any{
			"readOnlyHint":  t.ReadOnly(),
			"openWorldHint": t.OpenWorld,
		}
		if !t.ReadOnly() {
			ann["destructiveHint"] = t.Destructive()
		}
		row := map[string]any{
			"name":        t.Name,
			"description": toolDescriptionFor(t.Name, t.Description, ui),
			"inputSchema": t.Schema,
			"annotations": ann,
		}
		if ui && uiCatalogTools[t.Name] {
			row["_meta"] = uiToolMeta()
		}
		if schema := s.mcpOutputSchema(t, ui); schema != nil {
			row["outputSchema"] = schema
		}
		out = append(out, row)
	}
	return out
}

func emptySchema() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false}
}

func objSchema(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

func argInt(args map[string]any, key string, def int) int {
	if args == nil {
		return def
	}
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return def
	}
}

// searchSongsDefault is search_songs' default group count for the model. The
// interface still gets at least searchSongsUIMin groups (its card is unchanged).
const (
	searchSongsDefault = 5
	searchSongsUIMin   = 10
)

func (s *Server) toolSearch(ctx context.Context, args map[string]any) (any, error) {
	q := argString(args, "query")
	if q == "" {
		return nil, errArgs("请提供搜索词 query")
	}
	limit := argInt(args, "limit", searchSongsDefault)
	if limit < 1 {
		limit = searchSongsDefault
	}
	if limit > 30 {
		limit = 30
	}
	platforms := s.enabledByPriority()
	if len(platforms) == 0 {
		return nil, tools.New(tools.CodeUnsupported, "没有已启用的平台", "")
	}
	results, terr := s.searchRanked(ctx, "search_songs", q, platforms)
	if terr != nil {
		return nil, terr
	}
	all := rankedGroups(results, s.rankView(results, q))
	total := len(all)

	modelGroups := all
	if len(modelGroups) > limit {
		modelGroups = modelGroups[:limit]
	}
	model := map[string]any{"songs": s.slimGroups(modelGroups)}
	if total > limit {
		model["total"] = total
		model["note"] = fmt.Sprintf("共 %d 组，这里只返回前 %d 组", total, limit)
	}

	uiLimit := max(limit, searchSongsUIMin)
	uiGroups := all
	if len(uiGroups) > uiLimit {
		uiGroups = uiGroups[:uiLimit]
	}
	ui := map[string]any{"songs": s.groupRank(uiGroups)}
	if total > uiLimit {
		ui["total"] = total
		ui["note"] = fmt.Sprintf("共 %d 组，这里只返回前 %d 组", total, uiLimit)
	}
	return tools.Shown{Model: model, UI: ui}, nil
}

// searchRanked searches every enabled platform for q. It fails only when every platform failed.
func (s *Server) searchRanked(ctx context.Context, tool, q string, platforms []string) ([]searchResult, *tools.ToolError) {
	results := s.searchAll(ctx, q, platforms, 1, mcpSearchPage, nil)
	var failed []string
	okN := 0
	for _, row := range results {
		if row.Error != "" {
			name := row.Platform
			if p, ok := s.providers.Get(row.Platform); ok {
				name = p.Name()
			}
			failed = append(failed, name)
			log.Printf("tool %s: %s: %s", tool, row.Platform, row.Error)
			continue
		}
		okN++
	}
	if okN == 0 && len(failed) > 0 {
		return nil, tools.New(tools.CodeUpstream, "搜索失败："+strings.Join(failed, "、")+"暂时无法访问", "请稍后重试")
	}
	return results, nil
}

// rankedGroups turns a rank view into merge groups of songs, in rank order.
// Each group's first song is the group's primary.
func rankedGroups(results []searchResult, view rank.View) [][]util.Song {
	by := map[string][]util.Song{}
	for _, row := range results {
		if row.Error != "" {
			continue
		}
		by[row.Platform] = row.Songs
	}
	groups := make([][]util.Song, 0, len(view.Groups))
	for _, g := range view.Groups {
		var songs []util.Song
		for _, idx := range g {
			if idx < 0 || idx >= len(view.Order) {
				continue
			}
			ref := view.Order[idx]
			list := by[ref.Platform]
			if ref.Index < 0 || ref.Index >= len(list) {
				continue
			}
			songs = append(songs, list[ref.Index])
		}
		if len(songs) > 0 {
			groups = append(groups, songs)
		}
	}
	return groups
}

// groupRank is the interface's search shape (before D1 also the model's): up to
// mcpVersionCap versions per group, fields equal to the group's omitted.
func (s *Server) groupRank(all [][]util.Song) []mcpGroup {
	groups := make([]mcpGroup, 0, len(all))
	for _, songs := range all {
		head := songs[0]
		picked := pickVersions(songs, mcpVersionCap)
		versions := make([]map[string]any, len(picked))
		for i, song := range picked {
			versions[i] = mcpVersionFields(head, s.bindSong(song))
		}
		group := mcpGroup{
			Name: head.Name, Artist: head.Artist, Album: head.Album, Duration: head.Duration,
			Versions: versions, VersionsTotal: len(songs),
		}
		if left := len(songs) - len(picked); left > 0 {
			group.Note = fmt.Sprintf("还有 %d 个版本未列出，可用更具体的关键词或调整 limit 再搜。", left)
		}
		groups = append(groups, group)
	}
	return groups
}

// pickVersions keeps playable rows in rank order, then fills toward cap with the rest.
func pickVersions(songs []util.Song, cap int) []util.Song {
	out := make([]util.Song, 0, cap)
	for _, song := range songs {
		if song.Playable && len(out) < cap {
			out = append(out, song)
		}
	}
	for _, song := range songs {
		if !song.Playable && len(out) < cap {
			out = append(out, song)
		}
	}
	return out
}

// mcpVersionFields repeats name, artist, album, or duration only when it differs from the group.
// Empty album and zero duration still count as different.
func mcpVersionFields(head util.Song, slim mcpSong) map[string]any {
	m := map[string]any{
		"song_ref": slim.Ref,
		"platform": slim.Platform,
		"playable": slim.Playable,
		"vip":      slim.Vip,
	}
	if slim.Name != head.Name {
		m["name"] = slim.Name
	}
	if slim.Artist != head.Artist {
		m["artist"] = slim.Artist
	}
	if slim.Album != head.Album {
		m["album"] = slim.Album
	}
	if slim.Duration != head.Duration {
		m["duration"] = slim.Duration
	}
	return m
}

func (s *Server) toolPlatforms(context.Context, map[string]any) (any, error) {
	byID := map[string]provider.Info{}
	for _, info := range s.providers.Infos() {
		byID[info.ID] = info
	}
	out := make([]map[string]any, 0)
	for _, id := range s.enabledByPriority() {
		info, ok := byID[id]
		if !ok {
			continue
		}
		out = append(out, map[string]any{"id": info.ID, "name": info.Name, "caps": info.Caps})
	}
	return map[string]any{"platforms": out}, nil
}

func (s *Server) pickPlatform(has func(provider.Caps) bool, requested, what string) (provider.Provider, error) {
	if requested != "" {
		p, ok := s.providers.Get(requested)
		if !ok {
			return nil, tools.New(tools.CodeNotFound, "未知平台 "+requested, "")
		}
		if !has(p.Caps()) {
			return nil, tools.New(tools.CodeUnsupported, fmt.Sprintf("平台 %s 不支持%s", p.Name(), what), "")
		}
		return p, nil
	}
	for _, id := range s.enabledByPriority() {
		p, ok := s.providers.Get(id)
		if ok && has(p.Caps()) {
			return p, nil
		}
	}
	return nil, tools.New(tools.CodeUnsupported, "没有已启用的平台支持"+what, "")
}

func catalogPageKey(name, platform string, parts ...string) string {
	key := name + ":" + platform + ":1"
	for _, p := range parts {
		key += ":" + p
	}
	return key
}

func (s *Server) toolToplists(_ context.Context, args map[string]any) (any, error) {
	p, err := s.pickPlatform(func(c provider.Caps) bool { return c.Toplist }, argString(args, "platform"), "榜单")
	if err != nil {
		return nil, err
	}
	list, err := catalogCached(s, catalogPageKey("lists", p.ID()), func() ([]model.TopList, error) {
		return p.Toplists()
	})
	if err != nil {
		return nil, catalogErr(p, "榜单", err)
	}
	tops := make([]map[string]any, 0, len(list))
	shown := make([]map[string]any, 0, len(list))
	for _, t := range list {
		row := map[string]any{
			"id": t.ID, "name": t.Name, "trackCount": t.TrackCount, "updateFrequency": t.UpdateFrequency,
		}
		tops = append(tops, row)
		shown = append(shown, withCover(row, t.Cover))
	}
	return tools.Shown{
		Model: map[string]any{"platform": p.ID(), "name": p.Name(), "toplists": tops},
		UI:    map[string]any{"platform": p.ID(), "name": p.Name(), "toplists": shown},
	}, nil
}

// withCover copies a row and adds the cover the interface draws. Models do not
// get covers: they are long URLs that cost context and mean nothing to them.
func withCover(row map[string]any, cover string) map[string]any {
	out := make(map[string]any, len(row)+1)
	for k, v := range row {
		out[k] = v
	}
	if cover != "" {
		out["cover"] = cover
	}
	return out
}

// shownPlaylists is search_playlists / search_albums: slim rows for the model,
// the same rows with covers for the interface.
func shownPlaylists(p provider.Provider, key string, list []provider.Playlist) tools.Shown {
	slim := slimPlaylists(list, p.ID())
	ui := make([]map[string]any, len(slim))
	for i, row := range slim {
		ui[i] = withCover(row, list[i].Cover)
	}
	return tools.Shown{
		Model: map[string]any{"platform": p.ID(), "name": p.Name(), key: slim},
		UI:    map[string]any{"platform": p.ID(), "name": p.Name(), key: ui},
	}
}

func (s *Server) toolToplistSongs(ctx context.Context, args map[string]any) (any, error) {
	id := argString(args, "id")
	if id == "" {
		return nil, errArgs("请提供榜单 id")
	}
	p, err := s.pickPlatform(func(c provider.Caps) bool { return c.Toplist }, argString(args, "platform"), "榜单")
	if err != nil {
		return nil, err
	}
	list, err := catalogCached(s, catalogPageKey("songs", p.ID(), id), func() ([]util.Song, error) {
		l, err := p.ToplistSongs(id)
		return songsOf(p, l, err)
	})
	if err != nil {
		return nil, catalogErr(p, "榜单", err)
	}
	return s.songPage(ctx, p, list, "榜单"), nil
}

func (s *Server) toolSearchPlaylists(_ context.Context, args map[string]any) (any, error) {
	q := argString(args, "query")
	if q == "" {
		return nil, errArgs("请提供搜索词 query")
	}
	p, err := s.pickPlatform(func(c provider.Caps) bool { return c.PlaylistSearch }, argString(args, "platform"), "歌单搜索")
	if err != nil {
		return nil, err
	}
	list, err := catalogCached(s, catalogPageKey("plsearch", p.ID(), q), func() ([]provider.Playlist, error) {
		return p.SearchPlaylists(q)
	})
	if err != nil {
		return nil, catalogErr(p, "歌单搜索", err)
	}
	return shownPlaylists(p, "playlists", list), nil
}

func (s *Server) toolPlaylistSongs(ctx context.Context, args map[string]any) (any, error) {
	return s.catalogSongs(ctx, args, "歌单", func(c provider.Caps) bool { return c.Playlist }, "plsongs",
		func(p provider.Provider, id string) ([]util.Song, error) {
			l, err := p.PlaylistSongs(id)
			return songsOf(p, l, err)
		})
}

func (s *Server) toolSearchAlbums(_ context.Context, args map[string]any) (any, error) {
	q := argString(args, "query")
	if q == "" {
		return nil, errArgs("请提供搜索词 query")
	}
	p, err := s.pickPlatform(func(c provider.Caps) bool { return c.Album }, argString(args, "platform"), "专辑")
	if err != nil {
		return nil, err
	}
	list, err := catalogCached(s, catalogPageKey("albsearch", p.ID(), q), func() ([]provider.Playlist, error) {
		return p.SearchAlbums(q)
	})
	if err != nil {
		return nil, catalogErr(p, "专辑", err)
	}
	return shownPlaylists(p, "albums", list), nil
}

func (s *Server) toolAlbumSongs(ctx context.Context, args map[string]any) (any, error) {
	return s.catalogSongs(ctx, args, "专辑曲目", func(c provider.Caps) bool { return c.Album }, "albsongs",
		func(p provider.Provider, id string) ([]util.Song, error) {
			l, err := p.AlbumSongs(id)
			return songsOf(p, l, err)
		})
}

func (s *Server) catalogSongs(ctx context.Context, args map[string]any, what string, has func(provider.Caps) bool, cacheName string,
	fetch func(provider.Provider, string) ([]util.Song, error)) (any, error) {
	id := argString(args, "id")
	if id == "" {
		return nil, errArgs("请提供" + what + " id")
	}
	p, err := s.pickPlatform(has, argString(args, "platform"), what)
	if err != nil {
		return nil, err
	}
	list, err := catalogCached(s, catalogPageKey(cacheName, p.ID(), id), func() ([]util.Song, error) {
		return fetch(p, id)
	})
	if err != nil {
		return nil, catalogErr(p, what, err)
	}
	return s.songPage(ctx, p, list, what), nil
}

// songPage is one platform page for the caller: the unchanged Shown result for everyone, or a card
// in a UI session whose list is the model's own page (songs are not repeated in the card data).
func (s *Server) songPage(ctx context.Context, p provider.Provider, list []util.Song, cardKind string) any {
	shown := s.mcpSongPage(p, list)
	if !uiClientFrom(ctx) {
		return shown
	}
	model, _ := shown.Model.(map[string]any)
	return s.listCard(model, platformCardTitle(cardKind, p.Name()))
}

func catalogErr(p provider.Provider, what string, err error) error {
	if isUnsupported(err) {
		return tools.New(tools.CodeUnsupported, fmt.Sprintf("平台 %s 不支持%s", p.Name(), what), "")
	}
	return errUpstream("获取"+what, fmt.Errorf("%s: %w", p.ID(), err))
}

// mcpSongPage is a platform toplist / playlist / album: the interface gets up to
// mcpSongCap full rows, the model up to modelSongCap slim ones.
func (s *Server) mcpSongPage(p provider.Provider, songs []util.Song) tools.Shown {
	total := len(songs)
	note := ""
	if total > mcpSongCap {
		songs = songs[:mcpSongCap]
		note = fmt.Sprintf("共 %d 首，这里只返回前 %d 首", total, mcpSongCap)
	}
	out := make([]mcpSong, 0, len(songs))
	for _, song := range songs {
		out = append(out, s.bindSong(song))
	}
	ui := map[string]any{"platform": p.ID(), "name": p.Name(), "songs": out, "total": total}
	if note != "" {
		ui["note"] = note
	}
	model := map[string]any{"platform": p.ID(), "name": p.Name()}
	slimSongPage(model, out, total)
	return tools.Shown{Model: model, UI: ui}
}

func slimPlaylists(list []provider.Playlist, platform string) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, pl := range list {
		plat := pl.Platform
		if plat == "" {
			plat = platform
		}
		out = append(out, map[string]any{
			"id": pl.ID, "name": pl.Name, "creator": pl.Creator, "count": pl.Count, "platform": plat,
		})
	}
	return out
}

func (s *Server) toolLyrics(ctx context.Context, args map[string]any) (any, error) {
	ref := argString(args, "song_ref")
	if ref == "" {
		return nil, errArgs("请提供 song_ref")
	}
	song, ok := s.songRefs.Get(ref)
	if !ok {
		return nil, errRefExpired()
	}
	resp, _, err := s.loadLyrics(ctx, &song)
	if err != nil {
		return nil, errUpstream("获取歌词", err)
	}
	text := ""
	if resp != nil {
		text = transcode.StripLRCTimestamps(resp["lrc"])
	}
	out := map[string]any{"song_ref": ref, "text": text}
	if text == "" {
		out["note"] = "没有歌词"
	}
	return out, nil
}

func (s *Server) toolMyPlaylists(context.Context, map[string]any) (any, error) {
	list, err := s.db.Playlists()
	if err != nil {
		return nil, errInternal("读取歌单", err)
	}
	titles := map[string]string{}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		row := map[string]any{
			"id": p.ID, "name": p.Name, "count": len(p.Songs), "createdAt": p.CreatedAt,
		}
		s.putBy(row, "created_by", p.CreatedBy, titles)
		if p.UpdatedBy != p.CreatedBy {
			s.putBy(row, "updated_by", p.UpdatedBy, titles)
		}
		out = append(out, row)
	}
	return map[string]any{"playlists": out}, nil
}

func (s *Server) toolMyPlaylist(ctx context.Context, args map[string]any) (any, error) {
	id := argString(args, "playlist_id")
	if id == "" {
		return nil, errArgs("请提供歌单 playlist_id")
	}
	list, err := s.db.Playlists()
	if err != nil {
		return nil, errInternal("读取歌单", err)
	}
	for _, p := range list {
		if p.ID != id {
			continue
		}
		total := len(p.Songs)
		display := store.SortSongs(p.Songs, p.Sort)
		raw := display
		note := ""
		if total > mcpSongCap {
			raw = display[:mcpSongCap]
			note = fmt.Sprintf("共 %d 首，这里只返回前 %d 首", total, mcpSongCap)
		}
		authorOf := make(map[string]string, len(p.Songs))
		for i, item := range p.Songs {
			if i < len(p.SongBy) {
				authorOf[string(item)] = p.SongBy[i]
			}
		}
		songs := make([]mcpSong, 0, len(raw))
		authors := make([]string, 0, len(raw))
		for _, item := range raw {
			song, err := util.DecodeSongJSON(item)
			if err != nil {
				continue
			}
			songs = append(songs, s.bindSong(*song))
			authors = append(authors, authorOf[string(item)])
		}
		sortKey := p.Sort
		if sortKey == "" {
			sortKey = "default"
		}
		ui := map[string]any{"id": p.ID, "name": p.Name, "sort": sortKey, "songs": songs, "total": total}
		if note != "" {
			ui["note"] = note
		}
		model := map[string]any{"id": p.ID, "name": p.Name, "sort": sortKey}
		titles := map[string]string{}
		s.putBy(model, "created_by", p.CreatedBy, titles)
		if p.UpdatedBy != p.CreatedBy {
			s.putBy(model, "updated_by", p.UpdatedBy, titles)
		}
		slimSongPage(model, songs, total)
		s.markSongAuthors(model, p.CreatedBy, authors, titles)
		if uiClientFrom(ctx) {
			title := p.Name
			if title == "" {
				title = "歌单"
			}
			return s.listCard(model, title), nil
		}
		return tools.Shown{Model: model, UI: ui}, nil
	}
	return nil, tools.New(tools.CodeNotFound, "没有这个歌单", "")
}

func (s *Server) toolRecent(_ context.Context, args map[string]any) (any, error) {
	limit := argInt(args, "limit", 20)
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	list, err := s.db.RecentPlays(limit)
	if err != nil {
		return nil, errInternal("读取播放记录", err)
	}
	rows := make([]map[string]any, 0, len(list))
	slim := make([]map[string]any, 0, min(len(list), modelSongCap))
	for _, e := range list {
		song, err := util.DecodeSongJSON(e.Song)
		if err != nil {
			continue
		}
		bound := s.bindSong(*song)
		rows = append(rows, map[string]any{
			"song": bound, "playedAt": e.PlayedAt, "plays": e.Plays,
		})
		if len(slim) < modelSongCap {
			slim = append(slim, map[string]any{"song": slimOf(bound), "playedAt": e.PlayedAt, "plays": e.Plays})
		}
	}
	model := map[string]any{"plays": slim}
	if len(rows) > len(slim) {
		model["total"] = len(rows)
		model["note"] = fmt.Sprintf("共 %d 条，这里只返回前 %d 条", len(rows), len(slim))
	}
	return tools.Shown{Model: model, UI: map[string]any{"plays": rows}}, nil
}

func (s *Server) toolDownloads(_ context.Context, args map[string]any) (any, error) {
	// The registry has already checked status against the enum; blank means all.
	status := argString(args, "status")
	out := make([]map[string]any, 0)
	for _, t := range s.downloads.List() {
		if status != "" && string(t.Status) != status {
			continue
		}
		item := map[string]any{
			"id": t.ID, "status": t.Status, "stage": t.Stage, "progress": t.Progress,
			"song": s.bindSong(t.Song),
		}
		if t.Error != "" || t.ErrorCode != "" {
			// Never the raw error: it can carry paths and upstream text.
			item["error"] = downloadErrorText(t.ErrorCode)
		}
		if t.ErrorCode != "" {
			item["errorCode"] = t.ErrorCode
		}
		if t.Format != "" {
			item["format"] = t.Format
		}
		if t.Path != "" {
			item["file"] = filepath.Base(t.Path)
		}
		out = append(out, item)
	}
	return map[string]any{"downloads": out}, nil
}
