package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	plat "github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/rank"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// ---------- helpers ----------

func d1Server(t *testing.T, fakes ...plat.Provider) *Server {
	t.Helper()
	dir := t.TempDir()
	srv, err := New(Options{Token: "t", Config: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data"),
		Registry: plat.NewRegistry(fakes...)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	enableDownloadMCP(t, srv, false) // mcp and cli callers need the master switch
	return srv
}

func invoke(t *testing.T, srv *Server, src tools.Source, name string, args map[string]any) (any, *tools.ToolError) {
	t.Helper()
	return srv.toolReg.Invoke(context.Background(), tools.Caller{Source: src}, name, args)
}

// asJSON round-trips v so tests look at what goes over the wire.
func asJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func d1Catalog() map[string][]model.Song {
	return map[string][]model.Song{
		"晴天 周杰伦": {
			{ID: "live", Name: "晴天 (Live)", Artist: "周杰伦", Album: "地表最强", Duration: 280},
			{ID: "qt", Name: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269},
			{ID: "cover", Name: "晴天", Artist: "某翻唱", Album: "", Duration: 250},
		},
		"七里香 周杰伦": {
			{ID: "qlx", Name: "七里香", Artist: "周杰伦", Album: "七里香", Duration: 299},
			{ID: "qlxdj", Name: "七里香 (DJ版)", Artist: "周杰伦", Album: "混音", Duration: 200},
		},
		"错字 某人": {
			{ID: "far", Name: "完全无关", Artist: "别人", Duration: 200},
		},
	}
}

func catalogFake(id, name string, fail map[string]bool) *plat.Fake {
	songs := d1Catalog()
	return &plat.Fake{IDVal: id, NameVal: name, SearchFn: func(q string, _, _ int) ([]model.Song, bool, error) {
		if fail[q] {
			return nil, false, errors.New("boom")
		}
		out := []model.Song{}
		for _, s := range songs[q] {
			s.ID = id + "-" + s.ID
			out = append(out, s)
		}
		return out, false, nil
	}}
}

// ---------- find_songs ----------

func TestFindSongsShapesForModelAndInterface(t *testing.T) {
	srv := d1Server(t, catalogFake("netease", "网易云", nil), catalogFake("qq", "QQ", nil))
	res, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{
		"queries": []any{"晴天 周杰伦", "七里香 周杰伦", "没有这首 谁"},
	})
	if terr != nil {
		t.Fatal(terr)
	}
	model := asJSON(t, tools.ForModel(res))
	if model["found"].(float64) != 2 || model["not_found"].(float64) != 1 || model["note"] == nil {
		t.Fatalf("counts %v", model)
	}
	rows := model["results"].([]any)
	first := rows[0].(map[string]any)
	song := first["song"].(map[string]any)
	if first["query"] != "晴天 周杰伦" || song["name"] != "晴天" || song["album"] != "叶惠美" || song["platform"] != "netease" {
		t.Fatalf("best is the studio original on the first platform: %v", first)
	}
	for _, k := range []string{"vip", "playable", "cover", "id", "source"} {
		if _, ok := song[k]; ok {
			t.Fatalf("model song has %s: %v", k, song)
		}
	}
	alts := first["alternatives"].([]any)
	if len(alts) == 0 || len(alts) > 2 {
		t.Fatalf("alternatives %v", alts)
	}
	for _, a := range alts {
		if strings.Contains(a.(map[string]any)["name"].(string), "Live") && a.(map[string]any)["artist"] != "周杰伦" {
			t.Fatalf("alt %v", a)
		}
	}
	if second := rows[1].(map[string]any)["song"].(map[string]any); second["name"] != "七里香" {
		t.Fatalf("七里香 picked %v", second)
	}
	miss := rows[2].(map[string]any)
	if miss["not_found"] != true || miss["song"] != nil {
		t.Fatalf("missing row %v", miss)
	}

	// the interface gets whole songs and the refs, same rows
	ui := asJSON(t, tools.ForUI(res))
	urows := ui["results"].([]any)
	u0 := urows[0].(map[string]any)
	ref := u0["song_ref"].(string)
	if ref != song["song_ref"] || u0["song"].(map[string]any)["id"] != "netease-qt" || ui["prefer"] != "studio" {
		t.Fatalf("ui row %v", u0)
	}
	if urows[2].(map[string]any)["not_found"] != true {
		t.Fatalf("ui missing %v", urows[2])
	}
	// refs resolve for the write tools
	if _, err := srv.songsByRefs([]string{ref}); err != nil {
		t.Fatal(err)
	}
}

func TestFindSongsPrefer(t *testing.T) {
	srv := d1Server(t, catalogFake("netease", "网易云", nil))
	pick := func(prefer string) string {
		args := map[string]any{"queries": []any{"晴天 周杰伦"}}
		if prefer != "" {
			args["prefer"] = prefer
		}
		res, terr := invoke(t, srv, tools.SourceMCP, "find_songs", args)
		if terr != nil {
			t.Fatal(terr)
		}
		return asJSON(t, tools.ForModel(res))["results"].([]any)[0].(map[string]any)["song"].(map[string]any)["name"].(string)
	}
	if got := pick(""); got != "晴天" {
		t.Fatalf("default %q", got)
	}
	if got := pick("live"); got != "晴天 (Live)" {
		t.Fatalf("live %q", got)
	}
	if _, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": []any{"x"}, "prefer": "remix"}); terr == nil || terr.Code != tools.CodeInvalidArgs {
		t.Fatalf("bad prefer %v", terr)
	}
}

func TestPickFoundRule(t *testing.T) {
	s := func(id, name, artist string, playable bool) util.Song {
		return util.Song{Song: model.Song{ID: id, Name: name, Artist: artist}, Platform: "netease", Playable: playable}
	}
	// rank order puts the 伴奏 and the live version first; studio wins.
	groups := [][]util.Song{
		{s("acc", "晴天 (伴奏)", "周杰伦", true), s("live", "晴天 (Live)", "周杰伦", true), s("qt", "晴天", "周杰伦", false), s("qt2", "晴天", "周杰伦", true)},
		{s("o", "晴天", "别人", true)},
		{s("x", "雨天", "某某", true)},
	}
	p := pickFound("晴天 周杰伦", rank.PreferStudio, groups)
	if p.best == nil || p.best.ID != "qt2" || p.unsure {
		t.Fatalf("best %+v", p.best)
	}
	if len(p.alts) != 2 || p.alts[0].ID != "o" || p.alts[1].ID != "qt" {
		t.Fatalf("alts %+v", p.alts)
	}
	p = pickFound("晴天 周杰伦", rank.PreferAny, groups)
	if p.best.ID != "acc" {
		t.Fatalf("any keeps rank order (playable first): %s", p.best.ID)
	}
	// nothing matching: still a best row, flagged unsure
	p = pickFound("晴天 周杰伦", rank.PreferStudio, [][]util.Song{{s("x", "雨天", "某某", true)}})
	if p.best == nil || !p.unsure {
		t.Fatalf("unsure %+v", p)
	}
	// the artist named in the query beats an upload by someone else, even when ranked lower
	p = pickFound("安河桥 宋冬野", rank.PreferStudio, [][]util.Song{
		{s("c", "安河桥", "马也_Crabbit", true)},
		{s("o", "安河桥", "宋冬野", true)},
	})
	if p.best.ID != "o" || p.alts[0].ID != "c" {
		t.Fatalf("artist %s", p.best.ID)
	}
	if p := pickFound("q", rank.PreferStudio, nil); p.best != nil {
		t.Fatal("empty search has no best")
	}
}

func TestFindSongsPartialFailureAndLimits(t *testing.T) {
	srv := d1Server(t, catalogFake("netease", "网易云", map[string]bool{"七里香 周杰伦": true}))
	res, terr := invoke(t, srv, tools.SourceCLI, "find_songs", map[string]any{"queries": []any{"晴天 周杰伦", "七里香 周杰伦"}})
	if terr != nil {
		t.Fatal(terr)
	}
	rows := asJSON(t, tools.ForModel(res))["results"].([]any)
	bad := rows[1].(map[string]any)
	if bad["not_found"] != true || bad["reason"] != "平台暂时无法访问" {
		t.Fatalf("failed row %v", bad)
	}
	if _, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": []any{"七里香 周杰伦"}}); terr == nil || terr.Code != tools.CodeUpstream {
		t.Fatalf("all failed %v", terr)
	}
	many := make([]any, 21)
	for i := range many {
		many[i] = fmt.Sprintf("歌 %d", i)
	}
	if _, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": many}); terr == nil || terr.Code != tools.CodeTooMany {
		t.Fatalf("21 queries %v", terr)
	}
	if _, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": []any{}}); terr == nil || terr.Code != tools.CodeInvalidArgs {
		t.Fatalf("no queries %v", terr)
	}
}

func TestFindSongsConcurrencyBounded(t *testing.T) {
	var inflight, peak atomic.Int32
	slow := &plat.Fake{IDVal: "netease", NameVal: "网易云", SearchFn: func(q string, _, _ int) ([]model.Song, bool, error) {
		n := inflight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inflight.Add(-1)
		return []model.Song{{ID: q, Name: q, Artist: "某人", Duration: 200}}, false, nil
	}}
	srv := d1Server(t, slow)
	qs := make([]any, 20)
	for i := range qs {
		qs[i] = fmt.Sprintf("歌%02d", i)
	}
	start := time.Now()
	res, terr := invoke(t, srv, tools.SourceApp, "find_songs", map[string]any{"queries": qs})
	if terr != nil {
		t.Fatal(terr)
	}
	if got := asJSON(t, tools.ForModel(res))["found"].(float64); got != 20 {
		t.Fatalf("found %v", got)
	}
	if p := peak.Load(); p > findParallel || p < 2 {
		t.Fatalf("peak concurrency %d (limit %d)", p, findParallel)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("not parallel")
	}
}

func TestFindSongsVisibleToEverySource(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	for _, src := range []tools.Source{tools.SourceApp, tools.SourceMCP, tools.SourceCLI} {
		if _, ok := srv.toolReg.LookupFor(src, "find_songs"); !ok {
			t.Fatalf("%s cannot see find_songs", src)
		}
	}
}

// ---------- slimmer search and song lists ----------

func TestSearchSongsModelSlimUIUnchanged(t *testing.T) {
	many := &plat.Fake{IDVal: "netease", NameVal: "网易云", SearchFn: func(q string, _, _ int) ([]model.Song, bool, error) {
		var out []model.Song
		for i := 0; i < 12; i++ {
			out = append(out, model.Song{ID: fmt.Sprint(i), Name: fmt.Sprintf("歌%d", i), Artist: "某人", Album: "", Duration: 200})
		}
		return out, false, nil
	}}
	srv := d1Server(t, many)
	res, terr := invoke(t, srv, tools.SourceApp, "search_songs", map[string]any{"query": "歌"})
	if terr != nil {
		t.Fatal(terr)
	}
	m := asJSON(t, tools.ForModel(res))
	if n := len(m["songs"].([]any)); n != 5 || m["total"].(float64) != 12 || !strings.Contains(m["note"].(string), "前 5 组") {
		t.Fatalf("model %d %v", n, m["note"])
	}
	g := m["songs"].([]any)[0].(map[string]any)
	if _, ok := g["album"]; ok {
		t.Fatalf("empty album sent %v", g)
	}
	if _, ok := g["versions"].([]any)[0].(map[string]any)["vip"]; ok {
		t.Fatalf("vip sent %v", g)
	}
	ui := asJSON(t, tools.ForUI(res))
	if n := len(ui["songs"].([]any)); n != 10 {
		t.Fatalf("ui groups %d", n)
	}
	ug := ui["songs"].([]any)[0].(map[string]any)
	if _, ok := ug["album"]; !ok || ug["versions_total"].(float64) != 1 {
		t.Fatalf("ui group changed %v", ug)
	}
	if v := ug["versions"].([]any)[0].(map[string]any); v["vip"] != false || v["playable"] != true {
		t.Fatalf("ui version changed %v", v)
	}
	// an explicit limit still wins for the model
	res, _ = invoke(t, srv, tools.SourceMCP, "search_songs", map[string]any{"query": "歌", "limit": 12})
	if n := len(asJSON(t, tools.ForModel(res))["songs"].([]any)); n != 12 {
		t.Fatalf("limit 12 → %d", n)
	}
}

func TestSongPageModelCap(t *testing.T) {
	big := &plat.Fake{IDVal: "netease", NameVal: "网易云", SongsFn: func(string) ([]model.Song, error) {
		var out []model.Song
		for i := 0; i < 120; i++ {
			out = append(out, model.Song{ID: fmt.Sprint(i), Name: fmt.Sprintf("歌%d", i), Artist: "某人", Duration: 200})
		}
		return out, nil
	}}
	srv := d1Server(t, big)
	res, terr := invoke(t, srv, tools.SourceApp, "get_toplist_songs", map[string]any{"id": "1", "platform": "netease"})
	if terr != nil {
		t.Fatal(terr)
	}
	m := asJSON(t, tools.ForModel(res))
	if n := len(m["songs"].([]any)); n != 50 || m["total"].(float64) != 120 || !strings.Contains(m["note"].(string), "前 50 首") {
		t.Fatalf("model %d %v %v", n, m["total"], m["note"])
	}
	if _, ok := m["songs"].([]any)[0].(map[string]any)["vip"]; ok {
		t.Fatal("vip in model song")
	}
	ui := asJSON(t, tools.ForUI(res))
	if n := len(ui["songs"].([]any)); n != 100 || ui["total"].(float64) != 120 {
		t.Fatalf("ui %d", n)
	}
}

// ---------- compaction and usage, end to end ----------

func TestCompactionKeepsRefsInSummarizedSearch(t *testing.T) {
	e := newAgentEnv(t, "auto")
	sid := e.newSession(t)
	var firstRef string
	e.model.steps = []step{
		modelCalls("search_songs", fixed(`{"query":"晴天"}`)),
		modelCalls("show_songs", func(req provider.Request) string {
			firstRef = lastRef(req)
			return `{"song_refs":["` + firstRef + `"],"title":"晴天"}`
		}),
		say("给你找好了"),
	}
	cfg := e.srv.agent.Config().Get()
	cfg.ContextWindow = 50000
	if err := e.srv.agent.Config().Put(cfg); err != nil {
		t.Fatal(err)
	}
	e.send(t, sid, "找晴天", nil)
	waitIdle(t, e, sid)
	if firstRef == "" {
		t.Fatal("no ref")
	}
	e.send(t, sid, strings.Repeat("堆", 120), nil)
	waitIdle(t, e, sid)
	// third round after compaction: summarized search still has ref in stored session
	var seen provider.Request
	e.model.steps = []step{
		func(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
			seen = req
			return modelCalls("show_songs", fixed(`{"song_refs":["`+firstRef+`"]}`))(ctx, req, onText)
		},
		say("再看一次"),
	}
	evs := e.send(t, sid, "再展示一下", nil)
	var search string
	for _, m := range seen.Messages {
		if m.Role == "tool" && strings.HasPrefix(m.Text(), "search_songs") {
			search = m.Text()
		}
	}
	if search != "" && !strings.Contains(search, firstRef) {
		t.Fatalf("summary lost ref %q", search)
	}
	res := find(evs, "tool_result")
	if len(res) != 1 || res[0]["ok"] != true {
		t.Fatalf("old ref failed %v", res)
	}
	// the session total adds both turns (say reports 12 tokens each)
	u, ok := e.session(t, sid)["usage"].(map[string]any)
	if !ok || u["turns"] != float64(3) {
		t.Fatalf("usage %v", u)
	}
}

func TestContextWindowConfigAPI(t *testing.T) {
	e := newAgentEnv(t, "auto")
	win := agent.MinContextWindow
	if code, _ := e.do(t, "PUT", "/api/agent/config", map[string]any{"model": "m2", "contextWindow": win}); code != 200 {
		t.Fatal(code)
	}
	if got := e.srv.agent.Config().Get(); got.ContextWindow != win || got.Model != "m2" {
		t.Fatalf("%+v", got)
	}
	v := e.session(t, e.newSession(t))
	if cw, ok := v["contextWindow"].(float64); !ok || int(cw) != win {
		t.Fatalf("session view window %v", v["contextWindow"])
	}
}
