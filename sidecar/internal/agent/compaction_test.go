package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

func compactionTestWindow(t *testing.T) int {
	const win = 50000
	r := New(Options{Registry: stubRegistry()})
	sys := SystemPrompt()
	defs := r.toolDefs()
	overhead := estimateInputTokens(sys, defs, nil, 0, 0)
	lowWM := int(float64(win) * watermarkLow)
	if overhead >= lowWM {
		t.Skipf("fixed overhead %d >= low watermark %d", overhead, lowWM)
	}
	return win
}

func seedBulkyHistory(t *testing.T, rt *Runtime, sessionID string, pairs int, runesPerMsg int) {
	t.Helper()
	chunk := strings.Repeat("历", runesPerMsg)
	for i := 0; i < pairs; i++ {
		if err := rt.save(sessionID, record{Message: msg("user", chunk+fmt.Sprint(i))}); err != nil {
			t.Fatal(err)
		}
		if err := rt.save(sessionID, record{Message: msg("assistant", chunk+fmt.Sprint(i))}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestContextWindowResolve(t *testing.T) {
	if ContextWindow(Config{ContextWindow: 4096}) != MinContextWindow {
		t.Fatal("config clamped to min")
	}
	if w := builtinContextWindow("deepseek-v4.1-flash"); w != 1048576 {
		t.Fatalf("v4 %d", w)
	}
	if w := builtinContextWindow("deepseek-flash"); w != 1048576 {
		t.Fatalf("flash %d", w)
	}
	if w := builtinContextWindow("deepseek-pro"); w != 1048576 {
		t.Fatalf("pro %d", w)
	}
	if w := builtinContextWindow("generic-qwen-model"); w != defaultContextWindow {
		t.Fatalf("generic qwen should fallback %d", w)
	}
	if w := builtinContextWindow("qwen3.7-plus"); w != 131072 {
		t.Fatalf("qwen3 %d", w)
	}
	if w := builtinContextWindow("unknown-xyz"); w != defaultContextWindow {
		t.Fatalf("fallback %d", w)
	}
}

// The built-in catalog sits between the user's setting and the table by model name: a service and a
// model the catalog knows uses its limit.context; one it does not gets the same answer as before.
func TestContextWindowFromCatalog(t *testing.T) {
	if w := ContextWindow(Config{BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-pro"}); w != 1048576 {
		t.Fatalf("deepseek-v4-pro from the catalog: %d", w)
	}
	// the catalog has no deepseek-chat: the table by model name still answers
	if w := ContextWindow(Config{BaseURL: "https://api.deepseek.com", Model: "deepseek-chat"}); w != 131072 {
		t.Fatalf("table by model name: %d", w)
	}
	if w := ContextWindow(Config{BaseURL: "https://my-gateway.example.com/v1", Model: "unknown-xyz"}); w != defaultContextWindow {
		t.Fatalf("fallback: %d", w)
	}
	// the user's own setting always wins
	if w := ContextWindow(Config{BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-pro", ContextWindow: 32768}); w != 32768 {
		t.Fatalf("user setting: %d", w)
	}
}

func TestCompactLevel1SummarizesOlderTools(t *testing.T) {
	big := searchResult(refA)
	h := []provider.Message{
		msg("user", "第一轮"),
		call("1", "search_songs", `{"query":"晴天"}`), toolMsg("1", big),
		msg("user", "第二轮"),
		call("2", "search_songs", `{"query":"稻香"}`), toolMsg("2", big),
		msg("user", "第三轮"),
		call("3", "search_songs", `{"query":"七里香"}`), toolMsg("3", big),
	}
	out := compactLevel1(h)
	if out[2].Text() == big {
		t.Fatal("older tool not summarized")
	}
	if out[8].Text() != big {
		t.Fatal("recent round tool changed")
	}
}

func TestCompactLevel2KeepsSummary(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "摘要正文", FinishReason: "stop"}, nil
		},
	}}
	r := New(Options{Registry: stubRegistry()})
	msgs := []provider.Message{
		msg("user", strings.Repeat("甲", 120)),
		msg("assistant", strings.Repeat("乙", 120)),
		msg("user", strings.Repeat("丙", 120)),
		msg("assistant", strings.Repeat("丁", 120)),
		msg("user", strings.Repeat("戊", 120)),
		msg("assistant", strings.Repeat("己", 120)),
		msg("user", strings.Repeat("庚", 80)),
		msg("assistant", strings.Repeat("辛", 80)),
	}
	level1 := compactLevel1(msgs)
	sys, defs := SystemPrompt(), r.toolDefs()
	target := estimateInputTokens(sys, defs, level1, 0, 0) / 2
	if target < 400 {
		target = 400
	}
	out, level := r.compactToTarget(context.Background(), Config{}, m, sys, defs, msgs, compactionTestWindow(t), target, 0)
	if level != 2 {
		t.Fatalf("level %d", level)
	}
	if len(out) == 0 || !isCompactionSummary(out[0]) {
		t.Fatal("missing summary prefix")
	}
	if !strings.Contains(out[0].Text(), "摘要正文") {
		t.Fatal("summary text lost")
	}
	var lastUser string
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role == "user" && !isCompactionSummary(out[i]) {
			lastUser = out[i].Text()
			break
		}
	}
	if !strings.Contains(lastUser, "庚") {
		t.Fatal("recent round dropped")
	}
}

func TestCompactLevel2NoModelWhenTwoRounds(t *testing.T) {
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			t.Fatal("should not summarize")
			return nil, nil
		},
	}}
	r := New(Options{Registry: stubRegistry()})
	msgs := []provider.Message{
		msg("user", strings.Repeat("甲", 200)),
		msg("assistant", strings.Repeat("乙", 200)),
		msg("user", strings.Repeat("丙", 200)),
		msg("assistant", strings.Repeat("丁", 200)),
	}
	sys, defs := SystemPrompt(), r.toolDefs()
	win := compactionTestWindow(t)
	target := int(float64(win) * watermarkLow)
	out, level := r.compactToTarget(context.Background(), Config{}, m, sys, defs, msgs, win, target, 0)
	if level != 1 {
		t.Fatalf("level %d", level)
	}
	if len(m.reqs) != 0 {
		t.Fatal("model called")
	}
	if len(out) == 0 || out[len(out)-2].Text() == "" {
		t.Fatal("last round missing")
	}
}

func TestDropEarliestRoundKeepingLast(t *testing.T) {
	summary := msg("user", compactionSummaryPrefix+"旧对话")
	msgs := []provider.Message{
		summary,
		msg("user", "第一"),
		msg("assistant", "答一"),
		msg("user", "第二"),
		msg("assistant", "答二"),
	}
	out, ok := dropEarliestRoundKeepingLast(msgs)
	if !ok {
		t.Fatal("expected drop")
	}
	if !isCompactionSummary(out[0]) {
		t.Fatal("summary dropped")
	}
	if out[len(out)-2].Text() != "第二" {
		t.Fatal("recent user dropped")
	}
}

func TestCompactionAtTurnStart(t *testing.T) {
	win := compactionTestWindow(t)
	m := &recordingModel{
		after: func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "好", FinishReason: "stop", Usage: &provider.Usage{PromptTokens: 50, CompletionTokens: 1, TotalTokens: 51}}, nil
		},
	}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	rt.MaxRounds = 1
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 220, 100)
	m.steps = []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "好", FinishReason: "stop", Usage: &provider.Usage{PromptTokens: 30, CompletionTokens: 1, TotalTokens: 31}}, nil
		},
	}
	turn, err := rt.Send(sess.ID, strings.Repeat("新", 120))
	if err != nil {
		t.Fatal(err)
	}
	<-turn.Done()
	rows, _ := db.AgentMessages(sess.ID)
	var compactions int
	for _, row := range rows {
		if row.Role == "compaction" {
			compactions++
		}
	}
	if compactions != 1 {
		t.Fatalf("compactions %d", compactions)
	}
}

func TestModelSummaryRequestHasNoToolsOrCache(t *testing.T) {
	win := compactionTestWindow(t)
	var seen provider.Request
	m := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		func(_ context.Context, req provider.Request, _ func(string)) (*provider.Response, error) {
			seen = req
			return &provider.Response{Content: "摘要", FinishReason: "stop"}, nil
		},
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return &provider.Response{Content: "好", FinishReason: "stop"}, nil
		},
	}}
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "a.db"))
	t.Cleanup(func() { db.Close() })
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 200, 90)
	for i := 0; i < 2; i++ {
		rt.save(sess.ID, record{Message: msg("user", strings.Repeat("轮", 90))})
		rt.save(sess.ID, record{Message: msg("assistant", strings.Repeat("答", 90))})
	}
	turn, _ := rt.Send(sess.ID, strings.Repeat("新", 100))
	<-turn.Done()
	if len(seen.Messages) == 0 {
		t.Fatal("no summary request")
	}
	if len(seen.Tools) > 0 || seen.PromptCacheKey != "" {
		t.Fatalf("summary carried tools/cache: %+v", seen)
	}
}

func TestSummaryFailsDropRoundKeepsRecent(t *testing.T) {
	r := New(Options{Registry: stubRegistry()})
	failModel := &recordingModel{steps: []func(context.Context, provider.Request, func(string)) (*provider.Response, error){
		func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
			return nil, errors.New("summary down")
		},
	}}
	msgs := []provider.Message{
		msg("user", strings.Repeat("甲", 150)),
		msg("assistant", strings.Repeat("乙", 150)),
		msg("user", strings.Repeat("丙", 150)),
		msg("assistant", strings.Repeat("丁", 150)),
		msg("user", strings.Repeat("戊", 150)),
		msg("assistant", strings.Repeat("己", 150)),
		msg("user", strings.Repeat("最近", 80)),
		msg("assistant", strings.Repeat("答", 80)),
	}
	sys, defs := SystemPrompt(), r.toolDefs()
	win := compactionTestWindow(t)
	target := int(float64(win) * watermarkLow)
	out, level := r.compactToTarget(context.Background(), Config{}, failModel, sys, defs, msgs, win, target, 0)
	if level != 1 {
		t.Fatalf("level %d", level)
	}
	if !strings.Contains(out[len(out)-2].Text(), "最近") {
		t.Fatal("recent round lost on summary failure")
	}
}

func TestStaleUsageAfterCompaction(t *testing.T) {
	win := compactionTestWindow(t)
	m := &recordingModel{after: func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		return &provider.Response{Content: "好", FinishReason: "stop"}, nil
	}}
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "a.db"))
	t.Cleanup(func() { db.Close() })
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 200, 90)
	rt.save(sess.ID, record{Message: msg("assistant", "旧"), UI: &recordUI{Usage: &provider.Usage{PromptTokens: 90000}}})
	for i := 0; i < 3; i++ {
		turn, err := rt.Send(sess.ID, fmt.Sprintf("新%d", i))
		if err != nil {
			t.Fatal(err)
		}
		<-turn.Done()
	}
	rows, _ := db.AgentMessages(sess.ID)
	var compactions int
	for _, row := range rows {
		if row.Role == "compaction" {
			compactions++
		}
	}
	if compactions > 1 {
		t.Fatalf("repeated compaction %d", compactions)
	}
}

func TestEmergencyMaybeCompact(t *testing.T) {
	win := compactionTestWindow(t)
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "a.db"))
	t.Cleanup(func() { db.Close() })
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	m := &recordingModel{after: func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		return &provider.Response{Content: "好", FinishReason: "stop"}, nil
	}}
	rt.SetModelFactory(func(Config) Model { return m })
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 240, 120)
	sys := SystemPrompt()
	defs := rt.toolDefs()
	em := int(float64(win) * watermarkEmergency)
	rows, _ := rt.loadRows(sess.ID)
	msgs := modelMessages(rows)
	if estimateInputTokens(sys, defs, msgs, 0, 0) <= em {
		t.Skip("history not above emergency watermark in test env")
	}
	if _, err := rt.maybeCompact(context.Background(), sess.ID, cs.Get(), m, sys, defs, compactEmergency); err != nil {
		t.Fatal(err)
	}
	rows2, _ := db.AgentMessages(sess.ID)
	var n int
	for _, row := range rows2 {
		if row.Role == "compaction" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("compactions %d", n)
	}
}

// The model says the prompt is too long although our estimate is far below every watermark: the turn must
// still compact (forced) and retry once with a shorter prompt, not resend the same request.
func TestContextLimitRetryCompacts(t *testing.T) {
	win := compactionTestWindow(t)
	calls := 0
	m := &recordingModel{after: func(_ context.Context, req provider.Request, _ func(string)) (*provider.Response, error) {
		calls++
		if calls == 1 {
			return nil, &provider.Error{Code: provider.CodeContextLimit, Message: "too long", Status: 400}
		}
		if len(req.Tools) == 0 { // the summary request
			return &provider.Response{Content: "摘要：用户聊过几轮", FinishReason: "stop"}, nil
		}
		return &provider.Response{Content: "好", FinishReason: "stop"}, nil
	}}
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "a.db"))
	t.Cleanup(func() { db.Close() })
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	rt.MaxRounds = 1
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 4, 600) // ~5k tokens: well under the 75% / 95% lines of the test window
	turn, err := rt.Send(sess.ID, "你好")
	if err != nil {
		t.Fatal(err)
	}
	<-turn.Done()
	rows, _ := db.AgentMessages(sess.ID)
	compactions := 0
	for _, row := range rows {
		if row.Role == "compaction" {
			compactions++
		}
	}
	if compactions != 1 {
		t.Fatalf("compactions %d, want 1 (forced)", compactions)
	}
	var main []provider.Request
	for _, r := range m.requests() {
		if len(r.Tools) > 0 {
			main = append(main, r)
		}
	}
	if len(main) != 2 {
		t.Fatalf("main requests %d, want refused + retry", len(main))
	}
	if a, b := estimateMessagesTokens(main[1].Messages), estimateMessagesTokens(main[0].Messages); a >= b {
		t.Fatalf("retry not shorter: %d >= %d", a, b)
	}
}

func assertMessagesPrefixEqual(t *testing.T, a, b []provider.Message) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("len %d != %d", len(a), len(b))
	}
	for i := range a {
		ab, _ := json.Marshal(a[i])
		bb, _ := json.Marshal(b[i])
		if !bytes.Equal(ab, bb) {
			t.Fatalf("message %d differ\nA: %s\nB: %s", i, ab, bb)
		}
	}
}

func TestCompactionPrefixStableAfterRestart(t *testing.T) {
	win := compactionTestWindow(t)
	m := &recordingModel{after: func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		return &provider.Response{Content: "好", FinishReason: "stop"}, nil
	}}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "a.db")
	db, _ := store.Open(dbPath)
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt1 := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt1.SetModelFactory(func(Config) Model { return m })
	sess, _ := rt1.CreateSession("")
	seedBulkyHistory(t, rt1, sess.ID, 200, 90)
	turn, _ := rt1.Send(sess.ID, strings.Repeat("续", 100))
	<-turn.Done()
	histBefore, err := rt1.history(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db2, _ := store.Open(dbPath)
	rt2 := New(Options{Registry: stubRegistry(), DB: db2, Config: cs})
	rt2.SetModelFactory(func(Config) Model { return m })
	histReload, err := rt2.history(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertMessagesPrefixEqual(t, histBefore, histReload)
}

func TestMultipleCompactionsRestartByteStable(t *testing.T) {
	win := compactionTestWindow(t)
	m := &recordingModel{after: func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		return &provider.Response{Content: "好", FinishReason: "stop", Usage: &provider.Usage{PromptTokens: 100, CompletionTokens: 1, TotalTokens: 101}}, nil
	}}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "a.db")
	db, _ := store.Open(dbPath)
	cs, _ := LoadConfig(ConfigPath(filepath.Join(dir, "config.toml")))
	_ = cs.Put(Config{BaseURL: "http://127.0.0.1:9/v1", Model: "m", ContextWindow: win})
	rt := New(Options{Registry: stubRegistry(), DB: db, Config: cs})
	rt.SetModelFactory(func(Config) Model { return m })
	rt.MaxRounds = 1
	sess, _ := rt.CreateSession("")
	seedBulkyHistory(t, rt, sess.ID, 200, 100)
	drain := func(text string) {
		turn, err := rt.Send(sess.ID, text)
		if err != nil {
			t.Fatal(err)
		}
		<-turn.Done()
	}
	drain(strings.Repeat("一", 120))
	drain(strings.Repeat("二", 120))
	histAfter, err := rt.history(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db2, _ := store.Open(dbPath)
	rt2 := New(Options{Registry: stubRegistry(), DB: db2, Config: cs})
	histReload, err := rt2.history(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertMessagesPrefixEqual(t, histAfter, histReload)
}

func TestLastPromptFromRowsAfterCompaction(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "a.db"))
	t.Cleanup(func() { db.Close() })
	sess, _ := db.CreateAgentSession("s1", "")
	_, _ = db.AppendAgentMessage(sess.ID, "user", []byte(`{"role":"user","content":"a"}`))
	_, _ = db.AppendAgentMessage(sess.ID, "assistant", []byte(`{"role":"assistant","content":"b","ui":{"usage":{"prompt_tokens":500}}}`))
	_, _ = db.AppendAgentMessage(sess.ID, "compaction", []byte(`{"upToSeq":2,"messages":[{"role":"user","content":"摘要"}],"level":1}`))
	_, _ = db.AppendAgentMessage(sess.ID, "user", []byte(`{"role":"user","content":"c"}`))
	rows, _ := db.AgentMessages(sess.ID)
	p, n := lastPromptFromRows(rows)
	if p != 0 || n != 0 {
		t.Fatalf("stale usage used: %d %d", p, n)
	}
}
