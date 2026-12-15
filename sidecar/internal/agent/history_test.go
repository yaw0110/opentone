package agent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

func histDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func put(t *testing.T, db *store.DB, sid string, rec record) {
	t.Helper()
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendAgentMessage(sid, rec.Role, raw); err != nil {
		t.Fatal(err)
	}
}

func say(t *testing.T, db *store.DB, sid, user, reply string) {
	t.Helper()
	put(t, db, sid, record{Message: msg("user", user)})
	put(t, db, sid, record{Message: msg("assistant", reply)})
}

func session(t *testing.T, db *store.DB, id, title string) {
	t.Helper()
	if _, err := db.CreateAgentSession(id, title); err != nil {
		t.Fatal(err)
	}
}

func ids(hits []SessionHit) string {
	var out []string
	for _, h := range hits {
		out = append(out, h.ID)
	}
	return strings.Join(out, ",")
}

func TestListSessionsLeavesOutTheDeletedAndTheCurrentOne(t *testing.T) {
	db := histDB(t)
	for _, id := range []string{"cur", "old", "gone"} {
		session(t, db, id, "会话 "+id)
		say(t, db, id, "夜跑歌单", "好的")
	}
	if ok, err := db.DeleteAgentSession("gone"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, q := range []string{"", "夜跑"} {
		hits, err := ListSessions(db, ListQuery{Query: q, ExcludeID: "cur"})
		if err != nil {
			t.Fatal(err)
		}
		if ids(hits) != "old" {
			t.Fatalf("query %q: %s", q, ids(hits))
		}
	}
}

func TestListSessionsQuery(t *testing.T) {
	db := histDB(t)
	session(t, db, "a", "夜跑歌单")
	say(t, db, "a", "帮我做一张跑步用的歌单", "好，我找了几首节奏快的。")
	session(t, db, "b", "")
	say(t, db, "b", "推荐写代码的歌", "推荐一些 Lo-Fi 和纯音乐")
	// A word that is only in a tool call's arguments or result is not something anyone said.
	put(t, db, "b", record{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{
		{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{"query":"秘密词"}`}}}}})
	put(t, db, "b", record{Message: provider.Message{Role: "tool", ToolCallID: "c1", Content: provider.Str(`{"songs":[{"name":"秘密词"}]}`)}, UI: &recordUI{Name: "search_songs"}})
	session(t, db, "c", "50%_折扣")
	say(t, db, "c", "随便聊聊", "好")

	find := func(q string) string {
		hits, err := ListSessions(db, ListQuery{Query: q})
		if err != nil {
			t.Fatal(err)
		}
		return ids(hits)
	}
	cases := []struct{ q, want string }{
		{"跑步", "a"},        // in what the user said
		{"节奏快", "a"},       // in what the assistant said
		{"夜跑", "a"},        // in the title only
		{"lo-fi", "b"},     // case-insensitive
		{"写代码 lo-fi", "b"}, // every word must be there
		{"写代码 跑步", ""},     // ...in the same session
		{"秘密词", ""},        // tool arguments and results do not count
		{"50%", "c"},       // LIKE wildcards are literal
		{"%", "c"},         // a bare % is not "everything"
		{"_折", "c"},        // nor is _ "any character"
		{"不存在的东西", ""},     // nothing
		{"", "c,b,a"},      // no query: all, most recent first
	}
	for _, c := range cases {
		if got := find(c.q); got != c.want {
			t.Errorf("query %q: got %q, want %q", c.q, got, c.want)
		}
	}
	hits, _ := ListSessions(db, ListQuery{Query: "跑步"})
	if len(hits) != 1 || !strings.HasPrefix(hits[0].Match, "用户：") || !strings.Contains(hits[0].Match, "跑步") || hits[0].Preview != "帮我做一张跑步用的歌单" {
		t.Fatalf("hit %+v", hits)
	}
	hits, _ = ListSessions(db, ListQuery{Query: "夜跑"})
	if hits[0].Match != "标题匹配" {
		t.Fatalf("title match: %+v", hits[0])
	}
}

func TestListSessionsLimitIsCapped(t *testing.T) {
	db := histDB(t)
	for i := 0; i < 60; i++ {
		session(t, db, fmt.Sprintf("s%02d", i), "")
		say(t, db, fmt.Sprintf("s%02d", i), "你好", "你好")
	}
	for _, c := range []struct{ limit, want int }{{0, 20}, {-3, 20}, {5, 5}, {50, 50}, {500, 50}} {
		hits, err := ListSessions(db, ListQuery{Limit: c.limit})
		if err != nil || len(hits) != c.want {
			t.Fatalf("limit %d: %d hits, %v", c.limit, len(hits), err)
		}
	}
	// the cap is the same with a query (candidates are filtered after the SQL cut)
	hits, _ := ListSessions(db, ListQuery{Query: "你好", Limit: 500})
	if len(hits) != 50 {
		t.Fatalf("query: %d", len(hits))
	}
}

func TestListSessionsSince(t *testing.T) {
	db := histDB(t)
	session(t, db, "a", "旧")
	say(t, db, "a", "x", "y")
	hits, _ := ListSessions(db, ListQuery{SinceMs: 1})
	if len(hits) != 1 {
		t.Fatalf("%d", len(hits))
	}
	hits, _ = ListSessions(db, ListQuery{SinceMs: 1 << 50})
	if len(hits) != 0 {
		t.Fatalf("future: %d", len(hits))
	}
}

func TestReadSessionPagesWithoutGapsOrRepeats(t *testing.T) {
	db := histDB(t)
	session(t, db, "p", "分页")
	for i := 1; i <= 5; i++ {
		say(t, db, "p", fmt.Sprintf("问题%d", i), fmt.Sprintf("回答%d", i))
	}
	var seqs []int
	from, pages := 0, 0
	for {
		res, err := ReadSession(db, "p", from, 4)
		if err != nil || res == nil {
			t.Fatal(res, err)
		}
		if res.Total != 10 || len(res.Messages) > 4 {
			t.Fatalf("page: %+v", res)
		}
		for _, m := range res.Messages {
			seqs = append(seqs, m.Seq)
		}
		pages++
		if res.NextFrom == 0 {
			break
		}
		if res.NextFrom != res.Messages[len(res.Messages)-1].Seq+1 {
			t.Fatalf("next_from %d after %d", res.NextFrom, res.Messages[len(res.Messages)-1].Seq)
		}
		from = res.NextFrom
	}
	if pages != 3 || fmt.Sprint(seqs) != "[1 2 3 4 5 6 7 8 9 10]" {
		t.Fatalf("%d pages, seqs %v", pages, seqs)
	}
	// from beyond the end: nothing, no next_from
	res, _ := ReadSession(db, "p", 99, 4)
	if len(res.Messages) != 0 || res.NextFrom != 0 {
		t.Fatalf("%+v", res)
	}
	// limit is clamped
	if r, _ := ReadSession(db, "p", 0, 0); len(r.Messages) != 10 {
		t.Fatalf("default limit: %d", len(r.Messages))
	}
}

func TestReadSessionStopsAtTheCharacterBudget(t *testing.T) {
	db := histDB(t)
	session(t, db, "big", "很长")
	long := strings.Repeat("长", 3000)
	for i := 0; i < 20; i++ {
		say(t, db, "big", long, long)
	}
	res, err := ReadSession(db, "big", 0, 100)
	if err != nil || res == nil {
		t.Fatal(res, err)
	}
	if res.NextFrom == 0 || len(res.Messages) >= 40 {
		t.Fatalf("not cut: %d messages, next_from %d", len(res.Messages), res.NextFrom)
	}
	total := 0
	for _, m := range res.Messages {
		if n := utf8.RuneCountInString(m.Text); (m.Role == "user" && n > userTextRunes) || (m.Role == "assistant" && n > replyTextRunes) {
			t.Fatalf("seq %d: %d runes", m.Seq, n)
		}
		total += utf8.RuneCountInString(m.Text)
	}
	if total > readBudget {
		t.Fatalf("%d runes of text", total)
	}
	// the next page starts exactly where this one stopped
	next, _ := ReadSession(db, "big", res.NextFrom, 100)
	if next.Messages[0].Seq != res.NextFrom {
		t.Fatalf("next page starts at %d, want %d", next.Messages[0].Seq, res.NextFrom)
	}
}

func TestReadSessionOfADeletedOrMissingSessionIsNil(t *testing.T) {
	db := histDB(t)
	session(t, db, "x", "x")
	say(t, db, "x", "a", "b")
	if _, err := db.DeleteAgentSession("x"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"x", "nope"} {
		if res, err := ReadSession(db, id, 0, 10); res != nil || err != nil {
			t.Fatalf("%s: %+v %v", id, res, err)
		}
	}
}

func TestReadSessionShowsWhatHappenedInOneLineEach(t *testing.T) {
	db := histDB(t)
	session(t, db, "s", "夜跑歌单")
	put(t, db, "s", record{Message: msg("user", "找几首夜跑的歌")})
	put(t, db, "s", record{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{
		{ID: "c1", Type: "function", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{"query":"夜跑 节奏","limit":5}`}},
		{ID: "c2", Type: "function", Function: provider.FunctionCall{Name: "create_playlist", Arguments: `{"name":"夜跑","song_refs":["s_aaaaaaaaaaaa","s_bbbbbbbbbbbb","s_cccccccccccc"]}`}},
	}}, UI: &recordUI{Service: "svc1", Model: "m-1"}})
	songs := `{"songs":[{"name":"晴天","artist":"周杰伦","versions":[{"song_ref":"s_aaaaaaaaaaaa"}]},{"name":"夜曲","artist":"周杰伦","versions":[{"song_ref":"s_bbbbbbbbbbbb"}]}]}`
	put(t, db, "s", record{Message: provider.Message{Role: "tool", ToolCallID: "c1", Content: provider.Str(songs)},
		UI: &recordUI{Name: "search_songs", Arguments: map[string]any{"query": "夜跑 节奏"}, OK: boolp(true)}})
	put(t, db, "s", record{Message: provider.Message{Role: "tool", ToolCallID: "c2", Content: provider.Str(`{"id":"u1","name":"夜跑","added":3}`)},
		UI: &recordUI{Name: "create_playlist", Arguments: map[string]any{"name": "夜跑"}, OK: boolp(true), Approval: "approved"}})
	put(t, db, "s", record{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{
		{ID: "c3", Type: "function", Function: provider.FunctionCall{Name: "delete_playlist", Arguments: `{"playlist_id":"u1"}`}}}}})
	put(t, db, "s", record{Message: provider.Message{Role: "tool", ToolCallID: "c3", Content: provider.Str("用户拒绝了这次操作")},
		UI: &recordUI{Name: "delete_playlist", OK: boolp(false), Approval: "rejected", Error: tools.New("rejected", "用户拒绝了这次操作", "")}})
	put(t, db, "s", record{Message: msg("user", "用户在歌曲卡片上：点了「存为歌单」"), UI: &recordUI{Hidden: true, Kind: NoteCardAction, Ref: "c9"}})
	put(t, db, "s", record{Message: msg("user", "（OpenTone 提示）请直接回答"), UI: &recordUI{Hidden: true}})
	put(t, db, "s", record{Message: msg("user", "再加一首"), UI: &recordUI{Queued: true}})
	show := `{"shown":2,"message":"已向用户展示「夜跑」2 首"}`
	put(t, db, "s", record{Message: provider.Message{Role: "tool", ToolCallID: "c4", Content: provider.Str(show)},
		UI: &recordUI{Name: "show_songs", OK: boolp(true), Result: map[string]any{"title": "夜跑", "songs": []any{
			map[string]any{"name": "晴天", "artist": "周杰伦"}, map[string]any{"name": "夜曲", "artist": "周杰伦"}}}}})
	comp, _ := json.Marshal(compactionPayload{UpToSeq: 3, Messages: []provider.Message{msg("user", compactionSummaryPrefix+"用户要夜跑的歌")}})
	if _, err := db.AppendAgentMessage("s", "compaction", comp); err != nil {
		t.Fatal(err)
	}

	res, err := ReadSession(db, "s", 0, 100)
	if err != nil || res == nil {
		t.Fatal(res, err)
	}
	if res.Title != "夜跑歌单" || res.Total != 11 || res.NextFrom != 0 {
		t.Fatalf("%+v", res)
	}
	by := map[int]DigestMessage{}
	for _, m := range res.Messages {
		by[m.Seq] = m
	}
	if m := by[1]; m.Role != "user" || m.Text != "找几首夜跑的歌" || m.Hidden || m.At == "" {
		t.Fatalf("user: %+v", m)
	}
	a := by[2]
	if len(a.Calls) != 2 || a.Calls[0].Name != "search_songs" || a.Calls[0].Args != "limit=5, query=夜跑 节奏" ||
		a.Calls[1].Args != "name=夜跑, song_refs=3 项" || a.Model != "m-1" {
		t.Fatalf("assistant: %+v", a)
	}
	if m := by[3]; m.Name != "search_songs" || !strings.Contains(m.Result, "晴天 — 周杰伦") || strings.Contains(m.Result, "s_aaaa") || strings.Contains(m.Result, "已省略") {
		t.Fatalf("search result: %q", m.Result)
	}
	if m := by[4]; !strings.HasPrefix(m.Result, "create_playlist") || !strings.Contains(m.Result, `"added":3`) {
		t.Fatalf("create result: %q", m.Result)
	}
	if m := by[6]; m.Approval != "rejected" || m.OK == nil || *m.OK || !strings.Contains(m.Result, "出错 rejected") {
		t.Fatalf("rejected: %+v", m)
	}
	if m := by[7]; !m.Hidden || m.Kind != NoteCardAction || m.Role != "user" || !strings.Contains(m.Text, "存为歌单") {
		t.Fatalf("card note: %+v", m)
	}
	if m := by[8]; !m.Hidden || m.Kind != "hint" {
		t.Fatalf("hint: %+v", m)
	}
	if m := by[9]; !m.Queued || m.Hidden {
		t.Fatalf("queued: %+v", m)
	}
	if m := by[10]; !strings.Contains(m.Result, "已向用户展示「夜跑」2 首：晴天 — 周杰伦；夜曲 — 周杰伦") {
		t.Fatalf("show_songs: %q", m.Result)
	}
	var comp11 *DigestMessage
	for i := range res.Messages {
		if res.Messages[i].Role == "compaction" {
			comp11 = &res.Messages[i]
		}
	}
	if comp11 == nil || !comp11.Hidden || comp11.Kind != "compaction" || comp11.Text != "用户要夜跑的歌" {
		t.Fatalf("compaction: %+v", comp11)
	}
	// every line is short whatever the tool returned
	for _, m := range res.Messages {
		if utf8.RuneCountInString(m.Result) > resultRunes {
			t.Fatalf("seq %d result is %d runes", m.Seq, utf8.RuneCountInString(m.Result))
		}
	}
}

func TestDigestResultCutsAHugeResultAndNeverQuotesAReadSession(t *testing.T) {
	huge := `{"playlists":[` + strings.Repeat(`{"id":"u1","name":"很长的歌单名字"},`, 200) + `{}]}`
	r := record{Message: provider.Message{Role: "tool", Content: provider.Str(huge)}, UI: &recordUI{Name: "list_my_playlists"}}
	if got := digestResult(&r); utf8.RuneCountInString(got) > resultRunes || !strings.HasPrefix(got, "list_my_playlists") {
		t.Fatalf("%d runes: %q", utf8.RuneCountInString(got), got)
	}
	r = record{Message: provider.Message{Role: "tool", Content: provider.Str(huge)}, UI: &recordUI{Name: "read_session"}}
	if got := digestResult(&r); strings.Contains(got, "playlists") || !strings.Contains(got, "往期会话") {
		t.Fatalf("read_session result repeated: %q", got)
	}
}

func TestExcerptIsCaseInsensitiveAndShort(t *testing.T) {
	text := strings.Repeat("前", 100) + "Night Run" + strings.Repeat("后", 100)
	got := excerpt(text, "night run")
	if !strings.Contains(got, "Night Run") || utf8.RuneCountInString(got) > snippetBefore+snippetAfter+12 || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("%q", got)
	}
}
