package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// present_songs: an outside agent (MCP / command line) puts a song list on the user's
// OpenTone window as the same card show_songs draws. It only presents: the command carries
// no session and the card never reads or writes a conversation. Its buttons do nothing
// until the user clicks them, and the clicks keep the usual rules (downloads over 10 ask
// first). Rows written by a click are credited to the outside caller (cmd.by).
// The [mcp] switches still bound the suggested buttons: allowWrite removes the playlist and
// playback ones, allowDownload removes download (see filterPresentActions).
func (s *Server) presentTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "present_songs",
			Sources: []tools.Source{tools.SourceMCP, tools.SourceCLI},
			Description: "把选好的歌作为一张可播放的歌曲清单卡投到 OpenTone 窗口里给用户看（只在窗口里呈现，不读写任何会话）。" +
				"用户在卡片上可以直接播放、存为歌单、加入队列、下载；这些按钮由用户点击才执行，点击前什么都不会发生。窗口没打开时失败。" +
				"用户在设置里关掉的权限对应的建议按钮会被隐去（回执的 dropped_actions 列出）。" +
				"凡是向用户推荐、筛选、列举具体歌曲，都用它让用户看到并点，不要只在文字里报歌名。一次最多 50 首，返回一句回执。",
			Schema: showCardSchema(),
			Call:   s.toolPresentSongs},
	}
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
// where the card was drawn: 「已在 OpenTone 窗口向用户展示」 or 「已在客户端对话里向用户展示」.
func presentModelReply(card showCard, dropped []string, prefix string) map[string]any {
	msg := fmt.Sprintf("%s %d 首", prefix, len(card.Songs))
	if card.Title != "" {
		msg = fmt.Sprintf("%s「%s」%d 首", prefix, card.Title, len(card.Songs))
	}
	model := map[string]any{"shown": len(card.Songs), "message": msg}
	if len(card.Actions) > 0 {
		msg = fmt.Sprintf("%s，并展示了 %d 个建议操作，用户点击前不会执行", msg, len(card.Actions))
		model["suggested_actions"] = len(card.Actions)
	}
	if len(dropped) > 0 {
		names := make([]string, 0, len(dropped))
		for _, kind := range dropped {
			names = append(names, presentActionLabel(kind)+"按钮")
		}
		msg = fmt.Sprintf("%s；%s已按用户的设置隐去", msg, strings.Join(names, "、"))
		model["dropped_actions"] = dropped
	}
	model["message"] = msg
	return model
}

const (
	presentWindowPrefix = "已在 OpenTone 窗口向用户展示"
	presentCardPrefix   = "已在客户端对话里向用户展示"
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
	}
	if card.Title != "" {
		data["title"] = card.Title
	}
	if card.Note != "" {
		data["note"] = card.Note
	}
	if len(card.Actions) > 0 {
		data["actions"] = card.Actions
	}
	return uiCard{Model: presentModelReply(card, dropped, presentCardPrefix), Data: data}
}
