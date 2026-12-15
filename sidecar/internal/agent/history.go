package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// H1f: the assistant can read earlier conversations (list_sessions, read_session). A conversation is
// the only history OpenTone keeps of who did what, so these two functions turn stored rows into a
// compact, bounded text view: what was said, which tools were called with what, what came back in one
// line (the same summarize() compaction uses). Nothing here writes.

const (
	// DefaultListLimit / MaxListLimit: sessions per list_sessions call.
	DefaultListLimit = 20
	MaxListLimit     = 50
	// DefaultReadLimit / MaxReadLimit: messages per read_session call.
	DefaultReadLimit = 40
	MaxReadLimit     = 100

	// readBudget is the most characters (runes) of text one read_session result carries. When the page
	// would be longer it stops early and next_from says where to go on.
	readBudget = 12000

	userTextRunes   = 600
	replyTextRunes  = 800
	resultRunes     = 360
	argsRunes       = 200
	compactionRunes = 400
	previewRunes    = 50
	snippetBefore   = 30
	snippetAfter    = 50
	maxTerms        = 5
	maxCandidates   = 200
	namesInResult   = 10
)

const timeLayout = "2006-01-02 15:04"

func fmtTime(ms int64) string { return time.UnixMilli(ms).Format(timeLayout) }

// clipText collapses whitespace and cuts to n runes.
func clipText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// SessionHit is one row of list_sessions.
type SessionHit struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Created string `json:"created"`
	Updated string `json:"updated"`
	// Match is where the query was found (a short excerpt); empty when there was no query.
	Match string `json:"match,omitempty"`
	// Preview is how the conversation began (the user's first message).
	Preview string `json:"preview,omitempty"`
}

// ListQuery is what list_sessions asks for.
type ListQuery struct {
	Query     string
	SinceMs   int64
	ExcludeID string
	Limit     int
}

// ClampLimit returns def for n <= 0 and max for anything above it.
func ClampLimit(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func queryTerms(q string) []string {
	terms := strings.Fields(q)
	if len(terms) > maxTerms {
		terms = terms[:maxTerms]
	}
	return terms
}

type textRow struct {
	who  string // 用户 / 助手
	text string
}

// visibleTexts decodes what a user or assistant said. Hidden hints the runtime wrote for itself are
// left out; what the interface told the model about a click or an undo stays.
func visibleTexts(rows []store.AgentMessage) []textRow {
	var out []textRow
	for _, row := range rows {
		var rec record
		if json.Unmarshal(row.Payload, &rec) != nil {
			continue
		}
		if rec.UI != nil && rec.UI.Hidden && rec.UI.Kind == "" {
			continue
		}
		t := rec.Text()
		if strings.TrimSpace(t) == "" {
			continue
		}
		who := "助手"
		if row.Role == "user" {
			who = "用户"
		}
		out = append(out, textRow{who: who, text: t})
	}
	return out
}

func foldRunes(s string) []rune {
	r := []rune(s)
	for i := range r {
		r[i] = unicode.ToLower(r[i])
	}
	return r
}

func indexRunes(hay, needle []rune) int {
	if len(needle) == 0 {
		return 0
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		match := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func containsFold(text, term string) bool { return indexRunes(foldRunes(text), foldRunes(term)) >= 0 }

// excerpt is a short piece of text around the first occurrence of term.
func excerpt(text, term string) string {
	orig := []rune(text)
	n := foldRunes(term)
	i := indexRunes(foldRunes(text), n)
	if i < 0 {
		return ""
	}
	start := max(0, i-snippetBefore)
	end := min(len(orig), i+len(n)+snippetAfter)
	s := strings.Join(strings.Fields(string(orig[start:end])), " ")
	if start > 0 {
		s = "…" + s
	}
	if end < len(orig) {
		s += "…"
	}
	return s
}

// matchTerms reports whether every term is in the title or in some message, and an excerpt of where.
func matchTerms(terms []string, title string, texts []textRow) (string, bool) {
	snippet := ""
	for _, term := range terms {
		found := containsFold(title, term)
		for _, tr := range texts {
			if containsFold(tr.text, term) {
				if snippet == "" {
					snippet = tr.who + "：" + excerpt(tr.text, term)
				}
				found = true
				break
			}
		}
		if !found {
			return "", false
		}
	}
	if snippet == "" {
		snippet = "标题匹配"
	}
	return snippet, true
}

// ListSessions lists live sessions (never soft-deleted ones, never ExcludeID), most recently updated
// first. With a query every word must be in the title or in something the user or the assistant said.
func ListSessions(db *store.DB, q ListQuery) ([]SessionHit, error) {
	limit := ClampLimit(q.Limit, DefaultListLimit, MaxListLimit)
	terms := queryTerms(q.Query)
	candLimit := limit
	if len(terms) > 0 {
		candLimit = maxCandidates
	}
	cands, err := db.FindAgentSessions(store.AgentSessionFilter{Terms: terms, SinceMs: q.SinceMs, ExcludeID: q.ExcludeID, Limit: candLimit})
	if err != nil {
		return nil, err
	}
	hits := []SessionHit{}
	for _, c := range cands {
		if len(hits) >= limit {
			break
		}
		textLimit := 6 // enough to find how it began
		if len(terms) > 0 {
			textLimit = 0
		}
		rows, err := db.AgentTextMessages(c.ID, textLimit)
		if err != nil {
			return nil, err
		}
		texts := visibleTexts(rows)
		hit := SessionHit{ID: c.ID, Title: c.Title, Created: fmtTime(c.CreatedAt), Updated: fmtTime(c.UpdatedAt)}
		if len(terms) > 0 {
			snip, ok := matchTerms(terms, c.Title, texts)
			if !ok {
				continue
			}
			hit.Match = snip
		}
		for _, tr := range texts {
			if tr.who == "用户" {
				if p := clipText(tr.text, previewRunes); p != c.Title {
					hit.Preview = p
				}
				break
			}
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// DigestCall is a tool call of an assistant message: its name and a short rendering of the arguments.
type DigestCall struct {
	Name string `json:"name"`
	Args string `json:"args,omitempty"`
}

// DigestMessage is one stored message as read_session shows it.
type DigestMessage struct {
	Seq  int    `json:"seq"`
	Role string `json:"role"` // user | assistant | tool | compaction
	At   string `json:"at,omitempty"`
	Text string `json:"text,omitempty"`
	// Hidden: the chat does not draw it. Kind says what it is: card_action or undo (what the user did
	// in the interface), hint (the runtime's own wrap-up note), compaction (the summary that replaced
	// older messages for the model; the originals are still listed).
	Hidden    bool         `json:"hidden,omitempty"`
	Kind      string       `json:"kind,omitempty"`
	Queued    bool         `json:"queued,omitempty"`
	Calls     []DigestCall `json:"tool_calls,omitempty"`
	Name      string       `json:"name,omitempty"`
	Result    string       `json:"result,omitempty"`
	OK        *bool        `json:"ok,omitempty"`
	Approval  string       `json:"approval,omitempty"`
	Cancelled bool         `json:"cancelled,omitempty"`
	Failed    string       `json:"failed,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	Model     string       `json:"model,omitempty"`
}

// SessionRead is the result of read_session.
type SessionRead struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Created string `json:"created"`
	Updated string `json:"updated"`
	// Total is how many messages the session has; From is the first seq asked for.
	Total    int             `json:"total"`
	From     int             `json:"from"`
	Messages []DigestMessage `json:"messages"`
	// NextFrom is the seq to ask for next; zero when the end was reached.
	NextFrom int `json:"next_from,omitempty"`
}

// ReadSession returns a page of a live session, or nil when there is no such session (or it was deleted).
func ReadSession(db *store.DB, id string, from, limit int) (*SessionRead, error) {
	sess, err := db.AgentSession(id)
	if err != nil || sess == nil {
		return nil, err
	}
	limit = ClampLimit(limit, DefaultReadLimit, MaxReadLimit)
	if from < 0 {
		from = 0
	}
	total, err := db.AgentMessageCount(id)
	if err != nil {
		return nil, err
	}
	rows, err := db.AgentMessagesFrom(id, from, limit+1)
	if err != nil {
		return nil, err
	}
	out := &SessionRead{ID: sess.ID, Title: sess.Title, Created: fmtTime(sess.CreatedAt), Updated: fmtTime(sess.UpdatedAt),
		Total: total, From: from, Messages: []DigestMessage{}}
	spent := 0
	for i, row := range rows {
		if i >= limit {
			out.NextFrom = row.Seq
			break
		}
		m, cost := digestRow(row)
		if spent > 0 && spent+cost > readBudget {
			out.NextFrom = row.Seq
			break
		}
		spent += cost
		out.Messages = append(out.Messages, m)
	}
	return out, nil
}

// digestRow renders one stored row and says how many characters of text it carries.
func digestRow(row store.AgentMessage) (DigestMessage, int) {
	m := DigestMessage{Seq: row.Seq, Role: row.Role}
	if row.Role == "compaction" {
		m.Hidden, m.Kind = true, "compaction"
		var p compactionPayload
		if json.Unmarshal(row.Payload, &p) == nil {
			for _, pm := range p.Messages {
				if isCompactionSummary(pm) {
					m.Text = clipText(strings.TrimPrefix(pm.Text(), compactionSummaryPrefix), compactionRunes)
					break
				}
			}
		}
		return m, utf8.RuneCountInString(m.Text)
	}
	var rec record
	if json.Unmarshal(row.Payload, &rec) != nil {
		m.Text = "（这条记录无法读取）"
		return m, utf8.RuneCountInString(m.Text)
	}
	ui := rec.UI
	cost := 0
	switch rec.Role {
	case "user":
		m.At = fmtTime(row.CreatedAt)
		m.Text = clipText(rec.Text(), userTextRunes)
		if ui != nil {
			m.Queued = ui.Queued
			if ui.Hidden {
				m.Hidden, m.Kind = true, ui.Kind
				if m.Kind == "" {
					m.Kind = "hint"
				}
			}
		}
	case "assistant":
		m.Text = clipText(rec.Text(), replyTextRunes)
		for _, c := range rec.ToolCalls {
			args := digestArgs(c.Function.Arguments)
			m.Calls = append(m.Calls, DigestCall{Name: c.Function.Name, Args: args})
			cost += utf8.RuneCountInString(c.Function.Name + args)
		}
		if ui != nil {
			m.Cancelled, m.Reason, m.Model = ui.Cancelled, ui.Reason, ui.Model
			if ui.Failed != nil {
				m.Failed = ui.Failed.Code
			}
		}
	case "tool":
		if ui != nil {
			m.Name, m.OK, m.Cancelled = ui.Name, ui.OK, ui.Cancelled
			if ui.Approval == "rejected" || ui.Approval == "timeout" {
				m.Approval = ui.Approval
			}
		}
		m.Result = digestResult(&rec)
	default:
		m.Text = clipText(rec.Text(), userTextRunes)
	}
	return m, cost + utf8.RuneCountInString(m.Text+m.Result)
}

// digestArgs is a one-line rendering of tool-call arguments: key=value pairs, long strings cut, lists
// of songs counted (song_refs mean nothing once they expire), short lists of words spelled out.
func digestArgs(raw string) string {
	args, ok := parseArgs(raw)
	if !ok {
		return ""
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		var v string
		switch x := args[k].(type) {
		case string:
			v = clipText(x, 60)
		case []any:
			v = fmt.Sprintf("%d 项", len(x))
			if k != "song_refs" && len(x) <= 5 {
				words := make([]string, 0, len(x))
				for _, e := range x {
					s, isStr := e.(string)
					if !isStr {
						words = nil
						break
					}
					words = append(words, clipText(s, 30))
				}
				if words != nil {
					v = strings.Join(words, "、")
				}
			}
		case map[string]any:
			v = "{…}"
		default:
			b, _ := json.Marshal(x)
			v = string(b)
		}
		parts = append(parts, k+"="+v)
	}
	return clipText(strings.Join(parts, ", "), argsRunes)
}

var gapBeforeSemicolon = regexp.MustCompile(`\s+；`)

// digestResult is one line for a tool message: the error, or compaction's summarize() line without
// the song_refs (they expire; the song names are what a reader wants), or, for results summarize()
// has nothing to count in, the start of the result itself.
func digestResult(rec *record) string {
	ui := rec.UI
	if ui != nil && ui.Error != nil {
		return clipText("出错 "+ui.Error.Code+"："+ui.Error.Message, resultRunes)
	}
	name := ""
	var args any
	if ui != nil {
		name, args = ui.Name, ui.Arguments
	}
	content := rec.Text()
	switch name {
	case "list_sessions", "read_session":
		return "（读了往期会话，内容不重复列出）"
	case "show_songs":
		if line := showSongsLine(content, ui); line != "" {
			return clipText(line, resultRunes)
		}
	}
	rawArgs, _ := json.Marshal(args)
	line := summarize(provider.FunctionCall{Name: name, Arguments: string(rawArgs)}, content)
	line = strings.ReplaceAll(line, keptRefsNote, "；歌曲：")
	line = refPattern.ReplaceAllString(line, "")
	line = gapBeforeSemicolon.ReplaceAllString(line, "；")
	line = strings.TrimSuffix(line, compactMark)
	if i := strings.Index(line, " → 结果"); i >= 0 && strings.TrimSpace(content) != "" {
		line = line[:i] + " → " + content
	}
	return clipText(line, resultRunes)
}

// showSongsLine is what a card showed: its receipt and the first song names.
func showSongsLine(content string, ui *recordUI) string {
	var r map[string]any
	if json.Unmarshal([]byte(content), &r) != nil {
		return ""
	}
	msg, _ := r["message"].(string)
	if ui == nil {
		return msg
	}
	card, _ := ui.Result.(map[string]any)
	songs, _ := card["songs"].([]any)
	var names []string
	for _, s := range songs {
		sm, _ := s.(map[string]any)
		n, _ := sm["name"].(string)
		if n == "" {
			continue
		}
		if a, _ := sm["artist"].(string); a != "" {
			n += " — " + a
		}
		if len(names) < namesInResult {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return msg
	}
	line := msg + "：" + strings.Join(names, "；")
	if len(songs) > len(names) {
		line += fmt.Sprintf(" …等 %d 首", len(songs))
	}
	return line
}
