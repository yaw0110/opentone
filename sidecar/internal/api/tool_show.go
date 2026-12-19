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

// showCardSchema is the hand-written schema shared by show_songs and present_songs: the same
// songs, title, note and suggested buttons.
func showCardSchema() map[string]any {
	refs := refsProp("要展示的歌，按展示顺序。song_ref 来自 search_songs、榜单、歌单等工具的返回，不要编造。1–50 个。")
	refs["minItems"] = 1
	refs["maxItems"] = showSongsMax
	return objSchema([]string{"song_refs"}, map[string]any{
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
	})
}

// appTools exist only for the in-app conversation: mcp and cli never list them.
func (s *Server) appTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "show_songs", Sources: []tools.Source{tools.SourceApp},
			Description: "把选好的歌作为一张可播放的歌曲清单展示给用户（用户可以直接播放、存为歌单、加入队列）。凡是向用户推荐、筛选、列举具体歌曲，都用它展示，回答正文只写挑选理由，不要再把歌名逐行写出来。一次回答可以调用多次（例如按风格分组）。返回的只是一句回执。",
			Schema:      showCardSchema(),
			Call:        s.toolShowSongs},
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
	// Actions are the model's suggestions that took a built-in button's place (cardButtons);
	// Builtins are the built-in buttons the card still draws by itself, in the order they go
	// after the suggestions. Together they are one row, each action once.
	Actions  []showAction `json:"actions,omitempty"`
	Builtins []showAction `json:"builtins,omitempty"`
	// ActionsHandle says whose card made the playlist a built-in 存为歌单 / 加入歌单 button names
	// (the window knows it cannot be the model's for an outside caller). See cardActionsHandle.
	ActionsHandle string `json:"actions_handle,omitempty"`
	// PlayButton: the card draws its own 播放全部 when nothing on the row already plays the songs
	// (a play suggestion, or every button hidden by the user's switches).
	PlayButton bool `json:"play_button"`
}

// showAction is one suggested action of a card. PlaylistName is looked up here so the button can say
// 「加入《通勤》」 without the window knowing the playlist.
type showAction struct {
	Kind         string `json:"kind"`
	Name         string `json:"name,omitempty"`
	PlaylistID   string `json:"playlistId,omitempty"`
	PlaylistName string `json:"playlistName,omitempty"`
	// Label is the button's text, written here so the card and the receipt name a button the same
	// way (存为歌单《夜跑》 / 加入《通勤》 / 下载这些歌). The card falls back to the kind without it.
	Label string `json:"label,omitempty"`
}

// actionLabelFor is the text of one suggested action's button, or "" for the card's own buttons.
func actionLabelFor(a showAction) string {
	switch a.Kind {
	case actionSavePlaylist:
		return "存为歌单《" + a.Name + "》"
	case actionAddToPlaylist:
		name := a.PlaylistName
		if name == "" {
			name = "歌单"
		}
		return "加入《" + name + "》"
	case actionPlay:
		return "播放这些歌"
	case actionQueue:
		return "加入播放队列"
	case actionDownload:
		return "下载这些歌"
	}
	return ""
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
		a.Label = actionLabelFor(a)
		out = append(out, a)
	}
	return out, nil
}

// namedSuggestion reports whether a suggested action names what the card's own button would have
// to make up (which playlist to save as, which playlist to add to). Those suggestions are worth
// keeping and take the built-in button's place; a bare {kind: play} or {kind: queue} only repeats
// the card's own button.
func namedSuggestion(a showAction) bool {
	switch a.Kind {
	case actionSavePlaylist, actionAddToPlaylist:
		return true
	}
	return false
}

// cardBuiltins are the buttons a card draws by itself, in their order after the suggestions.
var cardBuiltins = []string{actionSavePlaylist, actionAddToPlaylist}

// cardButtons merges a card's built-in buttons with the model's suggestions into one row per
// purpose. A named suggestion (存为歌单《写代码 BGM》, 加入《通勤》) takes the built-in button's
// place; a bare suggestion that only repeats a built-in button (play, queue) is dropped — the
// card's own button already says it; a suggestion with no built-in counterpart (下载这些歌) is
// just an extra button. The model's order wins (it knows what matters for this list), then the
// built-in buttons it did not cover.
//
// uiActions is the suggestion list the card reports; builtins is what the card still draws by
// itself after it. A card with no suggestions has no builtins: the card draws its own buttons.
func cardButtons(actions []showAction) (uiActions, builtins []showAction) {
	if len(actions) == 0 {
		return nil, nil
	}
	covered := map[string]bool{}
	for _, a := range actions {
		covered[a.Kind] = true // a suggestion of a kind the card also draws takes that button
	}
	uiActions = make([]showAction, 0, len(actions))
	for _, a := range actions {
		// A bare play/queue is the card's own 播放全部 / 加入队列; a named one names the playlist and
		// keeps its built-in button away (covered above) — either way it is drawn once.
		if !namedSuggestion(a) && (a.Kind == actionPlay || a.Kind == actionQueue) {
			continue
		}
		uiActions = append(uiActions, a)
	}
	for _, kind := range cardBuiltins {
		if !covered[kind] {
			builtins = append(builtins, showAction{Kind: kind})
		}
	}
	return uiActions, builtins
}

// cardRootPlay reports whether a card offers its own 播放全部 button: the card has the button
// unless the model suggested one itself (then that suggestion is the primary button).
func cardRootPlay(actions []showAction) bool {
	for _, a := range actions {
		if a.Kind == actionPlay {
			return false
		}
	}
	return true
}

// cardHasRowButton reports whether a merged card has any button at all: without one there is no
// row to hold 播放全部, and the card is just the list.
func cardHasRowButton(card showCard) bool {
	return len(card.Actions) > 0 || len(card.Builtins) > 0
}

// cardActionsHandle says whose card it is. It matters to the card's own 加入歌单 button: on an
// outside card it cannot list the user's playlists, so it sends card_default_playlist instead of an
// id, and the server names the playlist (cardDefaultPlaylistTitle — a fixed name, never the model's
// title, which must not steer which playlist of the user's gets the songs).
const (
	cardActionsHandle        = "show_songs"
	presentCardActionsHandle = "present_songs"
	cardDefaultPlaylistTitle = "推荐歌曲"
)

// cardActionsData is the part of a card's data that describes its buttons: the model's
// suggestions that replaced built-in buttons (actions) and the built-in ones the card still
// draws (builtins). One row, no repeated action. Shared by the window card and cards drawn in a
// client's conversation.
func cardActionsData(uiActions, builtins []showAction) map[string]any {
	out := map[string]any{}
	// Absent, not null or empty: the card then falls back to its own buttons when there are no
	// suggestions, and structuredContent stays the array shape its outputSchema declares.
	if len(builtins) > 0 {
		out["builtins"] = builtins
	}
	if len(uiActions) > 0 {
		out["actions"] = uiActions
	}
	return out
}

// showCard is one parsed song-list card: what both show_songs and present_songs validate and draw.
type showCard struct {
	Title string
	Note  string
	Refs  []string
	Songs []util.Song
	// Actions are the model's suggestions with the built-ins they replace removed; Builtins are
	// the card's own buttons it did not cover (cardButtons). One row between them.
	Actions  []showAction
	Builtins []showAction
}

func (s *Server) parseShowCard(args map[string]any) (showCard, error) {
	refs, err := argStringList(args, "song_refs")
	if err != nil {
		return showCard{}, err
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
		return showCard{}, errArgs("请提供要展示的 song_refs")
	case len(uniq) > showSongsMax:
		return showCard{}, tools.New(tools.CodeTooMany, fmt.Sprintf("一次最多展示 %d 首", showSongsMax), "分成几张清单分别展示")
	}
	songs, err := s.songsByRefs(uniq)
	if err != nil {
		return showCard{}, err
	}
	actions, err := s.parseShowActions(args)
	if err != nil {
		return showCard{}, err
	}
	uiActions, builtins := cardButtons(actions)
	return showCard{
		Title:    clipRunes(argString(args, "title"), showTitleRunes),
		Note:     clipRunes(argString(args, "note"), showNoteRunes),
		Refs:     uniq,
		Songs:    songs,
		Actions:  uiActions,
		Builtins: builtins,
	}, nil
}

func (s *Server) toolShowSongs(_ context.Context, args map[string]any) (any, error) {
	card, err := s.parseShowCard(args)
	if err != nil {
		return nil, err
	}
	uiActions, builtins := cardButtons(card.Actions)
	msg := fmt.Sprintf("已向用户展示 %d 首", len(card.Songs))
	if card.Title != "" {
		msg = fmt.Sprintf("已向用户展示「%s」%d 首", card.Title, len(card.Songs))
	}
	model := map[string]any{"shown": len(card.Songs), "message": msg}
	// The buttons the card shows but the model did not suggest itself. A suggestion replaces the
	// built-in button for the same action (cardButtons), so only the rest is added.
	added := make([]any, 0, len(builtins))
	for _, b := range builtins {
		added = append(added, b)
	}
	if n := len(uiActions) + len(builtins); n > 0 {
		// The model must not take the buttons for something done: it hears what the user clicks as a note later.
		model["message"] = fmt.Sprintf("%s，并展示了 %d 个建议操作，用户点击前不会执行", msg, n)
		model["suggested_actions"] = n
	}
	if len(added) > 0 {
		model["card_actions"] = added
	}
	return tools.Shown{
		Model: model,
		UI: showSongsUI{Title: card.Title, Note: card.Note, Refs: card.Refs, Songs: card.Songs,
			Actions: uiActions, Builtins: builtins, ActionsHandle: cardActionsHandle, PlayButton: cardRootPlay(uiActions)},
	}, nil
}
