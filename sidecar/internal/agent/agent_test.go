package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

func msg(role, text string) provider.Message {
	return provider.Message{Role: role, Content: provider.Str(text)}
}

func toolMsg(id, text string) provider.Message {
	return provider.Message{Role: "tool", ToolCallID: id, Content: provider.Str(text)}
}

func callMsg(id string) provider.Message {
	return provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: id, Type: "function", Function: provider.FunctionCall{Name: "x", Arguments: "{}"}}}}
}

func TestConfigStore(t *testing.T) {
	dir := t.TempDir()
	path := ConfigPath(filepath.Join(dir, "config.toml"))
	if filepath.Base(path) != "agent.toml" || filepath.Dir(path) != dir {
		t.Fatal(path)
	}
	cs, err := LoadConfig(path)
	if err != nil || cs.Get().Approval != ApprovalAuto || cs.Get().Configured() {
		t.Fatalf("%+v %v", cs.Get(), err)
	}
	if err := cs.Put(Config{BaseURL: " https://x/v1 ", APIKey: "k", Model: "m", Approval: "bogus"}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st.Mode(), err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp file left: %v", entries)
	}
	cs2, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	c := cs2.Get()
	if c.BaseURL != "https://x/v1" || c.APIKey != "k" || c.Model != "m" || c.Approval != ApprovalAuto || !c.Configured() {
		t.Fatalf("%+v", c)
	}
	if err := os.WriteFile(path, []byte("not = [toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad, err := LoadConfig(path); err == nil || bad.Get().Configured() {
		t.Fatal("broken file accepted")
	}
}

// An agent.toml from 0.4.0 and before has one service at the top level: it becomes the one saved
// service, in use, with its key, and is written back with the key only once.
func TestConfigMigratesSingleService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.toml")
	old := "baseURL = 'https://aig.example.com/api/v1'\napiKey = 'sk-old'\nmodel = 'deepseek-v4.1-flash-1017'\napproval = 'auto'\ncontextWindow = 200000\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cs, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	c := cs.Get()
	if len(c.Services) != 1 || c.Active != c.Services[0].ID || c.APIKey != "sk-old" || c.Model != "deepseek-v4.1-flash-1017" ||
		c.BaseURL != "https://aig.example.com/api/v1" || c.ContextWindow != 200000 || c.Approval != ApprovalAuto {
		t.Fatalf("%+v", c)
	}
	if s := c.Services[0]; s.APIKey != "sk-old" || s.ContextWindow != 200000 {
		t.Fatalf("%+v", s)
	}
	if err := cs.Put(c); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Count(string(raw), "sk-old") != 1 || !strings.Contains(string(raw), "[[services]]") {
		t.Fatalf("written:\n%s", raw)
	}
	again, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if g := again.Get(); g.APIKey != "sk-old" || g.Active != c.Active || len(g.Services) != 1 {
		t.Fatalf("%+v", g)
	}
}

func TestConfigServices(t *testing.T) {
	var c Config
	c, a := c.SaveService(Service{BaseURL: "https://a.example.com", Model: "ma", APIKey: "ka"}, false)
	if c.Active != a || c.Model != "ma" { // nothing was active: the first one is put in use
		t.Fatalf("%+v", c)
	}
	c, b := c.SaveService(Service{BaseURL: "http://127.0.0.1:11434/v1", Model: "mb"}, false)
	if c.Active != a || len(c.Services) != 2 {
		t.Fatalf("%+v", c)
	}
	// a top-level edit (the old PUT /api/agent/config) edits only the active service
	c.Model = "ma2"
	c = c.normalized()
	if s, _ := c.Service(a); s.Model != "ma2" {
		t.Fatalf("%+v", s)
	}
	if s, _ := c.Service(b); s.Model != "mb" {
		t.Fatalf("%+v", s)
	}
	c, ok := c.Activate(b)
	c = c.normalized()
	if !ok || c.Active != b || c.APIKey != "" || c.BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("%+v", c)
	}
	if s, _ := c.Service(a); s.APIKey != "ka" || s.Model != "ma2" {
		t.Fatalf("switching lost a: %+v", s)
	}
	c, _ = c.DeleteService(b)
	c = c.normalized()
	if c.Active != a || c.APIKey != "ka" || len(c.Services) != 1 {
		t.Fatalf("%+v", c)
	}
	c, _ = c.DeleteService(a)
	c = c.normalized()
	if c.Active != "" || c.Configured() || len(c.Services) != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestNeedsApproval(t *testing.T) {
	read := tools.Tool{Name: "r", Risk: tools.RiskRead}
	write := tools.Tool{Name: "w", Risk: tools.RiskWrite}
	del := tools.Tool{Name: "d", Risk: tools.RiskDestructive}
	dl := tools.Tool{Name: "download_songs", Risk: tools.RiskDownload}
	refs := func(n int) map[string]any {
		l := make([]any, n)
		for i := range l {
			l[i] = "s_x"
		}
		return map[string]any{"song_refs": l}
	}
	cases := []struct {
		mode string
		t    tools.Tool
		args map[string]any
		want bool
	}{
		{ApprovalAsk, read, nil, false},
		{ApprovalAsk, write, nil, true},
		{ApprovalAsk, del, nil, true},
		{ApprovalAsk, dl, refs(1), true},
		{ApprovalAuto, read, nil, false},
		{ApprovalAuto, write, nil, false},
		{ApprovalAuto, del, nil, true},
		{ApprovalAuto, dl, refs(10), false},
		{ApprovalAuto, dl, refs(11), true},
	}
	for i, c := range cases {
		if got := NeedsApproval(c.mode, c.t, c.args, 0); got != c.want {
			t.Fatalf("%d: %v", i, got)
		}
	}
	// F3: the turn's earlier downloads count.
	if NeedsApproval(ApprovalAuto, dl, refs(4), 6) || !NeedsApproval(ApprovalAuto, dl, refs(1), 10) {
		t.Fatal("cumulative")
	}
	if offered(ApprovalReadonly, write) || !offered(ApprovalReadonly, read) || !offered(ApprovalAsk, del) {
		t.Fatal("offered")
	}
}

func TestTitleOf(t *testing.T) {
	if titleOf("  搜一下\n晴天  ") != "搜一下 晴天" {
		t.Fatal(titleOf("  搜一下\n晴天  "))
	}
	long := strings.Repeat("歌", 30)
	if got := titleOf(long); got != strings.Repeat("歌", 20) {
		t.Fatal(got)
	}
}

func TestToUI(t *testing.T) {
	recs := []record{
		{Message: msg("user", "hi")},
		{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "c1", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{"query":"q"}`}}}}},
		toolRecord(provider.ToolCall{ID: "c1", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{"query":"q"}`}}, map[string]any{"songs": []any{}}, nil, "none"),
		toolRecord(provider.ToolCall{ID: "c2", Function: provider.FunctionCall{Name: "x", Arguments: `oops`}}, nil, tools.New("rejected", TextRejected, ""), "rejected"),
	}
	var rows []store.AgentMessage
	for i, r := range recs {
		raw, _ := json.Marshal(r)
		rows = append(rows, store.AgentMessage{Seq: i + 1, Role: r.Role, Payload: raw})
	}
	ui := toUI(rows)
	if len(ui) != 4 || ui[0].Text != "hi" || ui[1].ToolCalls[0].Arguments.(map[string]any)["query"] != "q" {
		t.Fatalf("%+v", ui)
	}
	if ui[2].ID != "c1" || *ui[2].OK != true || ui[2].Text != "" || ui[2].Name != "search_songs" {
		t.Fatalf("%+v", ui[2])
	}
	if *ui[3].OK || ui[3].Error.Code != "rejected" || ui[3].Approval != "rejected" || ui[3].Arguments != "oops" {
		t.Fatalf("%+v", ui[3])
	}
	// the model sees the compact JSON, never the ui part
	raw, _ := json.Marshal(recs[2].Message)
	if strings.Contains(string(raw), `"ui"`) || recs[2].Text() != `{"songs":[]}` {
		t.Fatal(string(raw))
	}
}

func TestToUIDurationAndUsage(t *testing.T) {
	tool := toolRecord(provider.ToolCall{ID: "c1", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{}`}}, map[string]any{}, nil, "none")
	tool.UI.DurationMs = 420
	final := record{Message: msg("assistant", "好了"), UI: &recordUI{Usage: &provider.Usage{TotalTokens: 99}}}
	var rows []store.AgentMessage
	for i, r := range []record{tool, final, {Message: msg("assistant", "无用量")}} {
		raw, _ := json.Marshal(r)
		rows = append(rows, store.AgentMessage{Seq: i + 1, Role: r.Role, Payload: raw})
	}
	ui := toUI(rows)
	if ui[0].DurationMs != 420 || ui[0].Usage != nil {
		t.Fatalf("tool %+v", ui[0])
	}
	if ui[1].Usage == nil || ui[1].Usage.TotalTokens != 99 || ui[1].DurationMs != 0 {
		t.Fatalf("final %+v", ui[1])
	}
	raw, _ := json.Marshal(ui[2])
	if strings.Contains(string(raw), "usage") || strings.Contains(string(raw), "durationMs") {
		t.Fatalf("empty fields leak: %s", raw)
	}
}

func call(id, name, args string) provider.Message {
	return provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: id, Type: "function", Function: provider.FunctionCall{Name: name, Arguments: args}}}}
}

const refA, refB = "s_aaaaaaaaaaaa", "s_bbbbbbbbbbbb"

func searchResult(ref string) string {
	return `{"songs":[{"name":"晴天","artist":"周杰伦","versions":[{"song_ref":"` + ref + `","platform":"netease"}]}]}`
}

func TestConfigContextWindow(t *testing.T) {
	cases := map[int]int{-1: 0, 0: 0, 8000: MinContextWindow, 20000: 20000}
	for in, want := range cases {
		c := Config{ContextWindow: in}.normalized()
		if c.ContextWindow != want {
			t.Fatalf("%d → %d", in, c.ContextWindow)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.toml")
	if err := os.WriteFile(path, []byte("baseURL = \"http://x\"\nmodel = \"m\"\ncontextWindow = 65536\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadConfig(path)
	if err != nil || st.Get().ContextWindow != 65536 {
		t.Fatalf("%v %+v", err, st.Get())
	}
}

func TestConfigStepLimits(t *testing.T) {
	def := Limits{Rounds: DefaultMaxRounds, PerRound: DefaultMaxCallsPerRound, Calls: DefaultMaxCalls}
	if got := (Config{}).normalized().Limits(def); got != def {
		t.Fatalf("defaults %+v", got)
	}
	c := Config{MaxRounds: -1, MaxCallsPerRound: 1000, MaxCalls: 5}.normalized()
	if got := c.Limits(def); got != (Limits{Rounds: DefaultMaxRounds, PerRound: MaxCallsPerRoundBound, Calls: 5}) {
		t.Fatalf("clamped %+v", got)
	}
	if DefaultMaxRounds != 8 || DefaultMaxCallsPerRound != 12 || DefaultMaxCalls != 60 {
		t.Fatal("defaults changed: update the prompt and docs/wiki/agent")
	}
}

func TestFillOrphansUIRunning(t *testing.T) {
	msgs := []UIMessage{
		{Role: "user"},
		{Role: "assistant", ToolCalls: []UIToolCall{{ID: "old", Name: "x"}}},
		{Role: "user"},
		{Role: "assistant", ToolCalls: []UIToolCall{{ID: "live", Name: "x"}}},
	}
	got := fillOrphansUI(msgs, true)
	if len(got) != 5 || got[2].ID != "old" || !got[2].Cancelled {
		t.Fatalf("running: %+v", got)
	}
	got = fillOrphansUI(msgs, false)
	if len(got) != 6 || got[5].ID != "live" || got[5].Error.Message != TextOrphan {
		t.Fatalf("idle: %+v", got)
	}
	if h := []provider.Message{msg("user", "a")}; len(fillOrphans(h)) != 1 {
		t.Fatal("unchanged history altered")
	}
}

// F1: a compacted list keeps up to 20 songs with their song_ref, in order, so
// the summary's promise that the refs are still usable holds.
func TestSummarizeKeepsRefs(t *testing.T) {
	var songs []string
	for i := 0; i < 23; i++ {
		ref := "s_" + strings.Repeat(string(rune('a'+i)), 12)
		songs = append(songs, `{"song_ref":"`+ref+`","name":"歌`+fmt.Sprint(i)+`","artist":"人"}`)
	}
	content := `{"songs":[` + strings.Join(songs, ",") + `]}`
	got := summarize(provider.FunctionCall{Name: "get_toplist_songs", Arguments: `{"id":"t"}`}, content)
	if !strings.HasPrefix(got, "get_toplist_songs「t」 → 23 首；列出的 song_ref 仍可用：歌0 — 人 s_aaaaaaaaaaaa；歌1 — 人 s_bbbbbbbbbbbb；") {
		t.Fatalf("head %q", got)
	}
	if !strings.Contains(got, "歌19 — 人 s_tttttttttttt …等 3 首未列出"+compactMark) || strings.Contains(got, "歌20") {
		t.Fatalf("tail %q", got)
	}
	// Nothing with a ref: no promise about refs.
	if got := summarize(provider.FunctionCall{Name: "x"}, `{"plays":[1,2]}`); got != "x → 2 条"+compactMark || strings.Contains(got, "song_ref") {
		t.Fatalf("no refs %q", got)
	}
}

// R9: a config with no approval written is auto (writes run); an existing agent.toml that says ask
// stays ask, and an unrecognised value falls back to auto like an absent one.
func TestApprovalDefaultIsAutoAndExplicitAskStays(t *testing.T) {
	fresh := filepath.Join(t.TempDir(), "agent.toml")
	cs, err := LoadConfig(fresh)
	if err != nil || cs.Get().Approval != ApprovalAuto {
		t.Fatalf("no file: %+v %v", cs.Get(), err)
	}
	asked := filepath.Join(t.TempDir(), "agent.toml")
	if err := os.WriteFile(asked, []byte("approval = 'ask'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cs, err = LoadConfig(asked)
	if err != nil || cs.Get().Approval != ApprovalAsk {
		t.Fatalf("explicit ask: %+v %v", cs.Get(), err)
	}
	// writing another field does not turn an explicit ask into auto
	if err := cs.Put(Config{Model: "m", Approval: cs.Get().Approval}); err != nil {
		t.Fatal(err)
	}
	cs, err = LoadConfig(asked)
	if err != nil || cs.Get().Approval != ApprovalAsk {
		t.Fatalf("ask after a write: %+v %v", cs.Get(), err)
	}
}

// R9: auto does not loosen the two guards that already existed: deleting a playlist and a download
// of more than 10 songs (in all, over the turn) still ask.
func TestAutoStillAsksForPlaylistDeleteAndBigDownload(t *testing.T) {
	del := tools.Tool{Name: "delete_playlist", Risk: tools.RiskDestructive}
	dl := tools.Tool{Name: "download_songs", Risk: tools.RiskDownload}
	refs := func(n int) map[string]any {
		l := make([]any, n)
		for i := range l {
			l[i] = "s_x"
		}
		return map[string]any{"song_refs": l}
	}
	if !NeedsApproval(ApprovalAuto, del, nil, 0) {
		t.Fatal("auto must still ask to delete a playlist")
	}
	if !NeedsApproval(ApprovalAuto, dl, refs(11), 0) || NeedsApproval(ApprovalAuto, dl, refs(10), 0) {
		t.Fatal("auto must ask for 11 downloads and not for 10")
	}
	if !NeedsApproval(ApprovalAuto, dl, refs(1), 10) {
		t.Fatal("auto must count the turn's earlier downloads")
	}
}
