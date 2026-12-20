package api

import (
	"sort"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// outputSchemas is tools/list's outputSchema per tool: hand-written (no schema
// library, like inputSchema) and aligned with what tools/call puts in
// structuredContent.
//
// A schema describes a successful call's structuredContent, which is the
// model's face of the result (tools.ForModel). A failed call is an isError
// result whose code lives in _meta (mcp_errors.go), a shape of its own: the spec
// requires structured results to conform to the outputSchema, so the error must
// not go into structuredContent.
//
// Rules every schema keeps:
//   - "type": "object" with explicit properties so a misspelt key can be told
//     apart; "required" lists only what always comes back. A key that only comes
//     sometimes stays in properties but out of "required", and its description
//     carries one of optionalMarks (省略 / 只在 / 才有) saying when it is
//     missing — obj() reads that, so required is not retyped per schema. Extra
//     keys are refused ("additionalProperties": false) unless the object is a
//     window's own answer, which may carry more.
//   - The dialect is JSON Schema 2020-12, so only type/description/enum/items/
//     required/properties/additionalProperties are used: no format, no pattern.
//     That keeps the schemas readable by clients that do not validate.
//
// TestOutputSchemasCoverEveryTool checks every tool has one;
// TestOutputSchemasMatchResults runs the tools (through Example) and checks real
// results against them, so a field added to a result has to be added here too.
type toolSchema struct {
	Schema map[string]any
	// Example is one call the way a model would make it; the test uses it as
	// the call whose result is checked. nil = no example needed.
	Example map[string]any
}

func (s *Server) outputSchemas() map[string]toolSchema {
	out := map[string]toolSchema{}
	add := func(name string, schema, example map[string]any) {
		out[name] = toolSchema{Schema: schema, Example: example}
	}

	playable := withDesc(map[string]any{"type": "boolean"}, "只在不可播放时出现，值为 false")
	// A song as the model gets it (slimSong): empty album, 0 duration and vip are dropped.
	song := obj(false,
		"song_ref", str("歌曲引用，其它工具用它指代这首歌"),
		"name", str("歌名"),
		"artist", str("歌手；没有时省略"),
		"album", str("专辑；没有时省略"),
		"duration", num("时长，秒；未知或 0 时省略"),
		"platform", str("平台（音源）id"),
		"playable", playable,
	)

	add("search_songs", obj(true,
		"songs", arr("按相关度合并后的分组，最推荐的在前；最多 limit 组", obj(true,
			"name", str("组内主版本的歌名"),
			"artist", str("主版本的歌手；没有时省略"),
			"album", str("主版本的专辑；没有时省略"),
			"duration", num("主版本的时长，秒；未知或 0 时省略"),
			"versions", arr("组内的版本，第一个最推荐；最多 3 个", obj(false,
				"song_ref", str("版本引用"),
				"platform", str("平台 id"),
				"playable", playable,
				"name", str("与分组不同时才出现"),
				"artist", str("与分组不同时才出现"),
				"album", str("与分组不同时才出现"),
				"duration", num("与分组不同且不为 0 时才出现，秒"),
			)),
			"versions_total", num("只在版本被截断时出现，没截断时省略"),
		)),
		"total", num("分组总数，只在被截断时出现，没截断时省略"),
		"note", str("被截断时才出现的说明，没截断时省略"),
	), map[string]any{"query": "晴天", "limit": 3})

	add("find_songs", obj(true,
		"results", arr("每个查询一条，顺序与 queries 相同", obj(false,
			"query", str("这一条要找的关键词"),
			"song", objOf(song, "最匹配的一首"),
			"match", oneOf([]string{"exact", "close", "unsure"}, "拿到的把握"),
			"alternatives", arr("最多 2 个其它版本", objOf(song, "另一版")),
			"not_found", flag("没找到时为 true，正常找到时省略"),
			"reason", str("没找到的原因（平台失败时），没有时省略"),
		)),
		"found", num("找到了几条"),
		"not_found", num("没找到几条"),
		"note", str("有没找到的条目时才出现的说明，都有时省略"),
	), map[string]any{"queries": []any{"晴天 周杰伦"}})

	add("list_platforms", obj(true,
		"platforms", arr("已启用的平台", obj(true,
			"id", str("平台 id"),
			"name", str("显示名"),
			"caps", capsShape(),
		)),
	), map[string]any{})

	add("list_toplists", obj(true,
		"platform", str("平台 id"),
		"name", str("平台显示名"),
		"toplists", arr("榜单", obj(true,
			"id", str("榜单 id，get_toplist_songs 用它"),
			"name", str("榜单名"),
			"trackCount", num("歌数"),
			"updateFrequency", str("更新频率"),
		)),
	), map[string]any{})

	// A platform page of songs: toplist, playlist and album share one shape.
	page := obj(true,
		"platform", str("平台 id"),
		"name", str("平台显示名"),
		"songs", arr("歌曲，最多 50 首", song),
		"total", num("这首单 / 专辑 / 榜单一共几首"),
		"note", str("超过 50 首、这里只给前 50 首时才出现的说明，没截断时省略"),
	)
	add("get_toplist_songs", page, map[string]any{"id": "x"})
	add("get_playlist_songs", page, map[string]any{"id": "x"})
	add("get_album_songs", page, map[string]any{"id": "x"})

	playlists := arr("歌单", obj(false,
		"id", str("歌单 id"),
		"name", str("名字"),
		"creator", str("创建者"),
		"count", num("歌曲数；0 时省略"),
		"platform", str("平台 id"),
	))
	add("search_playlists", obj(true,
		"platform", str("平台 id"),
		"name", str("平台显示名"),
		"playlists", playlists,
	), map[string]any{"query": "跑步"})
	add("search_albums", obj(true,
		"platform", str("平台 id"),
		"name", str("平台显示名"),
		"albums", playlists,
	), map[string]any{"query": "叶惠美"})

	add("get_lyrics", obj(true,
		"song_ref", str("歌曲引用"),
		"text", str("歌词纯文本，已去掉时间轴；可能为空"),
		"note", str("没有歌词时才出现的说明，有歌词时省略"),
	), map[string]any{"song_ref": "s_000000000000"})

	withActor := func(base map[string]any) map[string]any {
		return addProps(base,
			"created_by", actor(),
			"created_by_title", title(),
			"updated_by", actor(),
			"updated_by_title", title(),
		)
	}
	add("list_my_playlists", obj(true,
		"playlists", arr("我的歌单", withActor(obj(true,
			"id", str("歌单 id"),
			"name", str("歌单名"),
			"count", num("歌曲数"),
			"createdAt", num("创建时间，unix 毫秒"),
		))),
	), map[string]any{})

	add("get_my_playlist", withActor(obj(true,
		"id", str("歌单 id"),
		"name", str("歌单名"),
		"sort", oneOf([]string{"default", "added", "name", "artist", "duration"}, "界面的排序方式"),
		"songs", arr("歌曲，最多 50 首；与歌单创建者不同的人加的带 added_by", addProps(song,
			"added_by", actor(),
			"added_by_title", title(),
		)),
		"total", num("歌单一共几首"),
		"note", str("超过 50 首、这里只给前 50 首时才出现的说明，没截断时省略"),
	)), map[string]any{"playlist_id": "x"})

	add("get_recent_plays", obj(true,
		"plays", arr("最近播放，最多 50 条", obj(true,
			"song", objOf(song, "歌曲"),
			"playedAt", str("最后一次播放时间，RFC 3339"),
			"plays", num("播放次数"),
		)),
		"total", num("总共几条，只在被截断时出现，没截断时省略"),
		"note", str("被截断时才出现的说明，没截断时省略"),
	), map[string]any{"limit": 5})

	add("list_downloads", obj(true,
		"downloads", arr("下载任务", obj(true,
			"id", str("任务 id"),
			"status", oneOf([]string{"queued", "running", "done", "error"}, "任务状态"),
			"stage", oneOf([]string{"queued", "resolving", "downloading", "converting", "verifying", "done", "error"}, "当前阶段"),
			"progress", map[string]any{"type": "number", "description": "进度 0–100"},
			"song", objOf(song, "歌曲"),
			"error", str("失败时的中文原因；没有失败时省略"),
			"errorCode", str("失败时的错误码，见 app/src/utils/downloadStatus.ts；没有失败时省略"),
			"format", str("成品格式，有结果时才有"),
			"file", str("成品文件名（不含目录）；还没写出成品时省略"),
		)),
	), map[string]any{})

	// The window answers these; it may add fields of its own (the schema says
	// extra keys are allowed) and these are the ones a model can count on.
	window := func(base map[string]any) map[string]any {
		out := addProps(base)
		out["additionalProperties"] = true
		return out
	}
	add("create_playlist", window(obj(true,
		"id", str("新歌单 id"),
		"name", str("实际名称，重名时带编号"),
		"added", num("实际加入几首"),
	)), map[string]any{"name": "测试歌单"})
	add("add_to_playlist", window(obj(true,
		"added", num("实际加入几首"),
		"skipped", num("已有而跳过的几首"),
	)), map[string]any{"playlist_id": "x", "song_refs": []any{"s_000000000000"}})
	add("remove_from_playlist", window(obj(true,
		"removed", num("移除几首"),
	)), map[string]any{"playlist_id": "x", "song_refs": []any{"s_000000000000"}})
	add("reorder_playlist", window(obj(true,
		"count", num("歌单里几首"),
		"note", str("界面用了非默认排序时，提示切回默认顺序才能看到改动，默认排序时省略"),
	)), map[string]any{"playlist_id": "x", "song_refs": []any{"s_000000000000"}})
	add("rename_playlist", window(obj(true,
		"name", str("实际名称，撞名时带编号"),
	)), map[string]any{"playlist_id": "x", "name": "新名字"})
	add("delete_playlist", window(obj(true,
		"deleted", flag("已删除时为 true"),
	)), map[string]any{"playlist_id": "x"})
	add("play", window(obj(true,
		"mode", oneOf([]string{"now", "next", "append"}, "播放方式"),
		"count", num("入队几首"),
		"now_playing", objOf(obj(true,
			"name", str("歌名"),
			"artist", str("歌手"),
			"platform", str("平台 id"),
			"note", str("试用版本、被浏览器的自动播放策略挡住等说明，没有时省略"),
		), "只在 mode 是 now 时正在播的，其它 mode 省略"),
	)), map[string]any{"song_refs": []any{"s_000000000000"}, "mode": "now"})
	add("playback_control", window(obj(true,
		"state", oneOf([]string{"playing", "paused"}, "操作后的播放状态"),
	)), map[string]any{"action": "resume"})
	add("get_now_playing", window(obj(true,
		"song", objOf(nowPlayingSong(), "当前歌曲，没有时省略"),
		"playing", flag("是否在播放"),
		"position_sec", num("播放进度，秒"),
		"queue", arr("队列前 10 首", nowPlayingSong()),
		"queue_total", num("队列一共几首"),
	)), map[string]any{})

	add("download_songs", obj(true,
		"results", arr("每首一行，顺序与 song_refs 相同", obj(true,
			"song_ref", str("歌曲引用"),
			"name", str("歌名；没有时省略"),
			"status", oneOf([]string{"queued", "exists", "mapping_required", "error"}, "这首歌的结果"),
			"id", str("下载任务 id；入队或已存在时才有，失败或需要映射时省略"),
			"message", str("失败或需要映射时的中文说明，正常入队时省略"),
		)),
	), map[string]any{"song_refs": []any{"s_000000000000"}})
	add("retry_download", obj(true,
		"id", str("下载任务 id"),
	), map[string]any{"task_id": "x"})

	add("list_plugins", obj(true,
		"plugins", arr("已安装的插件", pluginShape()),
	), map[string]any{})
	add("inspect_plugin", obj(true,
		"id", str("插件 id"),
		"name", str("名称"),
		"version", str("版本"),
		"kind", oneOf([]string{"install", "upgrade", "reinstall", "downgrade"}, "相对已装版本是安装、升级、重装还是降级"),
		"caps", pluginCaps(),
		"hosts", stringsArr("会访问的网站"),
		"new_hosts", stringsArr("这次新增的网站（所有音源合起来）"),
		"settings", pluginSettings(),
		"size", num("源码字节数"),
		"old_version", str("已装版本，首次安装时省略"),
		"sources", arr("这个插件带的音源，每个有自己的网站、能力与设置", obj(true,
			"id", str("音源 id"), "name", str("名称"), "hosts", stringsArr("会访问的网站"),
			"new_hosts", stringsArr("这个音源新增的网站"), "caps", pluginCaps(), "settings", pluginSettings(),
		)),
		"added_sources", arr("升级时新增的音源", pluginSourceRefShape()),
		"removed_sources", arr("升级时移除的音源（它们的设置与 ot.store 会清掉）", pluginSourceRefShape()),
		"takeover", arr("会被这个插件接管的已单独安装的单音源插件（设置保留）", pluginSourceRefShape()),
	), map[string]any{"code": examplePluginSource})
	add("install_plugin", obj(true,
		"installed", addProps(pluginShape(), "kind", str("安装类型")),
	), map[string]any{"code": examplePluginSource})
	add("set_plugin_enabled", obj(true,
		"plugin", pluginShape(),
	), map[string]any{"plugin_id": "x", "enabled": true})
	add("uninstall_plugin", obj(true,
		"uninstalled", str("卸载的插件 id"),
		"message", str("一句回执"),
	), map[string]any{"plugin_id": "x"})

	add("present_songs", obj(true,
		"shown", num("展示了几首"),
		"message", str("给用户看的一句回执"),
		"suggested_actions", num("展示了几个建议操作，没有时省略"),
		"dropped_actions", stringsArr("[mcp] 开关隐去了哪些建议操作（如 [\"download\"]），没有时省略"),
	), map[string]any{"song_refs": []any{"s_000000000000"}})

	// In-app conversation only: the in-app runtime calls these directly, but
	// tools/list still describes them for the assistant.
	add("show_songs", obj(true,
		"shown", num("展示了几首"),
		"message", str("给用户看的一句回执"),
		"suggested_actions", num("展示了几个建议操作，没有时省略"),
	), map[string]any{"song_refs": []any{"s_000000000000"}})
	add("list_sessions", obj(true,
		"sessions", arr("往期会话，最近更新的在前", obj(true,
			"id", str("会话 id"),
			"title", str("标题"),
			"created", str("创建时间"),
			"updated", str("更新时间"),
			"match", str("带 query 时才出现，没带时省略"),
			"preview", str("用户的第一句；没有时省略"),
		)),
		"note", str("没有结果时才出现的说明，有结果时省略"),
	), map[string]any{"limit": 3})
	add("read_session", obj(true,
		"session_id", str("会话 id"),
		"title", str("标题"),
		"created", str("创建时间"),
		"updated", str("更新时间"),
		"total", num("这个会话一共几条消息"),
		"from", num("从第几条开始读"),
		"messages", arr("这一页的消息", digestShape()),
		"next_from", num("下一页的 from，读完时省略"),
		"note", str("读的是当前会话时才出现的说明，别的会话省略"),
	), map[string]any{"session_id": "x"})

	return out
}

// examplePluginSource is a minimal valid plugin (PLUGIN-SPEC header, one setting,
// one export): the example call for inspect_plugin and install_plugin.
const examplePluginSource = `// ==OpenTonePlugin==
// @id demo
// @name 示例
// @version 1.0.0
// @api 1
// @hosts a.example
// ==/OpenTonePlugin==
module.exports = {
	async search(q) { return []; }
};`

// mcpOutputSchema is one tool's outputSchema for this request (nil when none is defined): the
// wider card schema for a UI-capable session's card tools, the model-only one for everyone else.
func (s *Server) mcpOutputSchema(t tools.Tool, ui bool) map[string]any {
	if ui {
		if schema := s.uiOutputSchema(t); schema != nil {
			return schema
		}
	}
	return s.outputs[t.Name].Schema
}

// uiOutputSchema is what a UI-capable session's tools/list says a card tool returns. The host
// validates structuredContent against it, and that object is the model's face merged with the
// card's own data (mcp.go:toolCardSuccess), so this schema lists both: the model's fields as the
// non-UI schema has them, plus the card's fields as optional properties. Non-UI sessions keep the
// model-only schema byte for byte.
//
// Three kinds of tool answer with a uiCard in a UI session: present_songs (tool_present.go:
// presentCard), play (playCard: the list this call queued) and the whole-list reads (listCard:
// get_album_songs / get_playlist_songs / get_toplist_songs / get_my_playlist). The card's action
// tools (create_playlist, add_to_playlist, download_songs) answer with the model's face alone —
// the card calls them for their effect, not to paint anything — so they need no second schema.
func (s *Server) uiOutputSchema(t tools.Tool) map[string]any {
	card := cardOutputProps(t.Name)
	base := s.outputs[t.Name].Schema
	if card == nil || base == nil {
		return nil
	}
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}
	props := make(map[string]any, len(card))
	for k, v := range base["properties"].(map[string]any) {
		props[k] = v
	}
	for k, v := range card {
		props[k] = v
	}
	out["properties"] = props
	// Card fields say 只在… so they stay out of required; the model's always-present keys stay in.
	if req := requiredKeys(props); len(req) > 0 {
		out["required"] = req
	} else {
		delete(out, "required")
	}
	return out
}

// cardOutputProps are the fields a card tool's structuredContent gains from the card itself
// (tool_present.go:presentCard / listCard / playCard). Every card field says it is the card's and
// only a UI session has it, so uiOutputSchema leaves them all out of required.
func cardOutputProps(name string) map[string]any {
	if name != "present_songs" && name != "play" && !uiCardListTools[name] {
		return nil
	}
	cardOnly := func(schema map[string]any, desc string) map[string]any {
		out := make(map[string]any, len(schema)+1)
		for k, v := range schema {
			out[k] = v
		}
		out["description"] = desc + "；卡片用，只在声明了 MCP Apps UI 扩展的会话里出现"
		return out
	}
	songs := obj(true,
		"song_ref", str("歌曲引用，卡片的按钮用它调工具"),
		"name", str("歌名"),
		"artist", str("歌手"),
		"album", str("专辑"),
		"duration", num("时长，秒"),
		"platform", str("平台（音源）id"),
		"playable", flag("能不能播"),
		"vip", flag("是否会员曲"),
	)
	permissions := cardOnly(obj(true, "write", flag("能写歌单、播放"), "download", flag("能下载")), "卡片据此隐去按钮的权限开关")
	rowPlay := cardOnly(flag("每行点一下播这一首（受 write 开关管）"), "卡片是否画每行的播放按钮")
	actionsHandle := cardOnly(str("这张卡是谁的，卡片按它决定加入歌单时怎么传"), "卡片自带按钮用的句柄")
	switch name {
	case "present_songs":
		return map[string]any{
			"songs":          cardOnly(arr("卡片画的整份清单", songs), "卡片画的歌曲"),
			"title":          cardOnly(str("卡片标题；模型没给时省略"), "卡片标题"),
			"note":           cardOnly(str("卡片标题下的一句话；模型没给时省略"), "卡片下的说明"),
			"actions":        cardOnly(arr("卡片上排在前面的建议按钮；模型没建议时省略", cardButtonShape()), "卡片上的建议按钮"),
			"builtins":       cardOnly(arr("卡片自己的按钮；模型的建议都覆盖了时省略", cardButtonShape()), "卡片自带、模型没覆盖的按钮"),
			"permissions":    permissions,
			"row_play":       rowPlay,
			"play_button":    cardOnly(flag("卡片是否画「播放全部」"), "卡片是否画「播放全部」"),
			"actions_handle": actionsHandle,
		}
	case "play":
		// The list this call queued; no buttons (builtins is an explicit empty array), and current
		// only exists for mode now.
		return map[string]any{
			"songs":          cardOnly(arr("这次排进队列的歌曲，按 song_refs 顺序", songs), "这次排进队列的歌曲"),
			"title":          cardOnly(str("卡片标题（正在播放 / 已插到下一首 / 已加入播放队列）"), "卡片标题"),
			"current":        cardOnly(num("正在播的那首在 songs 里的下标；只在 mode=now 时出现，其它 mode 省略"), "正在播放的下标"),
			"permissions":    permissions,
			"row_play":       rowPlay,
			"actions_handle": actionsHandle,
			"builtins":       cardOnly(arr("play 卡没有按钮，空数组表示不要画卡片自带的按钮", cardButtonShape()), "play 卡的按钮（空）"),
		}
	default:
		// get_album_songs / get_playlist_songs / get_toplist_songs / get_my_playlist: the model's
		// songs are the card's list, so only the chrome is added.
		return map[string]any{
			"title":          cardOnly(str("卡片标题（专辑 / 歌单 / 榜单名）"), "卡片标题"),
			"permissions":    permissions,
			"row_play":       rowPlay,
			"play_button":    cardOnly(flag("卡片是否画「播放全部」"), "卡片是否画「播放全部」"),
			"actions_handle": actionsHandle,
		}
	}
}

// cardButtonShape is one button of the card as the card receives it (showAction in tool_show.go).
func cardButtonShape() map[string]any {
	out := obj(false,
		"kind", oneOf([]string{"play", "queue", "save_playlist", "add_to_playlist", "download"}, "按钮做什么"),
		"name", str("存为歌单的名字；别的按钮没有，省略"),
		"playlistId", str("加入的歌单 id；别的按钮没有，省略"),
		"playlistName", str("加入的歌单名；别的按钮没有，省略"),
		"label", str("按钮文字；没有时省略"),
	)
	out["required"] = []string{"kind"}
	return out
}

// Schemas are plain JSON values built here so they read like the results they
// describe. obj(required, kv…): properties from name, schema pairs.

func str(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func num(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func flag(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func oneOf(values []string, desc string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": desc}
}

// optionalMarks are the words a property's description uses to say it only comes sometimes.
// obj() leaves those keys out of "required": a strict client (a host validating structuredContent,
// ajv or any JSON Schema validator) rejects a result missing a required key, so describing an
// optional field as required breaks every call that legitimately omits it (D-56).
var optionalMarks = []string{"省略", "只在", "才有"}

func optionalProp(raw any) bool {
	p, _ := raw.(map[string]any)
	desc, _ := p["description"].(string)
	for _, mark := range optionalMarks {
		if strings.Contains(desc, mark) {
			return true
		}
	}
	return false
}

// requiredKeys is the properties whose description has no optional mark.
func requiredKeys(props map[string]any) []string {
	out := make([]string, 0, len(props))
	for _, k := range sortedKeys(props) {
		if !optionalProp(props[k]) {
			out = append(out, k)
		}
	}
	return out
}

func obj(required bool, kv ...any) map[string]any {
	props := pairs(kv)
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if required {
		if req := requiredKeys(props); len(req) > 0 {
			m["required"] = req
		}
	}
	return m
}

func objOf(base map[string]any, desc string) map[string]any {
	out := map[string]any{"description": desc}
	for k, v := range base {
		out[k] = v
	}
	return out
}

func addProps(base map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	props := map[string]any{}
	for k, v := range base["properties"].(map[string]any) {
		props[k] = v
	}
	for k, v := range pairs(kv) {
		props[k] = v
	}
	out["properties"] = props
	return out
}

func arr(desc string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": items}
}

func stringsArr(desc string) map[string]any {
	return arr(desc, map[string]any{"type": "string"})
}

func withDesc(m map[string]any, desc string) map[string]any {
	m["description"] = desc
	return m
}

func pairs(kv []any) map[string]any {
	props := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		if name, ok := kv[i].(string); ok {
			props[name] = kv[i+1]
		}
	}
	return props
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func actor() map[string]any {
	return str("谁做的：user、system、cli、mcp:<客户端>，或一条会话的 id（那时同名词 _title 是那个会话的标题）；没有记录时省略")
}

func title() map[string]any {
	return str("上面那个会话的标题，能查到才有")
}

func capsShape() map[string]any {
	return obj(false,
		"search", flag("能搜索"),
		"toplist", flag("有榜单"),
		"lyrics", flag("有歌词"),
		"url", flag("能取播放地址"),
		"download", flag("能下载"),
		"playlist", flag("能读歌单"),
		"playlistSearch", flag("能搜歌单"),
		"playlistCategory", flag("有歌单分类"),
		"album", flag("能读专辑"),
	)
}

func pluginShape() map[string]any {
	return obj(false,
		"id", str("插件 id（安装、升级、卸载按它；一个插件提供一个或多个音源）"),
		"name", str("名称"),
		"version", str("版本"),
		"enabled", flag("是否启用"),
		"running", flag("是否在运行"),
		"hosts", stringsArr("它提供的所有音源会访问的网站（并集）"),
		"settings", pluginSettings(),
		"caps", pluginCaps(),
		"error", str("加载失败的原因"),
		"description", str("插件自己的说明"),
		"sources", arr("它提供的音源；歌曲里的平台 id 是音源 id", pluginSourceShape()),
	)
}

// pluginSourceShape is one 音源 of a plugin.
func pluginSourceShape() map[string]any {
	return obj(false,
		"id", str("音源 id：歌曲、歌单、song_ref 里的平台 id"),
		"name", str("名称"),
		"description", str("音源自己的说明"),
		"hosts", stringsArr("这个音源会访问的网站"),
		"running", flag("是否在运行"),
		"stuck", num("卡住的 VM 数"),
		"caps", pluginCaps(),
		"error", str("这个音源没载入的原因"),
		"settings", pluginSettings(),
	)
}

// pluginSourceRefShape names a 音源 in the install preview.
func pluginSourceRefShape() map[string]any {
	return obj(true, "id", str("音源 id"), "name", str("名称"))
}

func pluginSettings() map[string]any {
	return arr("设置项（不含值）", obj(true,
		"key", str("键"),
		"label", str("显示名"),
		"type", str("类型"),
		"filled", flag("用户填了没有（检查预览里没有这一项，省略）"),
	))
}

// pluginCaps is a plugin's own capability flags: any of capsShape's keys may
// appear, the false ones are left out.
func pluginCaps() map[string]any {
	out := addProps(capsShape())
	out["additionalProperties"] = true
	out["description"] = "插件声明的能力，键同 list_platforms 的 caps（search、toplist、lyrics、url、download、playlist、playlistSearch、playlistCategory、album），为 false 的省略"
	return out
}

// nowPlayingSong is a bound song as get_now_playing returns it: the window's
// song object (mcpSong), so vip is there too.
func nowPlayingSong() map[string]any {
	return obj(true,
		"song_ref", str("歌曲引用"),
		"name", str("歌名"),
		"artist", str("歌手；没有时省略"),
		"album", str("专辑；没有时省略"),
		"duration", num("时长，秒；未知或 0 时省略"),
		"platform", str("平台（音源）id"),
		"playable", withDesc(map[string]any{"type": "boolean"}, "能不能播"),
		"vip", withDesc(map[string]any{"type": "boolean"}, "是否会员曲"),
	)
}

func digestShape() map[string]any {
	out := obj(false,
		"seq", num("消息序号"),
		"role", oneOf([]string{"user", "assistant", "tool", "compaction"}, "谁说的"),
		"at", str("时间"),
		"text", str("说的话或一行摘要，已截断"),
		"hidden", flag("界面不画这条"),
		"kind", oneOf([]string{"card_action", "undo", "hint", "compaction"}, "hidden 的是什么"),
		"queued", flag("是回合中插的话"),
		"tool_calls", arr("助手这一轮调用的工具", obj(true,
			"name", str("工具名"),
			"args", str("参数摘要；没有时省略"),
		)),
		"name", str("tool 消息：工具名"),
		"result", str("tool 消息：一行结果摘要"),
		"ok", flag("tool 消息：成功没有"),
		"approval", str("被拒绝或超时时才有"),
		"cancelled", flag("被取消时为 true"),
		"failed", str("助手这一轮失败的原因"),
		"reason", str("失败或截断的原因"),
		"model", str("这一轮用的模型"),
	)
	// Everything but seq and role is omitempty on agent.DigestMessage.
	out["required"] = []string{"seq", "role"}
	return out
}
