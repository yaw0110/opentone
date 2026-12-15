package api

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// showSongsMax is how many songs one card may hold.
const showSongsMax = 50

const (
	showTitleRunes = 40
	showNoteRunes  = 120
	// showActionsMax is how many suggested actions one card may carry; showActionNameRunes the playlist name's length.
	showActionsMax      = 4
	showActionNameRunes = 40
)

// Kinds of a card's suggested actions (H1d). The card draws each as a button; nothing happens until
// the user clicks it, which is why none of them goes through approval.
const (
	actionSavePlaylist  = "save_playlist"
	actionAddToPlaylist = "add_to_playlist"
	actionPlay          = "play"
	actionQueue         = "queue"
	actionDownload      = "download"
)

// appTools exist only for the in-app conversation: mcp and cli never list them.
func (s *Server) appTools() []tools.Tool {
	refs := refsProp("要展示的歌，按展示顺序。song_ref 来自 search_songs、榜单、歌单等工具的返回，不要编造。1–50 个。")
	refs["minItems"] = 1
	refs["maxItems"] = showSongsMax
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "show_songs", Sources: []tools.Source{tools.SourceApp},
			Description: "把选好的歌作为一张可播放的歌曲清单展示给用户（用户可以直接播放、存为歌单、加入队列）。凡是向用户推荐、筛选、列举具体歌曲，都用它展示，回答正文只写挑选理由，不要再把歌名逐行写出来。一次回答可以调用多次（例如按风格分组）。返回的只是一句回执。",
			Schema: objSchema([]string{"song_refs"}, map[string]any{
				"song_refs": refs,
				"title":     strProp("清单标题，例如「适合写代码的中文歌」。可省略"),
				"note":      strProp("一句说明，例如挑选的思路。可省略"),
				"actions": map[string]any{
					"type":     "array",
					"maxItems": showActionsMax,
					"description": "建议用户对这张清单做的操作，卡片上显示为按钮，用户点了才执行（不需要审批，也不要再调写工具）。" +
						"kind 可选 save_playlist（存为新歌单，要 name）、add_to_playlist（加入已有歌单，要 playlistId，必须先用 list_my_playlists 查到）、" +
						"play（播放）、queue（加入播放队列）、download（下载）。可省略",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"kind"},
						"properties": map[string]any{
							"kind":       map[string]any{"type": "string", "enum": []string{actionSavePlaylist, actionAddToPlaylist, actionPlay, actionQueue, actionDownload}},
							"name":       strProp("save_playlist 的歌单名，例如「夜跑」"),
							"playlistId": strProp("add_to_playlist 的歌单 id，来自 list_my_playlists"),
						},
					},
				},
			}),
			Call: s.toolShowSongs},
	}
}

func clipRunes(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// showSongsUI is what the conversation stores and draws: the whole songs, so
// the card works again when the session is reopened, whatever happens to the refs.
type showSongsUI struct {
	Title string      `json:"title,omitempty"`
	Note  string      `json:"note,omitempty"`
	Refs  []string    `json:"song_refs"`
	Songs []util.Song `json:"songs"`
	// Actions are the buttons the model suggests (validated); the interface adds its own three.
	Actions []showAction `json:"actions,omitempty"`
}

// showAction is one suggested action of a card. PlaylistName is looked up here so the button can say
// 「加入《通勤》」 without the window knowing the playlist.
type showAction struct {
	Kind         string `json:"kind"`
	Name         string `json:"name,omitempty"`
	PlaylistID   string `json:"playlistId,omitempty"`
	PlaylistName string `json:"playlistName,omitempty"`
}

// parseShowActions checks the model's `actions`: unknown kinds and missing fields are refused (the
// model can fix and resend), and an add_to_playlist must name a playlist that exists.
func (s *Server) parseShowActions(args map[string]any) ([]showAction, error) {
	raw, ok := args["actions"]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errArgs("actions 必须是对象数组")
	}
	if len(list) > showActionsMax {
		return nil, tools.New(tools.CodeTooMany, fmt.Sprintf("一张清单最多 %d 个建议操作", showActionsMax), "挑最有用的几个")
	}
	var playlistNames map[string]string
	seen := map[string]bool{}
	var out []showAction
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, errArgs(fmt.Sprintf("actions[%d] 必须是对象", i))
		}
		a := showAction{Kind: argString(m, "kind")}
		switch a.Kind {
		case actionSavePlaylist:
			a.Name = clipRunes(argString(m, "name"), showActionNameRunes)
			if a.Name == "" {
				return nil, errArgs(fmt.Sprintf("actions[%d]：save_playlist 需要 name（歌单名）", i))
			}
		case actionAddToPlaylist:
			a.PlaylistID = argString(m, "playlistId")
			if a.PlaylistID == "" {
				return nil, errArgs(fmt.Sprintf("actions[%d]：add_to_playlist 需要 playlistId", i))
			}
			if playlistNames == nil {
				lists, err := s.db.Playlists()
				if err != nil {
					return nil, err
				}
				playlistNames = make(map[string]string, len(lists))
				for _, p := range lists {
					playlistNames[p.ID] = p.Name
				}
			}
			name, found := playlistNames[a.PlaylistID]
			if !found {
				return nil, tools.New(tools.CodeNotFound, "没有这个歌单："+a.PlaylistID, "先用 list_my_playlists 查看歌单 id；要新建歌单请用 save_playlist")
			}
			a.PlaylistName = name
		case actionPlay, actionQueue, actionDownload:
		default:
			return nil, errArgs(fmt.Sprintf("actions[%d]：不认识的 kind「%s」，只能是 save_playlist、add_to_playlist、play、queue、download", i, a.Kind))
		}
		key := a.Kind + "\x00" + a.Name + "\x00" + a.PlaylistID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
	}
	return out, nil
}

func (s *Server) toolShowSongs(_ context.Context, args map[string]any) (any, error) {
	refs, err := argStringList(args, "song_refs")
	if err != nil {
		return nil, err
	}
	// The same song twice is a slip, not a request: keep the first.
	seen := make(map[string]bool, len(refs))
	uniq := refs[:0:0]
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			uniq = append(uniq, r)
		}
	}
	switch {
	case len(uniq) == 0:
		return nil, errArgs("请提供要展示的 song_refs")
	case len(uniq) > showSongsMax:
		return nil, tools.New(tools.CodeTooMany, fmt.Sprintf("一次最多展示 %d 首", showSongsMax), "分成几张清单分别展示")
	}
	songs, err := s.songsByRefs(uniq)
	if err != nil {
		return nil, err
	}
	actions, err := s.parseShowActions(args)
	if err != nil {
		return nil, err
	}
	title := clipRunes(argString(args, "title"), showTitleRunes)
	note := clipRunes(argString(args, "note"), showNoteRunes)
	msg := fmt.Sprintf("已向用户展示 %d 首", len(songs))
	if title != "" {
		msg = fmt.Sprintf("已向用户展示「%s」%d 首", title, len(songs))
	}
	model := map[string]any{"shown": len(songs), "message": msg}
	if len(actions) > 0 {
		// The model must not take the buttons for something done: it hears what the user clicks as a note later.
		model["message"] = fmt.Sprintf("%s，并展示了 %d 个建议操作，用户点击前不会执行", msg, len(actions))
		model["suggested_actions"] = len(actions)
	}
	return tools.Shown{
		Model: model,
		UI:    showSongsUI{Title: title, Note: note, Refs: uniq, Songs: songs, Actions: actions},
	}, nil
}
