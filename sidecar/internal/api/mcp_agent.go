package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// Full MCP texts, kept for tests and docs. The errors themselves are built by
// errUIOffline / errUITimeout and the policy in internal/tools.
const (
	agentUIOffline   = "OpenTone 窗口未就绪，请打开 OpenTone 后重试"
	agentUITimeout   = "OpenTone 没有响应"
	agentWriteOff    = tools.TextWriteOff
	agentDownloadOff = tools.TextDownloadOff
)

func errUIOffline() error {
	return tools.New(tools.CodeUIOffline, "OpenTone 窗口未就绪", "请打开 OpenTone 后重试")
}

// errUITimeout: the window got the command but no answer came back (it timed out, or the call was
// cancelled while waiting). It may well have run, so the hint says to look before redoing (D-39).
func errUITimeout() error {
	return tools.New(tools.CodeUITimeout, agentUITimeout, agentUIMaybeDone)
}

const agentUIMaybeDone = "操作可能已经执行；请先查询结果（例如 get_my_playlist），不要直接重做"

func agentOpTimeout(op string) time.Duration {
	switch op {
	case "playlist.delete", "download.confirm", "plugin.install", "plugin.uninstall":
		return 70 * time.Second
	default:
		return 10 * time.Second
	}
}

type agentAck struct {
	OK     bool
	Result json.RawMessage
	Error  string
}

func newAgentID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) mcpAllowWrite() bool {
	if s.cfg == nil {
		return true
	}
	return s.cfg.Get().MCP.Write()
}

func (s *Server) mcpAllowDownload() bool {
	if s.cfg == nil {
		return false
	}
	return s.cfg.Get().MCP.Download()
}

// dispatchToUI publishes one command and waits for the window to ack it.
// A late ack for an id that already finished is dropped.
func (s *Server) dispatchToUI(ctx context.Context, op string, args any, timeout time.Duration) (json.RawMessage, error) {
	if s.windowForTest != nil {
		return s.windowForTest(ctx, op, args)
	}
	if s.agentHub == nil || s.agentHub.Subscribers() == 0 {
		return nil, errUIOffline()
	}
	if timeout <= 0 {
		timeout = agentOpTimeout(op)
	}
	// A caller's idempotency_key names one command by key, op and arguments (D-50).
	// Two of those — a second request racing the first, or the same request again
	// after the argument check spent the replay key's window — are one side effect:
	// the second takes the first one's answer. A request with different arguments
	// is a separate command, as before (the in-app conversation sends no key of its
	// own).
	key, _ := tools.ReplayKeyFrom(ctx)
	cmdID := ""
	if key != "" {
		cmdID = commandKey(key, op, args)
	}
	// Two calls under one key are one side effect: join a command this key already
	// has — still waiting on the window, or answered a moment ago — and take its
	// answer. Same arguments only: the name includes them.
	if cmdID != "" {
		if cm := s.commandJoin(cmdID); cm != nil {
			select {
			case <-cm.done:
			case <-ctx.Done():
			}
			s.mu.Lock()
			ack, seen := cm.ack, cm.seen
			s.commandLeaveLocked(cm)
			s.mu.Unlock()
			return commandResult(ack, seen)
		}
	}
	id := newAgentID()
	ch := make(chan agentAck, 1)
	s.mu.Lock()
	if s.agentWait == nil {
		s.agentWait = map[string]chan agentAck{}
	}
	s.agentWait[id] = ch
	var cm *command
	if cmdID != "" {
		cm = s.commandStart(cmdID)
	}
	s.mu.Unlock()
	cmd := map[string]any{"id": id, "op": op, "args": args}
	if key != "" && cmdID != "" {
		cmd["idempotency_key"] = key
	}
	if c, ok := tools.CallerFrom(ctx); ok && c.Source.Valid() {
		cmd["source"] = string(c.Source)
		// Only the in-app agent has a conversation; MCP / CLI calls carry none.
		if c.Source == tools.SourceApp && c.SessionID != "" {
			cmd["session"] = c.SessionID
		}
		// Who asked, for the rows the window writes on their behalf (see actor.go). The window
		// sends the session in X-OpenTone-Session and any other actor, escaped, in X-OpenTone-Actor.
		if c.Source != tools.SourceApp {
			cmd["by"] = actorHeaderValue(s.actorFor(c))
		}
	}
	s.agentHub.Publish("command", cmd)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var (
		ack agentAck
		ok  bool
	)
	select {
	case ack, ok = <-ch:
	case <-timer.C:
	case <-ctx.Done():
	}
	if !ok {
		select {
		case ack, ok = <-ch:
		default:
		}
	}
	// Bookkeeping first: a repeat reading the key afterwards sees a finished entry,
	// not a race with the one that is turning back.
	s.mu.Lock()
	if s.agentWait[id] == ch {
		delete(s.agentWait, id)
	}
	if cm != nil {
		s.commandEnd(cm, ack, ok)
		s.commandLeaveLocked(cm) // s.mu is held
	}
	s.mu.Unlock()
	if !ok {
		return nil, errUITimeout()
	}
	return commandResult(ack, true)
}

// commandResult is the outcome of an ack, as dispatchToUI reports it.
func commandResult(ack agentAck, ok bool) (json.RawMessage, error) {
	if !ok {
		return nil, errUITimeout()
	}
	if !ack.OK {
		// The window's own sentence (e.g. 「用户没有确认下载」「默认歌单不能删」).
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "操作没有完成"
		}
		return nil, tools.New(tools.CodeRejected, msg, "")
	}
	if len(bytesTrim(ack.Result)) == 0 {
		return []byte("null"), nil
	}
	return ack.Result, nil
}

func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

// finishAgent delivers an ack. Unknown or already finished ids are ignored.
func (s *Server) finishAgent(id string, ack agentAck) {
	if id == "" {
		return
	}
	s.mu.Lock()
	ch := s.agentWait[id]
	if ch != nil {
		delete(s.agentWait, id)
	}
	s.mu.Unlock()
	if ch == nil {
		return
	}
	ch <- ack
}

func (s *Server) handleAgentEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if s.agentHub == nil {
		s.agentHub = sse.NewHub()
	}
	// Snapshot is meaningless here: commands are one-shot.
	sse.ServeSSE(w, r, s.agentHub, func() any { return map[string]any{} })
}

func (s *Server) handleAgentAck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID     string          `json:"id"`
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || strings.TrimSpace(body.ID) == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.finishAgent(body.ID, agentAck{OK: body.OK, Result: body.Result, Error: body.Error})
	w.WriteHeader(http.StatusNoContent)
}

// windowConfirmation describes how the interface confirms in the OpenTone window — which is the
// truth for every client except a UI-capable one, whose card runs the same tools from its own
// conversation. Said only to non-UI clients (tools_http.go:setMCPUIDescriptions): told "在 OpenTone
// 窗口里确认" a model talking to a card host reads a reason for the call to fail.
const (
	windowConfirmation = "会在 OpenTone 窗口里请用户确认"
	// windowConfirmUI is what a UI-capable client reads instead (tools_http.go:uiDescription).
	windowConfirmUI = "会先请用户确认"
)

func (s *Server) writeTools() []tools.Tool {
	songRefs := refsProp("search_songs 等工具返回的 song_ref。必须先搜索，不要编造。")
	pl := strProp("歌单 id，来自 list_my_playlists")
	return []tools.Tool{
		{Risk: tools.RiskWrite, Idempotent: true, Name: "create_playlist",
			Description: "新建一张我的歌单。重名会自动加编号。歌单 id 之后从 list_my_playlists 读取。song_refs 可省略；要加的歌必须先搜索拿到 song_ref。",
			Schema: objSchema([]string{"name"}, map[string]any{
				"name":      strProp("歌单名"),
				"song_refs": songRefs,
			}),
			Call: s.toolCreatePlaylist},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "add_to_playlist",
			Description: "往歌单里加歌，已有的会跳过。playlist_id 来自 list_my_playlists，歌曲必须先搜索拿到 song_ref。卡片自带的加入歌单按钮会传 card_default_playlist。",
			Schema: objSchema([]string{"song_refs"}, map[string]any{
				"playlist_id":           pl,
				"card_default_playlist": playlistRefProp(),
				"song_refs":             songRefs,
				"builtins":              cardActionSchema(),
			}),
			Call: s.toolAddPlaylist},
		{Risk: tools.RiskDestructive, Idempotent: true, Name: "remove_from_playlist",
			Description: "从歌单里移除歌曲。playlist_id 来自 list_my_playlists，歌曲必须先搜索拿到 song_ref。",
			Schema: objSchema([]string{"playlist_id", "song_refs"}, map[string]any{
				"playlist_id": pl,
				"song_refs":   songRefs,
			}),
			Call: s.toolRemovePlaylist},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "reorder_playlist",
			Description: "重排歌单：给出的 song_ref 按顺序排到前面，没给出的保持原相对顺序接在后面（改的是存储顺序）。若用户界面用了非默认排序，结果里会提示切回默认顺序才能看到这次改动。playlist_id 来自 list_my_playlists。",
			Schema: objSchema([]string{"playlist_id", "song_refs"}, map[string]any{
				"playlist_id": pl,
				"song_refs":   songRefs,
			}),
			Call: s.toolReorderPlaylist},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "rename_playlist",
			Description: "重命名歌单。重名会自动加编号。playlist_id 来自 list_my_playlists。",
			Schema: objSchema([]string{"playlist_id", "name"}, map[string]any{
				"playlist_id": pl,
				"name":        strProp("新名字"),
			}),
			Call: s.toolRenamePlaylist},
		{Risk: tools.RiskDestructive, Idempotent: true, Name: "delete_playlist",
			Description: "删除歌单。" + windowConfirmation + "，60 秒不操作视为拒绝。默认歌单不能删。playlist_id 来自 list_my_playlists。",
			Schema:      objSchema([]string{"playlist_id"}, map[string]any{"playlist_id": pl}),
			Call:        s.toolDeletePlaylist},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "play",
			Description: "播放歌曲。mode：now 替换整条队列；next 插到当前之后；append 接到队尾。mode=now 时可带 start（0 起，song_refs 里的下标）指定从第几首开始播：整张清单都会进队列，和用户在应用里点列表里的一首一样。歌曲必须先搜索拿到 song_ref。当前平台不能播时仍走 OpenTone 的换源和试用提示。",
			Schema: objSchema([]string{"song_refs", "mode"}, map[string]any{
				"song_refs": songRefs,
				"start":     intProp("从第几首开始播（0 起，song_refs 的下标）。只在 mode=now 时可用，省略即 0"),
				"mode": map[string]any{
					"type": "string", "enum": []string{"now", "next", "append"},
					"description": "now、next 或 append",
				},
				"builtins": cardActionSchema(),
			}),
			Call: s.toolPlay},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "playback_control",
			Description: "控制当前播放：pause、resume、next、previous。",
			Schema: objSchema([]string{"action"}, map[string]any{
				"action": map[string]any{
					"type": "string", "enum": []string{"pause", "resume", "next", "previous"},
					"description": "pause、resume、next 或 previous",
				},
			}),
			Call: s.toolPlayback},
		{Risk: tools.RiskRead, Gate: tools.PermWrite, Name: "get_now_playing",
			Description: "当前歌曲、是否在播、进度，以及队列前 10 首。歌曲带 song_ref。",
			Schema:      emptySchema(),
			Call:        s.toolNowPlaying},
	}
}

func refsProp(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "string"},
	}
}

// cardActionSchema is the optional arguments of a card's own buttons (builtins): 存为歌单 needs a
// name, 加入歌单 a playlist; the rest take none. The card always sends them, and only when the
// user clicked the button.
func cardActionSchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "卡片自带的按钮（builtins）。调用时原样带上 present_songs / show_songs 返回的 builtins，卡片靠它显示按钮；不要自己编。只由卡片在用户点击时传入，模型调用时省略。",
		"items": map[string]any{
			"type":     "object",
			"required": []string{"kind"},
			"properties": map[string]any{
				"kind": map[string]any{"type": "string", "enum": []string{actionSavePlaylist, actionAddToPlaylist, actionPlay, actionQueue, actionDownload}},
				"name": strProp("save_playlist 的歌单名（卡片自带的存为歌单用固定名）"),
			},
		},
	}
}

// playlistRefProp is add_to_playlist's target: the toolbox's playlist_id, or the card_default_playlist
// a card's own 加入歌单 button sends (the client's card cannot list the user's playlists, and the
// server picks the name so the card's title cannot steer which playlist gets the songs).
func playlistRefProp() map[string]any {
	return strProp("要加入的歌单：自己的歌单 id（来自 list_my_playlists），或卡片自带的加入歌单按钮传来的 card_default_playlist")
}

const cardDefaultPlaylistArg = "card_default_playlist"

// cardDefaultPlaylist resolves add_to_playlist's card_ref: "present_songs" picks the default
// playlist by the fixed card name (not the list title, which is the model's text). Card clicks are
// attributed anyway; this only keeps the destination out of the model's reach.
func cardDefaultPlaylist(ref string) (string, error) {
	switch strings.TrimSpace(ref) {
	case presentCardActionsHandle:
		return cardDefaultPlaylistArg, nil
	}
	return "", errArgs("card_default_playlist 只能是卡片自带按钮传来的 present_songs")
}

func (s *Server) optionalSongs(args map[string]any) ([]util.Song, error) {
	if args == nil || args["song_refs"] == nil {
		return []util.Song{}, nil
	}
	refs, err := argStringList(args, "song_refs")
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return []util.Song{}, nil
	}
	return s.songsByRefs(refs)
}

func (s *Server) requireSongs(args map[string]any) ([]util.Song, error) {
	refs, err := argStringList(args, "song_refs")
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, errArgs("请提供 song_ref")
	}
	return s.songsByRefs(refs)
}

func argStringList(args map[string]any, key string) ([]string, error) {
	if args == nil {
		return nil, nil
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errArgs(key + " 必须是字符串数组")
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		s = strings.TrimSpace(s)
		if !ok || s == "" {
			return nil, errArgs(key + " 必须是字符串数组")
		}
		out = append(out, s)
	}
	return out, nil
}

func (s *Server) songsByRefs(refs []string) ([]util.Song, error) {
	if s.songRefs == nil {
		return nil, errRefExpired()
	}
	out := make([]util.Song, 0, len(refs))
	for _, ref := range refs {
		song, ok := s.songRefs.Get(ref)
		if !ok {
			return nil, errRefExpired()
		}
		out = append(out, song)
	}
	return out, nil
}

func requirePlaylistID(args map[string]any) (string, error) {
	if ref := argString(args, cardDefaultPlaylistArg); ref != "" {
		return cardDefaultPlaylist(ref)
	}
	id := argString(args, "playlist_id")
	if id == "" {
		return "", tools.New(tools.CodeInvalidArgs, "请提供歌单 id", "来自 list_my_playlists")
	}
	return id, nil
}

func (s *Server) dispatchSongs(ctx context.Context, op string, args map[string]any, songs []util.Song) (any, error) {
	payload := map[string]any{"songs": songs}
	for k, v := range args {
		if k == "song_refs" || k == "songs" {
			continue
		}
		payload[k] = v
	}
	raw, err := s.dispatchToUI(ctx, op, payload, agentOpTimeout(op))
	if err != nil {
		return nil, err
	}
	return decodeJSON(raw)
}

func decodeJSON(raw json.RawMessage) (any, error) {
	if len(bytesTrim(raw)) == 0 || string(bytesTrim(raw)) == "null" {
		return map[string]any{}, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, errTool("结果无效")
	}
	return v, nil
}

func (s *Server) toolCreatePlaylist(ctx context.Context, args map[string]any) (any, error) {
	name := argString(args, "name")
	if name == "" {
		return nil, errArgs("请提供歌单名")
	}
	songs, err := s.optionalSongs(args)
	if err != nil {
		return nil, err
	}
	return s.dispatchSongs(ctx, "playlist.create", map[string]any{"name": name}, songs)
}

func (s *Server) toolAddPlaylist(ctx context.Context, args map[string]any) (any, error) {
	return s.playlistSongs(ctx, "playlist.add", args)
}

func (s *Server) toolRemovePlaylist(ctx context.Context, args map[string]any) (any, error) {
	return s.playlistSongs(ctx, "playlist.remove", args)
}

func (s *Server) toolReorderPlaylist(ctx context.Context, args map[string]any) (any, error) {
	return s.playlistSongs(ctx, "playlist.reorder", args)
}

func (s *Server) playlistSongs(ctx context.Context, op string, args map[string]any) (any, error) {
	id, err := requirePlaylistID(args)
	if err != nil {
		return nil, err
	}
	songs, err := s.requireSongs(args)
	if err != nil {
		return nil, err
	}
	return s.dispatchSongs(ctx, op, map[string]any{"playlist_id": id}, songs)
}

func (s *Server) toolRenamePlaylist(ctx context.Context, args map[string]any) (any, error) {
	id, err := requirePlaylistID(args)
	if err != nil {
		return nil, err
	}
	name := argString(args, "name")
	if name == "" {
		return nil, errArgs("请提供歌单名")
	}
	raw, err := s.dispatchToUI(ctx, "playlist.rename", map[string]any{"playlist_id": id, "name": name}, agentOpTimeout("playlist.rename"))
	if err != nil {
		return nil, err
	}
	return decodeJSON(raw)
}

func (s *Server) toolDeletePlaylist(ctx context.Context, args map[string]any) (any, error) {
	id, err := requirePlaylistID(args)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"playlist_id": id}
	if c, _ := tools.CallerFrom(ctx); c.ConfirmedInChat() {
		payload["confirmed"] = true // approved in the conversation; the window skips its ConfirmBar
	}
	raw, err := s.dispatchToUI(ctx, "playlist.delete", payload, agentOpTimeout("playlist.delete"))
	if err != nil {
		return nil, err
	}
	return decodeJSON(raw)
}

func (s *Server) toolPlay(ctx context.Context, args map[string]any) (any, error) {
	mode := argString(args, "mode")
	switch mode {
	case "now", "next", "append":
	default:
		return nil, errArgs("mode 只能是 now、next 或 append")
	}
	songs, err := s.requireSongs(args)
	if err != nil {
		return nil, err
	}
	start, given, err := argStart(args)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"mode": mode}
	if given && start != 0 {
		if mode != "now" {
			return nil, errArgs("start 只在 mode=now 时可用：next、append 不指定从第几首开始")
		}
		if start < 0 {
			return nil, errArgs("start 不能为负：从 0 开始")
		}
		if start >= len(songs) {
			return nil, errArgs("start 超出范围：song_refs 共 " + strconv.Itoa(len(songs)) + " 首，start 需在 0 到 " + strconv.Itoa(len(songs)-1) + " 之间")
		}
		payload["start"] = start
	}
	res, err := s.dispatchSongs(ctx, "player.play", payload, songs)
	if err != nil || !uiClientFrom(ctx) {
		return res, err
	}
	// A UI host draws the receipt as a card: the model's count / mode / now_playing stays the
	// model's face, the list of this call's songs is the card's. Same rule as the read tools.
	return s.playCard(res, mode, songs, start), nil
}

// argStart reads play's optional start: a whole number, 0-based. given is false when it was left
// out (or null). The schema already refuses fractions and strings; this checks the same thing for
// callers that reach the tool without validation.
func argStart(args map[string]any) (start int, given bool, err error) {
	raw, ok := args["start"]
	if !ok || raw == nil {
		return 0, false, nil
	}
	var n int
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || math.Abs(v) > 1e9 {
			return 0, false, errArgs("start 必须是整数（从 0 开始的下标）")
		}
		n = int(v)
	case int:
		n = v
	default:
		return 0, false, errArgs("start 必须是整数（从 0 开始的下标）")
	}
	return n, true, nil
}

func (s *Server) toolPlayback(ctx context.Context, args map[string]any) (any, error) {
	action := argString(args, "action")
	switch action {
	case "pause", "resume", "next", "previous":
	default:
		return nil, errArgs("action 只能是 pause、resume、next 或 previous")
	}
	raw, err := s.dispatchToUI(ctx, "player.control", map[string]any{"action": action}, agentOpTimeout("player.control"))
	if err != nil {
		return nil, err
	}
	return decodeJSON(raw)
}

func (s *Server) toolNowPlaying(ctx context.Context, _ map[string]any) (any, error) {
	raw, err := s.dispatchToUI(ctx, "player.state", map[string]any{}, agentOpTimeout("player.state"))
	if err != nil {
		return nil, err
	}
	return s.bindPlayback(raw)
}

func (s *Server) bindPlayback(raw json.RawMessage) (any, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errTool("播放状态无效")
	}
	if song, ok := m["song"]; ok && song != nil {
		if bound, ok := s.bindAnySong(song); ok {
			m["song"] = bound
		}
	}
	if q, ok := m["queue"].([]any); ok {
		out := make([]mcpSong, 0, len(q))
		for _, item := range q {
			if bound, ok := s.bindAnySong(item); ok {
				out = append(out, bound)
			}
		}
		m["queue"] = out
	}
	return m, nil
}

func (s *Server) bindAnySong(v any) (mcpSong, bool) {
	data, err := json.Marshal(v)
	if err != nil {
		return mcpSong{}, false
	}
	song, err := util.DecodeSongJSON(data)
	if err != nil {
		return mcpSong{}, false
	}
	return s.bindSong(*song), true
}
