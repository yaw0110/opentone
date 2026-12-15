package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/rank"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// D2: the turn is limited by rounds (model replies), not single calls, and the
// last round may still show the songs. The replays below have the shape of
// master's runs with DeepSeek v4.1 flash, which sends ~10 calls per reply.

type pcall struct{ name, args string }

// parallelCalls is one model reply with several tool calls at once.
func parallelCalls(calls ...pcall) step {
	return func(_ context.Context, _ provider.Request, _ func(string)) (*provider.Response, error) {
		out := make([]provider.ToolCall, 0, len(calls))
		for _, c := range calls {
			callMu.Lock()
			callSeq++
			id := "call_" + itoa(callSeq)
			callMu.Unlock()
			out = append(out, provider.ToolCall{ID: id, Type: "function", Function: provider.FunctionCall{Name: c.name, Arguments: c.args}})
		}
		return &provider.Response{FinishReason: "tool_calls", ToolCalls: out}, nil
	}
}

// allRefs is every song_ref the model has seen in tool results so far.
func allRefs(req provider.Request) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range req.Messages {
		if m.Role != "tool" {
			continue
		}
		for _, r := range refRe.FindAllString(m.Text(), -1) {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

func showCall(req provider.Request, title string) pcall {
	raw, _ := json.Marshal(map[string]any{"song_refs": allRefs(req), "title": title})
	return pcall{"show_songs", string(raw)}
}

func searches(n int, prefix string) []pcall {
	out := make([]pcall, n)
	for i := range out {
		out[i] = pcall{"search_songs", fmt.Sprintf(`{"query":"%s %d"}`, prefix, i)}
	}
	return out
}

func offeredNames(req provider.Request) []string {
	var out []string
	for _, d := range req.Tools {
		out = append(out, d.Name)
	}
	return out
}

func systemText(req provider.Request) string {
	if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
		return ""
	}
	return req.Messages[0].Text()
}

func lastUserText(msgs []provider.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Text()
		}
	}
	return ""
}

func stepErr(r ev) map[string]any {
	m, _ := r["error"].(map[string]any)
	return m
}

// limited splits tool results into run and step_limit receipts.
func limited(results []ev) (run, refused []ev) {
	for _, r := range results {
		if e := stepErr(r); e != nil && e["code"] == agent.CodeStepLimit {
			refused = append(refused, r)
		} else {
			run = append(run, r)
		}
	}
	return
}

// 「周杰伦有哪些冷门但好听的歌」: 1 search, 2 find_songs, then a reply of 10
// lookups (search_songs + search_albums) every round. Before D2 the 20-call
// limit was gone in round 3 and show_songs never ran.
func TestAgentRoundLimitReplayColdSongs(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAuto)
	round := 0
	e.model.after = func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
		if req.ToolChoice == "none" {
			return say("这些是比较冷门的几首。")(ctx, req, onText)
		}
		if historyHasWrapNote(req.Messages) {
			return parallelCalls(showCall(req, "周杰伦冷门好歌"), pcall{"search_songs", `{"query":"再核对一下"}`})(ctx, req, onText)
		}
		round++
		switch round {
		case 1:
			return parallelCalls(pcall{"search_songs", `{"query":"周杰伦"}`})(ctx, req, onText)
		case 2:
			return parallelCalls(
				pcall{"find_songs", `{"queries":["晴天 周杰伦","七里香 周杰伦"]}`},
				pcall{"find_songs", `{"queries":["稻香 周杰伦"]}`},
			)(ctx, req, onText)
		}
		ten := searches(6, fmt.Sprintf("核对 %d", round))
		for i := 0; i < 4; i++ {
			ten = append(ten, pcall{"search_albums", fmt.Sprintf(`{"query":"专辑 %d %d"}`, round, i)})
		}
		return parallelCalls(ten...)(ctx, req, onText)
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "周杰伦有哪些冷门但好听的歌", nil)
	if evs[len(evs)-1]["type"] != "done" {
		t.Fatalf("end %v", evs[len(evs)-1])
	}
	reqs := e.model.requests()
	// 8 rounds with every tool, 1 wrap-up round with show_songs only, 1 answer
	if len(reqs) != agent.DefaultMaxRounds+2 {
		t.Fatalf("requests %d", len(reqs))
	}
	for i := 0; i < agent.DefaultMaxRounds; i++ {
		if n := len(reqs[i].Tools); n < 5 {
			t.Fatalf("round %d offered %d tools: exhausted too early", i+1, n)
		}
		if strings.Contains(systemText(reqs[i]), "【收尾】") {
			t.Fatalf("round %d already told to wrap up", i+1)
		}
	}
	wrap := reqs[agent.DefaultMaxRounds]
	if len(offeredNames(wrap)) != len(offeredNames(reqs[0])) {
		t.Fatalf("wrap-up tools changed: %v", offeredNames(wrap))
	}
	if !historyHasWrapNote(wrap.Messages) || !strings.Contains(lastUserText(wrap.Messages), "已用满 8 轮") {
		t.Fatal("wrap-up user hint missing")
	}
	final := reqs[len(reqs)-1]
	if final.ToolChoice != "none" || len(final.Tools) == 0 {
		t.Fatalf("final round tools/tool_choice %+v", final)
	}

	run, refused := limited(find(evs, "tool_result"))
	// rounds 1–7: 1 + 2 + 5×10 = 53; round 8: 7 more reach the 60-call cap, 3 refused;
	// wrap-up: show_songs runs, the extra search is refused.
	if len(run) != agent.DefaultMaxCalls+1 || len(refused) != 4 {
		t.Fatalf("run %d refused %d", len(run), len(refused))
	}
	for _, r := range refused[:3] {
		if stepErr(r)["message"] != "已用满 60 次调用" {
			t.Fatalf("cap receipt %v", stepErr(r))
		}
	}
	var wrapRefused bool
	for _, r := range refused {
		if stepErr(r)["message"] == "已用满 8 轮" {
			wrapRefused = true
			if h, _ := stepErr(r)["hint"].(string); !strings.Contains(h, "show_songs") {
				t.Fatalf("wrap-up receipt %v", stepErr(r))
			}
		}
	}
	if !wrapRefused {
		t.Fatalf("no wrap-up refusal among %d", len(refused))
	}
	// the show_songs of the wrap-up round ran and carries the songs
	calls := find(evs, "tool_call")
	var shown ev
	for _, c := range calls {
		if c["name"] == "show_songs" {
			shown = toolResultForCall(evs, c["id"].(string))
		}
	}
	if shown == nil || shown["ok"] != true {
		t.Fatalf("show_songs %v", shown)
	}
	if songs, _ := shown["result"].(map[string]any)["songs"].([]any); len(songs) == 0 {
		t.Fatalf("no songs shown %v", shown["result"])
	}
	// the model was told why each refused call did not run
	last := reqs[len(reqs)-1]
	if txt := lastToolText(last); !strings.HasPrefix(txt, "已用满 8 轮，这个调用没有执行") {
		t.Fatalf("model receipt %q", txt)
	}
}

// 「推荐几首适合写代码时听的中文歌」 with one over-wide reply: 14 searches at
// once (12 run, 2 get a receipt), then find_songs, then two show_songs lists.
func TestAgentPerRoundCapReplayCodingSongs(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	e.model.steps = []step{
		parallelCalls(searches(14, "写代码 中文")...),
		parallelCalls(pcall{"find_songs", `{"queries":["晴天 周杰伦","稻香 周杰伦","七里香 周杰伦"]}`}),
		func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
			return parallelCalls(showCall(req, "安静的"), showCall(req, "有节奏的"))(ctx, req, onText)
		},
		say("两张清单，按风格分好了。"),
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "推荐几首适合写代码时听的中文歌", nil)
	if evs[len(evs)-1]["type"] != "done" {
		t.Fatalf("end %v", evs[len(evs)-1])
	}
	reqs := e.model.requests()
	if len(reqs) != 4 {
		t.Fatalf("requests %d", len(reqs))
	}
	for i, r := range reqs {
		if len(r.Tools) < 5 {
			t.Fatalf("request %d limited: %v", i, offeredNames(r))
		}
	}
	run, refused := limited(find(evs, "tool_result"))
	if len(run) != agent.DefaultMaxCallsPerRound+1+2 || len(refused) != 2 {
		t.Fatalf("run %d refused %d", len(run), len(refused))
	}
	for _, r := range refused {
		if stepErr(r)["message"] != "一轮最多 12 个调用" {
			t.Fatalf("receipt %v", stepErr(r))
		}
	}
	// receipts follow the calls they answer: the last two of the first reply
	allCalls := find(evs, "tool_call")
	if len(allCalls) < 14 {
		t.Fatalf("calls %d", len(allCalls))
	}
	if toolResultForCall(evs, allCalls[11]["id"].(string))["ok"] != true {
		t.Fatal("call 11 should have run")
	}
	if toolResultForCall(evs, allCalls[12]["id"].(string))["error"] == nil ||
		toolResultForCall(evs, allCalls[13]["id"].(string))["error"] == nil {
		t.Fatal("receipts on the wrong calls")
	}
	if txt := lastToolText(reqs[1]); !strings.HasPrefix(txt, "一轮最多 12 个调用，这个调用没有执行") {
		t.Fatalf("model receipt %q", txt)
	}
}

// agent.toml may set the limits; with show_songs unusable (nothing found yet)
// the wrap-up round still ends in text.
func TestAgentLimitsFromConfig(t *testing.T) {
	e := newAgentEnv(t, agent.ApprovalAsk)
	path := e.srv.agent.Config().Path()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Top-level keys go before the [[services]] tables (appended after them they would belong to the last service).
	raw = append([]byte("maxRounds = 2\nmaxCallsPerRound = 3\n"), raw...)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cs, err := agent.LoadConfig(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.srv.agent.Config().Put(cs.Get()); err != nil {
		t.Fatal(err)
	}
	e.model.after = func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
		if req.ToolChoice == "none" {
			return say("就到这里。")(ctx, req, onText)
		}
		if historyHasWrapNote(req.Messages) {
			return say("收尾。")(ctx, req, onText)
		}
		five := make([]pcall, 5)
		for i := range five {
			five[i] = pcall{"list_platforms", `{}`}
		}
		return parallelCalls(five...)(ctx, req, onText)
	}
	sid := e.newSession(t)
	evs := e.send(t, sid, "一直查", nil)
	reqs := e.model.requests()
	if len(reqs) != 3 || !historyHasWrapNote(reqs[2].Messages) {
		t.Fatalf("requests %d wrap %v", len(reqs), historyHasWrapNote(reqs[2].Messages))
	}
	run, refused := limited(find(evs, "tool_result"))
	if len(run) != 6 || len(refused) != 4 {
		t.Fatalf("run %d refused %d", len(run), len(refused))
	}
	var perRound bool
	for _, r := range refused {
		if stepErr(r)["message"] == "一轮最多 3 个调用" {
			perRound = true
		}
	}
	if !perRound {
		t.Fatalf("no per-round refusal %v", refused[0])
	}
	if evs[len(evs)-1]["type"] != "done" {
		t.Fatal("no done")
	}
	// the settings page saves without these fields: they stay in agent.toml
	if code, _ := e.do(t, "PUT", "/api/agent/config", map[string]any{"approval": "auto"}); code != 200 {
		t.Fatal(code)
	}
	if c := e.srv.agent.Config().Get(); c.MaxRounds != 2 || c.MaxCallsPerRound != 3 || c.Approval != agent.ApprovalAuto {
		t.Fatalf("%+v", c)
	}
}

func TestFindSongsMatchLevel(t *testing.T) {
	s := func(id, name, artist, album string) util.Song {
		return util.Song{Song: model.Song{ID: id, Name: name, Artist: artist, Album: album}, Platform: "netease", Playable: true}
	}
	cases := []struct {
		q, prefer string
		groups    [][]util.Song
		want      string
	}{
		{"晴天 周杰伦", rank.PreferStudio, [][]util.Song{{s("a", "晴天", "周杰伦", "叶惠美")}}, matchExact},
		{"晴天", rank.PreferStudio, [][]util.Song{{s("a", "晴天", "周杰伦", "叶惠美")}}, matchExact},
		// only a live recording exists: the right song, not the version asked for
		{"晴天 周杰伦", rank.PreferStudio, [][]util.Song{{s("l", "晴天 (Live)", "周杰伦", "")}}, matchClose},
		{"晴天 周杰伦", rank.PreferLive, [][]util.Song{{s("l", "晴天 (Live)", "周杰伦", "")}}, matchExact},
		// someone else's upload of the title: close, not exact
		{"晴天 周杰伦", rank.PreferStudio, [][]util.Song{{s("o", "晴天", "别人", "")}}, matchClose},
		{"晴天 周杰伦", rank.PreferStudio, [][]util.Song{{s("x", "雨天", "某某", "")}}, matchUnsure},
	}
	for i, c := range cases {
		p := pickFound(c.q, c.prefer, c.groups)
		if p.match != c.want || p.unsure != (c.want == matchUnsure) {
			t.Fatalf("%d: %q → %s (unsure %v), want %s", i, c.q, p.match, p.unsure, c.want)
		}
	}
}

// The model's rows carry album and match, and no longer the D1 unsure flag;
// the interface keeps unsure (resultView reads it) and gets match too.
func TestFindSongsModelRowsCarryMatch(t *testing.T) {
	srv := d1Server(t, catalogFake("netease", "网易云", nil))
	res, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": []any{"晴天 周杰伦"}})
	if terr != nil {
		t.Fatal(terr)
	}
	row := asJSON(t, tools.ForModel(res))["results"].([]any)[0].(map[string]any)
	if row["match"] != matchExact {
		t.Fatalf("model row %v", row)
	}
	if _, ok := row["unsure"]; ok {
		t.Fatal("model row still has unsure")
	}
	if song := row["song"].(map[string]any); song["album"] == nil || song["album"] == "" {
		t.Fatalf("no album for the model: %v", song)
	}
	ui := asJSON(t, tools.ForUI(res))["results"].([]any)[0].(map[string]any)
	if ui["match"] != matchExact {
		t.Fatalf("ui row %v", ui)
	}
	tool, _ := srv.toolReg.Lookup("find_songs")
	if !strings.Contains(tool.Description, "exact / close 无需再用 search_songs 或 search_albums 核对") {
		t.Fatal("description does not say exact/close need no check")
	}
}
