package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/agent/catalog"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

const (
	defaultContextWindow = 131072
	// MinContextWindow is the smallest contextWindow users may configure (0 = auto).
	MinContextWindow   = 16384
	keepUserRounds     = 2
	watermarkHigh      = 0.75
	watermarkLow       = 0.40
	watermarkEmergency = 0.95
)

const compactionSummaryPrefix = "（以下是此前对话的摘要）"

// compactMark ends every summary line; a message that has it is already compact.
const compactMark = "（已省略详情）"

const (
	keptRefsNote = "；列出的 song_ref 仍可用："
	maxKeptRefs  = 20
)

var refPattern = regexp.MustCompile(`s_[a-z2-7]{12}`)

var listTools = map[string]bool{
	"search_songs": true, "find_songs": true, "get_toplist_songs": true, "get_playlist_songs": true,
	"get_album_songs": true, "get_my_playlist": true, "get_recent_plays": true,
}

// ContextWindow resolves the model context window in tokens: explicit config, the built-in catalog's
// limit.context for this service and model, the builtin table, fallback.
func ContextWindow(cfg Config) int {
	if cfg.ContextWindow > 0 {
		w := cfg.ContextWindow
		if w < MinContextWindow {
			w = MinContextWindow
		}
		return w
	}
	if w := catalog.ContextWindow(cfg.BaseURL, cfg.Model); w > 0 {
		return w
	}
	return builtinContextWindow(cfg.Model)
}

func builtinContextWindow(model string) int {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case m == "deepseek-flash" || m == "deepseek-pro":
		return 1048576
	case strings.Contains(m, "deepseek-v4"):
		return 1048576
	case m == "deepseek-chat" || m == "deepseek-reasoner":
		return 131072
	case strings.Contains(m, "gpt-4.1"):
		return 1047576
	case strings.Contains(m, "gpt-4o"):
		return 128000
	case strings.Contains(m, "qwen3"), strings.Contains(m, "qwen-max"),
		strings.Contains(m, "qwen-plus"), strings.Contains(m, "qwen-turbo"):
		return 131072
	case strings.Contains(m, "kimi"), strings.Contains(m, "moonshot"):
		return 131072
	case strings.Contains(m, "glm-4"):
		return 128000
	default:
		return defaultContextWindow
	}
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

func estimateTextTokens(s string) int {
	var other int
	n := 0
	for _, r := range s {
		if isCJK(r) {
			n++
			continue
		}
		other++
		if other >= 4 {
			n++
			other = 0
		}
	}
	if other > 0 {
		n++
	}
	return n
}

func estimateMessageTokens(m provider.Message) int {
	n := estimateTextTokens(m.Text()) + 4 // role overhead
	for _, c := range m.ToolCalls {
		n += estimateTextTokens(c.Function.Name+c.Function.Arguments) + 8
	}
	if m.ToolCallID != "" {
		n += 4
	}
	return n
}

func estimateMessagesTokens(msgs []provider.Message) int {
	n := 0
	for _, m := range msgs {
		n += estimateMessageTokens(m)
	}
	return n
}

func estimateToolsTokens(defs []provider.ToolDef) int {
	if len(defs) == 0 {
		return 0
	}
	b, err := json.Marshal(defs)
	if err != nil {
		return 0
	}
	return estimateTextTokens(string(b))
}

// estimateInputTokens estimates prompt size for system + tools + history.
// When lastPrompt > 0, history[:atHistoryLen] was in that request; only tail is estimated afresh.
func estimateInputTokens(system string, defs []provider.ToolDef, history []provider.Message, lastPrompt, atHistoryLen int) int {
	if lastPrompt > 0 && atHistoryLen <= len(history) {
		tail := history[atHistoryLen:]
		return lastPrompt + estimateMessagesTokens(tail)
	}
	n := estimateTextTokens(system) + estimateToolsTokens(defs) + estimateMessagesTokens(history)
	return n
}

type compactionPayload struct {
	UpToSeq      int                `json:"upToSeq"`
	Messages     []provider.Message `json:"messages"`
	Level        int                `json:"level"`
	TokensBefore int                `json:"tokensBefore"`
	TokensAfter  int                `json:"tokensAfter"`
}

// modelMessages builds the message list sent to the model from stored rows.
func modelMessages(rows []store.AgentMessage) []provider.Message {
	prefix := []provider.Message(nil)
	afterSeq := 0
	for _, row := range rows {
		if row.Role != "compaction" {
			continue
		}
		var p compactionPayload
		if json.Unmarshal(row.Payload, &p) == nil {
			prefix = p.Messages
			afterSeq = p.UpToSeq
		}
	}
	out := append([]provider.Message(nil), prefix...)
	// An interface note (H1d) can be written while a tool round is still open: after the assistant's
	// tool_calls and before some of its results. A user message there makes providers answer 400, so a
	// note waits until the round has all its results (or the next message ends it). The move is the same
	// on every read and only ever pushes a note later, so the prefix the model saw is never rewritten.
	var held []provider.Message
	open := map[string]bool{}
	for _, row := range rows {
		if row.Seq <= afterSeq || row.Role == "compaction" {
			continue
		}
		var rec record
		if json.Unmarshal(row.Payload, &rec) != nil {
			continue
		}
		msg := rec.Message
		switch {
		case rec.isNote():
			if len(open) > 0 {
				held = append(held, msg)
				continue
			}
		case msg.Role == "tool":
			delete(open, msg.ToolCallID)
			out = append(out, msg)
			if len(open) == 0 && len(held) > 0 {
				out = append(out, held...)
				held = nil
			}
			continue
		default:
			out = append(out, held...)
			held = nil
			open = map[string]bool{}
			for _, c := range msg.ToolCalls {
				open[c.ID] = true
			}
		}
		out = append(out, msg)
	}
	out = append(out, held...)
	return replayableArgs(fillOrphans(out))
}

// replayableArgs returns msgs where every tool call's arguments are a JSON object: a call whose
// arguments were cut off or malformed (its result already says so) is replayed with "{}", since
// providers reject a history with invalid JSON there (D-38). Stored rows are not changed, and the
// rewrite is the same on every read, so the cached prefix stays stable.
func replayableArgs(msgs []provider.Message) []provider.Message {
	var out []provider.Message
	for i, m := range msgs {
		if m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		var calls []provider.ToolCall
		for j, c := range m.ToolCalls {
			if _, ok := parseArgs(c.Function.Arguments); ok {
				continue
			}
			if calls == nil {
				calls = append([]provider.ToolCall(nil), m.ToolCalls...)
			}
			calls[j].Function.Arguments = "{}"
		}
		if calls == nil {
			continue
		}
		if out == nil {
			out = append([]provider.Message(nil), msgs...)
		}
		out[i].ToolCalls = calls
	}
	if out == nil {
		return msgs
	}
	return out
}

func modelMessagesUpTo(rows []store.AgentMessage, maxSeq int) []provider.Message {
	if maxSeq <= 0 {
		return nil
	}
	filtered := make([]store.AgentMessage, 0, len(rows))
	for _, row := range rows {
		if row.Seq <= maxSeq {
			filtered = append(filtered, row)
		}
	}
	return modelMessages(filtered)
}

func lastCompactionSeq(rows []store.AgentMessage) int {
	last := 0
	for _, row := range rows {
		if row.Role == "compaction" && row.Seq > last {
			last = row.Seq
		}
	}
	return last
}

func lastPromptFromRows(rows []store.AgentMessage) (prompt int, historyLen int) {
	afterCompaction := lastCompactionSeq(rows)
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role != "assistant" || rows[i].Seq <= afterCompaction {
			continue
		}
		var rec record
		if json.Unmarshal(rows[i].Payload, &rec) != nil || rec.UI == nil || rec.UI.Usage == nil {
			continue
		}
		if rec.UI.Usage.PromptTokens > 0 {
			partial := modelMessagesUpTo(rows, rows[i].Seq-1)
			return rec.UI.Usage.PromptTokens, len(partial)
		}
	}
	return 0, 0
}

func userRoundStarts(msgs []provider.Message) []int {
	var idx []int
	for i, m := range msgs {
		if m.Role == "user" {
			idx = append(idx, i)
		}
	}
	return idx
}

// compactLevel1 keeps the last keepUserRounds user rounds intact; older tool results become summarize() lines.
func compactLevel1(msgs []provider.Message) []provider.Message {
	out := append([]provider.Message(nil), msgs...)
	if len(out) == 0 {
		return out
	}
	calls := map[string]provider.FunctionCall{}
	for _, m := range out {
		for _, c := range m.ToolCalls {
			calls[c.ID] = c.Function
		}
	}
	starts := userRoundStarts(out)
	keepFrom := 0
	if len(starts) > keepUserRounds {
		keepFrom = starts[len(starts)-keepUserRounds]
	}
	for i, m := range out {
		if m.Role != "tool" || i >= keepFrom {
			continue
		}
		call := calls[m.ToolCallID]
		line := summarize(call, m.Text())
		if utf8.RuneCountInString(line) >= utf8.RuneCountInString(m.Text()) {
			continue
		}
		m.Content = provider.Str(line)
		out[i] = m
	}
	return out
}

func isCompactionSummary(m provider.Message) bool {
	return m.Role == "user" && strings.HasPrefix(m.Text(), compactionSummaryPrefix)
}

// dropEarliestRoundKeepingLast removes the earliest non-summary user round, never the last user round.
func dropEarliestRoundKeepingLast(msgs []provider.Message) ([]provider.Message, bool) {
	var starts []int
	for i, m := range msgs {
		if m.Role == "user" && !isCompactionSummary(m) {
			starts = append(starts, i)
		}
	}
	if len(starts) <= 1 {
		return msgs, false
	}
	first, second := starts[0], starts[1]
	return append(append([]provider.Message(nil), msgs[:first]...), msgs[second:]...), true
}

func dropUntilTarget(system string, defs []provider.ToolDef, msgs []provider.Message, target int) []provider.Message {
	out := append([]provider.Message(nil), msgs...)
	for estimateInputTokens(system, defs, out, 0, 0) > target {
		var ok bool
		out, ok = dropEarliestRoundKeepingLast(out)
		if !ok {
			break
		}
	}
	return out
}

func roundTextForSummary(msgs []provider.Message, from, to int) string {
	var b strings.Builder
	for i := from; i < to && i < len(msgs); i++ {
		m := msgs[i]
		switch m.Role {
		case "user":
			b.WriteString("用户：")
			b.WriteString(m.Text())
			b.WriteByte('\n')
		case "assistant":
			if t := m.Text(); t != "" {
				b.WriteString("助手：")
				b.WriteString(t)
				b.WriteByte('\n')
			}
			for _, c := range m.ToolCalls {
				b.WriteString("调用 ")
				b.WriteString(c.Function.Name)
				b.WriteByte('\n')
			}
		case "tool":
			t := m.Text()
			if len(t) > 400 {
				t = string([]rune(t)[:399]) + "…"
			}
			b.WriteString("工具结果：")
			b.WriteString(t)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

const summarySystem = "你是 OpenTone 对话压缩器。根据下面的历史片段，用中文写一段结构化摘要，涵盖：用户的目标与口味/约束；已经做过的事（建了哪些歌单、加了哪些歌、展示过什么）；仍可用的 song_ref 及对应歌名；未完成的事。只输出摘要正文，不要标题。"

// summarize is the one line a compacted tool result becomes.
func summarize(call provider.FunctionCall, content string) string {
	name := call.Name
	if name == "" {
		name = "工具"
	}
	var args map[string]any
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	label := name
	if what := argLabel(args); what != "" {
		label += "「" + what + "」"
	}
	var r map[string]any
	if json.Unmarshal([]byte(content), &r) != nil || r == nil {
		return label + " → 结果" + compactMark
	}
	count := ""
	switch {
	case name == "find_songs":
		found, _ := r["found"].(float64)
		res, _ := r["results"].([]any)
		count = fmt.Sprintf("找到 %d/%d 首", int(found), len(res))
	case name == "search_songs":
		if a, ok := r["songs"].([]any); ok {
			count = fmt.Sprintf("%d 组", len(a))
		}
	case name == "list_sessions":
		if a, ok := r["sessions"].([]any); ok {
			count = fmt.Sprintf("%d 个会话", len(a))
		}
	case name == "read_session":
		if a, ok := r["messages"].([]any); ok {
			count = fmt.Sprintf("%d 条消息", len(a))
		}
	default:
		if a, ok := r["songs"].([]any); ok {
			count = fmt.Sprintf("%d 首", len(a))
		} else if a, ok := r["plays"].([]any); ok {
			count = fmt.Sprintf("%d 条", len(a))
		}
	}
	if count == "" {
		count = "结果"
	}
	return label + " → " + count + keptSongs(r) + compactMark
}

func keptSongs(r map[string]any) string {
	var items []string
	seen := map[string]bool{}
	total := 0
	var walk func(v any, name, artist string)
	walk = func(v any, name, artist string) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e, name, artist)
			}
		case map[string]any:
			if n, ok := x["name"].(string); ok && n != "" {
				name = n
				artist, _ = x["artist"].(string)
			}
			if ref, ok := x["song_ref"].(string); ok && refPattern.MatchString(ref) && !seen[ref] {
				seen[ref] = true
				total++
				if len(items) < maxKeptRefs {
					item := ref
					if name != "" {
						who := ""
						if artist != "" {
							who = " — " + artist
						}
						item = name + who + " " + ref
					}
					items = append(items, item)
				}
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if k != "song_ref" {
					walk(x[k], name, artist)
				}
			}
		}
	}
	walk(r, "", "")
	if len(items) == 0 {
		return ""
	}
	out := keptRefsNote + strings.Join(items, "；")
	if more := total - len(items); more > 0 {
		out += fmt.Sprintf(" …等 %d 首未列出", more)
	}
	return out
}

func argLabel(args map[string]any) string {
	if args == nil {
		return ""
	}
	clip := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if utf8.RuneCountInString(s) > 40 {
			return string([]rune(s)[:39]) + "…"
		}
		return s
	}
	if q, ok := args["query"].(string); ok && q != "" {
		return clip(q)
	}
	if qs, ok := args["queries"].([]any); ok && len(qs) > 0 {
		parts := make([]string, 0, len(qs))
		for _, q := range qs {
			if s, ok := q.(string); ok {
				parts = append(parts, s)
			}
		}
		return clip(strings.Join(parts, "、"))
	}
	for _, k := range []string{"playlist_id", "id", "song_ref", "session_id"} {
		if v, ok := args[k].(string); ok && v != "" {
			return clip(v)
		}
	}
	return ""
}
