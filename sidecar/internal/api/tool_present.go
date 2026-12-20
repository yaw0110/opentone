package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// present_songs: an outside agent (MCP / command line) shows a song list as the same card
// show_songs draws. It only presents: the command carries no session and the card never reads
// or writes a conversation. Its buttons do nothing until the user clicks them, and the clicks
// keep the usual rules (downloads over 10 ask first). Rows written by a click are credited to
// the outside caller (cmd.by). The [mcp] switches still bound the suggested buttons: allowWrite
// removes the playlist and playback ones, allowDownload removes download (see
// filterPresentActions).
//
// Where the card is drawn is the same capability fork as the result: a UI-capable host paints it
// in its own conversation, everyone else gets it pushed to the OpenTone window. The description
// therefore forks too (presentSongsDescription): told the window version, a model connected to a
// UI host reads "窗口没打开时失败" and decides not to present at all — which is exactly what a
// real WorkBuddy run did (plain text, no card). Only the wording forks; both branches call
// toolPresentSongs and the [mcp] switches are decided per call, never by the description.
func (s *Server) presentTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "present_songs",
			Sources: []tools.Source{tools.SourceMCP, tools.SourceCLI},
			// The stored text is the non-UI one (the command line and every client without the UI
			// extension show the card in the OpenTone window); tools/list swaps in the UI text for a
			// UI-capable session (tools_http.go:setMCPUIDescriptions).
			Description: presentSongsDescription(false),
			Schema:      showCardSchema(),
			Call:        s.toolPresentSongs},
	}
}

// The first shared half: what the card is and what its buttons do. Both descriptions say it, so
// neither client has to read the other's branch to know the card only presents.
const presentSongsCommon = "用户在卡片上可以播放全部、点某一首单独播放、存为歌单、加入队列、下载；这些按钮由用户点击才执行，点击前什么都不会发生。" +
	"用户在设置里关掉的权限对应的建议按钮会被隐去（回执的 dropped_actions 列出）。" +
	"卡片只有一排按钮：你的 actions 里具名的建议会顶掉卡片自带的同一个按钮（例如带歌单名的「存为歌单」），清单照常显示。"

// presentSongsDescription is present_songs' description for one kind of client (ui = the session
// declared the MCP Apps UI extension, so the card is painted in its own conversation).
func presentSongsDescription(ui bool) string {
	if ui {
		return "把选好的歌作为一张可播放的歌曲清单卡展示给用户，卡片直接画在你和用户的当前对话里：" +
			"用户就在这条对话里看到歌曲并点按钮，不需要 OpenTone 窗口开着，本工具在任何情况下都不会因为窗口而失败。" +
			presentSongsCommon +
			"凡是向用户推荐、筛选、列举具体歌曲，都用它，不要只用文字报歌名；回答正文只写挑选理由，不要再把歌名逐行写出来。" +
			"一次回答可以调用多次（例如按风格、场景分组各调一次）。一次最多 50 首，返回一句回执；" +
			"回执只说清单已经发给客户端，不代表客户端一定画出了卡片，用户说没看到就让他重连这个 MCP 服务后再试。"
	}
	return "把选好的歌作为一张可播放的歌曲清单卡投到 OpenTone 窗口里给用户看（只在窗口里呈现，不读写任何会话）。" +
		presentSongsCommon + "窗口没打开时失败。" +
		"凡是向用户推荐、筛选、列举具体歌曲，都用它让用户看到并点，不要只用文字报歌名；回答正文只写挑选理由，不要再把歌名逐行写出来。" +
		"一次回答可以调用多次（例如按风格、场景分组各调一次）。一次最多 50 首，返回一句回执。"
}

// presentActionLabel names a dropped suggestion in the receipt's Chinese message.
func presentActionLabel(kind string) string {
	switch kind {
	case actionSavePlaylist:
		return "存为歌单"
	case actionAddToPlaylist:
		return "加入歌单"
	case actionPlay:
		return "播放"
	case actionQueue:
		return "加入队列"
	case actionDownload:
		return "下载"
	default:
		return kind
	}
}

// presentActionDenied reports whether a [mcp] switch forbids this suggested button.
// Unknown kinds are left to parseShowActions, which refuses them with a clear error.
func presentActionDenied(kind string, allowWrite, allowDownload bool) bool {
	switch kind {
	case actionSavePlaylist, actionAddToPlaylist, actionPlay, actionQueue:
		return !allowWrite
	case actionDownload:
		return !allowDownload
	default:
		return false
	}
}

// filterPresentActions drops suggested actions the caller's [mcp] switches forbid. present_songs is
// RiskRead, so tools.Decide never stops it: without this a card would hand back a capability the
// user turned off as a one-click button. The list itself is still presented; only the forbidden
// buttons go, and the caller is told which ones. It filters the raw arguments before
// parseShowCard so a dropped button can neither show nor fail the whole call (e.g. an
// add_to_playlist pointing at a playlist that went away while write access is off).
func (s *Server) filterPresentActions(ctx context.Context, args map[string]any) (map[string]any, []string) {
	c, ok := tools.CallerFrom(ctx)
	if ok && c.Source == tools.SourceApp {
		return args, nil
	}
	allowWrite, allowDownload := s.mcpAllowWrite(), s.mcpAllowDownload()
	if allowWrite && allowDownload {
		return args, nil
	}
	raw, ok := args["actions"]
	if !ok || raw == nil {
		return args, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return args, nil // parseShowActions reports the shape error
	}
	kept := make([]any, 0, len(list))
	var dropped []string
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			kept = append(kept, item) // parseShowActions reports it
			continue
		}
		kind := argString(m, "kind")
		if !presentActionDenied(kind, allowWrite, allowDownload) {
			kept = append(kept, item)
			continue
		}
		if !slices.Contains(dropped, kind) {
			dropped = append(dropped, kind)
		}
	}
	if len(dropped) == 0 {
		return args, nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	out["actions"] = kept
	return out, dropped
}

// presentModelReply is the one-line receipt an outside model reads: the card is on the screen,
// the buttons have not run, and dropped lists the suggestions the user's switches hid. prefix is
// where the card was drawn: 「已在 OpenTone 窗口向用户展示」 or 「已把清单发给客户端渲染」.
//
// The card path never claims the card is on screen. The server hands the result to the host and
// has no way to know whether the host drew anything: on a real machine the host's MCP Apps
// catalog still had no opentone (its directory was not refreshed after an upgrade), no card
// appeared, and the model told the user 「清单卡已经摆出来了」 on the strength of the old
// receipt. So the card receipt says the list was sent and tells the model where to look next.
func presentModelReply(card showCard, dropped []string, prefix string) map[string]any {
	msg := fmt.Sprintf("%s %d 首", prefix, len(card.Songs))
	if card.Title != "" {
		msg = fmt.Sprintf("%s「%s」%d 首", prefix, card.Title, len(card.Songs))
	}
	model := map[string]any{"shown": len(card.Songs), "message": msg}
	if n := len(card.Actions) + len(card.Builtins); n > 0 && prefix != presentCardPrefix {
		msg = fmt.Sprintf("%s，并展示了 %d 个建议操作，用户点击前不会执行", msg, n)
		model["suggested_actions"] = n
	}
	if len(dropped) > 0 {
		names := make([]string, 0, len(dropped))
		for _, kind := range dropped {
			names = append(names, presentActionLabel(kind)+"按钮")
		}
		msg = fmt.Sprintf("%s；%s已按用户的设置隐去", msg, strings.Join(names, "、"))
		model["dropped_actions"] = dropped
	}
	if prefix == presentCardPrefix {
		msg += "。" + presentCardHint
	}
	model["message"] = msg
	return model
}

const (
	presentWindowPrefix = "已在 OpenTone 窗口向用户展示"
	// presentCardPrefix is deliberately not 「已在客户端对话里向用户展示」: the server cannot see
	// the host's screen, only that the result carrying the card was returned.
	presentCardPrefix = "已把清单发给客户端渲染"
	// Card buttons do nothing until clicked, and the card reports the click back through
	// ui/update-model-context — so the model has nothing to announce and must not guess.
	presentCardHint = "卡片上的按钮由用户点击才执行，点击结果会作为新消息告诉你；你不需要再复述清单，也不要说卡片已经显示，除非用户在界面上看到了它。" +
		"如果用户说没看到卡片，请让他检查客户端的 MCP Apps 支持，并在客户端里把 opentone 这个 MCP 服务重连一次以刷新 MCP Apps 目录，然后重新调用 present_songs。"
)

func (s *Server) toolPresentSongs(ctx context.Context, args map[string]any) (any, error) {
	args, dropped := s.filterPresentActions(ctx, args)
	card, err := s.parseShowCard(args)
	if err != nil {
		return nil, err
	}
	// A host that declared the MCP Apps UI extension draws the card itself: nothing goes to the
	// OpenTone window, and the card's buttons call the existing tools (see presentCard).
	if uiClientFrom(ctx) {
		return s.presentCard(card, dropped), nil
	}
	payload := map[string]any{"songs": card.Songs}
	if card.Title != "" {
		payload["title"] = card.Title
	}
	if card.Note != "" {
		payload["note"] = card.Note
	}
	if len(card.Actions) > 0 {
		payload["actions"] = card.Actions
	}
	// The card's own buttons: only what the model's suggestions did not already cover (the window
	// used to draw 播放全部 / 加入队列 / 存为歌单 under the model's 播放这些歌 / 加入播放队列 /
	// 存为歌单《…》 — the same three actions twice). absent builtins means the card has no
	// suggestion of its own, and draws all three as before.
	if card.Builtins != nil {
		payload["builtins"] = card.Builtins
	}
	payload["actions_handle"] = presentCardActionsHandle
	// No session is sent: dispatchToUI puts one in the command only for the in-app assistant,
	// and for mcp / cli it puts who asked in `by` (mcp:<client name> / cli) instead.
	if _, err := s.dispatchToUI(ctx, "songs.present", payload, agentOpTimeout("songs.present")); err != nil {
		return nil, err
	}
	return presentModelReply(card, dropped, presentWindowPrefix), nil
}

// presentCard is present_songs for a UI-capable host: the card is painted in the client's own
// conversation, so the OpenTone window is not involved. Data is the card's structuredContent:
// the songs with their song_ref (the card calls the existing tools with them), title, note, the
// actions the [mcp] switches left, and those switches themselves so the card hides the buttons
// it would otherwise offer (the server-side tools.Decide refuses them either way).
func (s *Server) presentCard(card showCard, dropped []string) uiCard {
	songs := make([]mcpSong, 0, len(card.Songs))
	for _, song := range card.Songs {
		songs = append(songs, s.bindSong(song))
	}
	data := map[string]any{
		"songs": songs,
		"permissions": map[string]any{
			"write":    s.mcpAllowWrite(),
			"download": s.mcpAllowDownload(),
		},
		// The per-row play button: a click plays that one song (play, one song_ref, mode now). It is
		// the write switch that decides, exactly like 播放全部.
		"row_play": s.mcpAllowWrite(),
		// Same merge as the window card: the model's suggestions first, then the built-in buttons
		// it did not cover (absent = it covered them, or there were none).
		"play_button": cardRootPlay(card.Actions) && s.mcpAllowWrite() && cardHasRowButton(card),
	}
	if card.Title != "" {
		data["title"] = card.Title
	}
	if card.Note != "" {
		data["note"] = card.Note
	}
	for k, v := range cardActionsData(card.Actions, card.Builtins) {
		data[k] = v
	}
	data["actions_handle"] = presentCardActionsHandle
	return uiCard{Model: presentModelReply(card, dropped, presentCardPrefix), Data: data}
}

// listCard is a whole-list read tool's result in a UI session: the model's page is also the card's
// list (same songs, same song_refs — not repeated in Data), plus the card's own chrome. No
// suggested actions: the card draws its own 播放全部 / 加入队列 / 存为歌单 / 加入歌单, the same
// row as present_songs without model suggestions. The switches hide them exactly as they hide
// present_songs' buttons, and the server-side tools refuse a stale card's call either way.
func (s *Server) listCard(model map[string]any, title string) uiCard {
	n := 0
	switch songs := model["songs"].(type) {
	case []slimSong:
		n = len(songs)
	case []mcpSong:
		n = len(songs)
	}
	write := s.mcpAllowWrite()
	return uiCard{Model: model, Data: map[string]any{
		"title": title,
		"permissions": map[string]any{
			"write":    write,
			"download": s.mcpAllowDownload(),
		},
		"row_play":       write,
		"play_button":    write && n > 0,
		"actions_handle": presentCardActionsHandle,
	}}
}

// platformCardTitle is a list card's title when the tool only knows the platform, not the real
// album / playlist / toplist name (their ids carry no name): a generic kind plus where it came
// from. get_my_playlist does know its name and passes it directly.
func platformCardTitle(kind, platform string) string {
	if platform == "" {
		return kind
	}
	return kind + "（" + platform + "）"
}

// playCard is play's result in a UI session: the model still gets the unchanged count / mode /
// now_playing receipt, and the card lists what this call queued (bound songs in song_refs order)
// with the current song marked. It deliberately carries no buttons — the list was just played,
// so 播放全部 / 加入队列 would only repeat it; a row is still clickable (row_play), which replays
// the whole list from that row like any other card. builtins is an explicit empty array: the
// card treats an absent one as 「draw your own buttons」.
func (s *Server) playCard(model any, mode string, songs []util.Song, start int) uiCard {
	bound := make([]mcpSong, 0, len(songs))
	for _, song := range songs {
		bound = append(bound, s.bindSong(song))
	}
	title := map[string]string{
		"now":    "正在播放",
		"next":   "已插到下一首",
		"append": "已加入播放队列",
	}[mode]
	title = fmt.Sprintf("%s（%d 首）", title, len(bound))
	data := map[string]any{
		"songs": bound,
		"title": title,
		"permissions": map[string]any{
			"write":    s.mcpAllowWrite(),
			"download": s.mcpAllowDownload(),
		},
		"row_play":       s.mcpAllowWrite(),
		"actions_handle": presentCardActionsHandle,
		"builtins":       []showAction{},
	}
	if mode == "now" {
		data["current"] = start
	}
	return uiCard{Model: model, Data: data}
}
