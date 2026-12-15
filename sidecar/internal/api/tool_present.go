package api

import (
	"context"
	"fmt"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// present_songs: an outside agent (MCP / command line) puts a song list on the user's
// OpenTone window as the same card show_songs draws. It only presents: the command carries
// no session and the card never reads or writes a conversation. Its buttons do nothing
// until the user clicks them, and the clicks keep the usual rules (downloads over 10 ask
// first). Rows written by a click are credited to the outside caller (cmd.by).
func (s *Server) presentTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "present_songs",
			Sources: []tools.Source{tools.SourceMCP, tools.SourceCLI},
			Description: "把选好的歌作为一张可播放的歌曲清单卡投到 OpenTone 窗口里给用户看（只在窗口里呈现，不读写任何会话）。" +
				"用户在卡片上可以直接播放、存为歌单、加入队列、下载；这些按钮由用户点击才执行，点击前什么都不会发生。窗口没打开时失败。" +
				"凡是向用户推荐、筛选、列举具体歌曲，都用它让用户看到并点，不要只在文字里报歌名。一次最多 50 首，返回一句回执。",
			Schema: showCardSchema(),
			Call:   s.toolPresentSongs},
	}
}

// presentModelReply is the one-line receipt an outside model reads: the card is on the screen,
// the buttons have not run.
func presentModelReply(card showCard) map[string]any {
	msg := fmt.Sprintf("已在 OpenTone 窗口向用户展示 %d 首", len(card.Songs))
	if card.Title != "" {
		msg = fmt.Sprintf("已在 OpenTone 窗口向用户展示「%s」%d 首", card.Title, len(card.Songs))
	}
	model := map[string]any{"shown": len(card.Songs), "message": msg}
	if len(card.Actions) > 0 {
		model["message"] = fmt.Sprintf("%s，并展示了 %d 个建议操作，用户点击前不会执行", msg, len(card.Actions))
		model["suggested_actions"] = len(card.Actions)
	}
	return model
}

func (s *Server) toolPresentSongs(ctx context.Context, args map[string]any) (any, error) {
	card, err := s.parseShowCard(args)
	if err != nil {
		return nil, err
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
	return presentModelReply(card), nil
}
