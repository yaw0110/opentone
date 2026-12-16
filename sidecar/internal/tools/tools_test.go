package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func schema(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if required != nil {
		m["required"] = required
	}
	return m
}

func echo(ctx context.Context, args map[string]any) (any, error) {
	c, _ := CallerFrom(ctx)
	return map[string]any{"source": string(c.Source), "args": args}, nil
}

func sample() Tool {
	return Tool{
		Name: "play", Risk: RiskWrite, Call: echo,
		Schema: schema([]string{"song_refs", "mode"}, map[string]any{
			"song_refs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"mode":      map[string]any{"type": "string", "enum": []string{"now", "next", "append"}},
			"limit":     map[string]any{"type": "integer"},
			"status":    map[string]any{"type": "string", "enum": []any{"queued", "done"}},
			"flag":      map[string]any{"type": "boolean"},
		}),
	}
}

func TestRegisterLookupOrder(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(
		Tool{Name: "b_tool", Risk: RiskRead, Schema: schema(nil, nil), Call: echo},
		Tool{Name: "a_tool", Risk: RiskRead, Schema: schema(nil, nil), Call: echo},
	)
	all := r.All()
	if len(all) != 2 || all[0].Name != "b_tool" || all[1].Name != "a_tool" {
		t.Fatalf("order %v", all)
	}
	if _, ok := r.Lookup("a_tool"); !ok {
		t.Fatal("lookup")
	}
	if _, ok := r.Lookup("nope"); ok {
		t.Fatal("phantom")
	}
	for _, bad := range []Tool{
		{Name: "a_tool", Risk: RiskRead, Schema: schema(nil, nil), Call: echo}, // duplicate
		{Name: "Bad", Risk: RiskRead, Schema: schema(nil, nil), Call: echo},
		{Name: "x", Risk: "risky", Schema: schema(nil, nil), Call: echo},
		{Name: "x", Risk: RiskRead, Schema: schema(nil, nil)},
		{Name: "x", Risk: RiskRead, Schema: map[string]any{"type": "string"}, Call: echo},
		{Name: "x", Risk: RiskRead, Gate: "admin", Schema: schema(nil, nil), Call: echo},
	} {
		if err := r.Register(bad); err == nil {
			t.Fatalf("accepted %+v", bad.Name)
		}
	}
}

func TestInvokeValidation(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(sample())
	ctx := context.Background()
	app := Caller{Source: SourceApp}
	cases := []struct {
		args map[string]any
		msg  string
	}{
		{map[string]any{"mode": "now"}, "缺少参数 song_refs"},
		{map[string]any{"song_refs": nil, "mode": "now"}, "缺少参数 song_refs"},
		{map[string]any{"song_refs": "s_a", "mode": "now"}, "song_refs 必须是数组"},
		{map[string]any{"song_refs": []any{"s_a", 3.0}, "mode": "now"}, "song_refs 必须是字符串数组"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": "later"}, "mode 只能是 now、next 或 append"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": ""}, "mode 只能是 now、next 或 append"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": "now", "limit": 1.5}, "limit 必须是整数"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": "now", "limit": "10"}, "limit 必须是整数"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": "now", "status": "x"}, "status 只能是 queued 或 done"},
		{map[string]any{"song_refs": []any{"s_a"}, "mode": "now", "flag": "yes"}, "flag 必须是布尔值"},
	}
	for _, tc := range cases {
		_, terr := r.Invoke(ctx, app, "play", tc.args)
		if terr == nil || terr.Code != CodeInvalidArgs || terr.Message != tc.msg {
			t.Fatalf("%v: %+v", tc.args, terr)
		}
	}
	// Blank optional string counts as omitted; integral floats are integers.
	res, terr := r.Invoke(ctx, app, "play", map[string]any{
		"song_refs": []any{"s_a"}, "mode": "next", "limit": 10.0, "status": " ",
	})
	if terr != nil {
		t.Fatal(terr)
	}
	if res.(map[string]any)["source"] != "app" {
		t.Fatalf("caller not in ctx %v", res)
	}
	// B3: an unknown key is refused, not ignored, with the schema's names in the hint.
	_, terr = r.Invoke(ctx, app, "play", map[string]any{
		"song_refs": []any{"s_a"}, "mode": "next", "extra": 1,
	})
	if terr == nil || terr.Code != CodeInvalidArgs || terr.Message != "没有参数 extra" || !strings.Contains(terr.Hint, "song_refs") {
		t.Fatalf("unknown key %+v", terr)
	}
	// The misspelling B3 was reported for: song_ids instead of song_refs.
	_, terr = r.Invoke(ctx, app, "play", map[string]any{"song_ids": []any{"s_a"}, "mode": "next"})
	if terr == nil || terr.Code != CodeInvalidArgs || terr.Fix == nil || terr.Fix.Param != "song_refs" {
		t.Fatalf("misspelt %+v", terr)
	}
	if _, terr := r.Invoke(ctx, app, "missing", nil); terr == nil || terr.Code != CodeUnknownTool {
		t.Fatalf("unknown %+v", terr)
	}
	if _, terr := r.Invoke(ctx, Caller{Source: "web"}, "play", nil); terr == nil || terr.Code != CodeInvalidArgs {
		t.Fatalf("bad source %+v", terr)
	}
}

func TestInvokeErrors(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(
		Tool{Name: "typed", Risk: RiskRead, Schema: schema(nil, nil), Call: func(context.Context, map[string]any) (any, error) {
			return nil, New(CodeRefExpired, "song_ref 已失效", "请重新搜索")
		}},
		Tool{Name: "raw", Risk: RiskRead, Schema: schema(nil, nil), Call: func(context.Context, map[string]any) (any, error) {
			return nil, errors.New("dial tcp 10.0.0.1:443: /Users/me/secret")
		}},
	)
	_, terr := r.Invoke(context.Background(), Caller{Source: SourceMCP}, "typed", nil)
	if terr.Code != CodeRefExpired || terr.Text() != "song_ref 已失效，请重新搜索" {
		t.Fatalf("typed %+v %q", terr, terr.Text())
	}
	_, terr = r.Invoke(context.Background(), Caller{Source: SourceMCP}, "raw", nil)
	if terr.Code != CodeInternal || terr.Text() != "操作没有完成，请稍后重试" {
		t.Fatalf("raw leaked %+v", terr)
	}
}

func TestErrorText(t *testing.T) {
	if got := New("x", "只有消息", "").Text(); got != "只有消息" {
		t.Fatal(got)
	}
	if got := New("x", "没有这个歌单", "先用 list_my_playlists 看看").Text(); got != "没有这个歌单，先用 list_my_playlists 看看" {
		t.Fatal(got)
	}
	var nilErr *ToolError
	if nilErr.Text() != "" {
		t.Fatal("nil")
	}
}

func TestToolPermAndHints(t *testing.T) {
	cases := []struct {
		tool       Tool
		perm       Perm
		ro, destro bool
	}{
		{Tool{Risk: RiskRead}, PermRead, true, false},
		{Tool{Risk: RiskWrite}, PermWrite, false, false},
		{Tool{Risk: RiskDestructive}, PermWrite, false, true},
		{Tool{Risk: RiskDownload}, PermDownload, false, false},
		{Tool{Risk: RiskRead, Gate: PermWrite}, PermWrite, true, false},
	}
	for _, tc := range cases {
		if tc.tool.Perm() != tc.perm || tc.tool.ReadOnly() != tc.ro || tc.tool.Destructive() != tc.destro {
			t.Fatalf("%+v", tc.tool)
		}
	}
}

func TestDecideMatrix(t *testing.T) {
	read := Tool{Name: "r", Risk: RiskRead}
	write := Tool{Name: "w", Risk: RiskWrite}
	destroy := Tool{Name: "d", Risk: RiskDestructive}
	now := Tool{Name: "n", Risk: RiskRead, Gate: PermWrite}
	dl := Tool{Name: "dl", Risk: RiskDownload}
	all := []Tool{read, write, destroy, now, dl}
	full := State{MCPOn: true, AllowWrite: true, AllowDownload: true}

	type want struct {
		visible bool
		code    string // "" = allowed
	}
	check := func(label string, c Caller, st State, expect map[string]want) {
		t.Helper()
		for _, tool := range all {
			d := Decide(c, tool, st)
			w := expect[tool.Name]
			code := ""
			if d.Deny != nil {
				code = d.Deny.Code
			}
			if d.Visible != w.visible || code != w.code {
				t.Fatalf("%s %s %s: visible=%v code=%q, want %+v", label, c.Source, tool.Name, d.Visible, code, w)
			}
		}
	}
	ok := want{true, ""}
	off := want{false, CodePermissionOff}
	for _, src := range []Source{SourceMCP, SourceCLI} {
		c := Caller{Source: src}
		check("full", c, full, map[string]want{"r": ok, "w": ok, "d": ok, "n": ok, "dl": ok})
		st := full
		st.MCPOn = false
		check("master off", c, st, map[string]want{"r": off, "w": off, "d": off, "n": off, "dl": off})
		st = full
		st.AllowWrite = false
		check("write off", c, st, map[string]want{"r": ok, "w": off, "d": off, "n": off, "dl": ok})
		st = full
		st.AllowDownload = false
		check("download off", c, st, map[string]want{"r": ok, "w": ok, "d": ok, "n": ok, "dl": off})
	}

	app := Caller{Source: SourceApp}
	closed := State{} // every [mcp] switch off
	check("app ignores mcp switches", app, closed, map[string]want{"r": ok, "w": ok, "d": ok, "n": ok, "dl": ok})

	if d := Decide(Caller{Source: "web"}, read, full); d.Visible || d.Deny == nil {
		t.Fatalf("unknown source %+v", d)
	}
	if d := Decide(Caller{Source: SourceMCP}, write, State{MCPOn: true}); d.Deny.Text() != TextWriteOff {
		t.Fatalf("write text %q", d.Deny.Text())
	}
	if d := Decide(Caller{Source: SourceMCP}, dl, State{MCPOn: true, AllowWrite: true}); d.Deny.Text() != TextDownloadOff {
		t.Fatalf("download text %q", d.Deny.Text())
	}
}

func TestRegistryPolicy(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(
		Tool{Name: "r", Risk: RiskRead, Schema: schema(nil, nil), Call: echo},
		Tool{Name: "w", Risk: RiskWrite, Schema: schema([]string{"x"}, map[string]any{"x": map[string]any{"type": "string"}}), Call: echo},
	)
	st := State{MCPOn: true}
	r.SetPolicy(func(c Caller, tool Tool) Decision { return Decide(c, tool, st) })
	vis := r.Visible(Caller{Source: SourceMCP})
	if len(vis) != 1 || vis[0].Name != "r" {
		t.Fatalf("visible %v", vis)
	}
	if len(r.Visible(Caller{Source: SourceApp})) != 2 {
		t.Fatal("app")
	}
	// Permission is checked before arguments: a denied caller learns nothing about the schema.
	if _, terr := r.Invoke(context.Background(), Caller{Source: SourceMCP}, "w", nil); terr == nil || terr.Code != CodePermissionOff {
		t.Fatalf("denied %+v", terr)
	}
	if _, terr := r.Invoke(context.Background(), Caller{Source: SourceApp}, "w", nil); terr == nil || terr.Code != CodeInvalidArgs {
		t.Fatalf("app args %+v", terr)
	}
}

func TestSourcesAndShown(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(Tool{Name: "only_app", Risk: RiskRead, Sources: []Source{SourceApp}, Schema: map[string]any{"type": "object"},
		Call: func(context.Context, map[string]any) (any, error) {
			return Shown{Model: "short", UI: map[string]any{"full": true}}, nil
		}})
	ctx := context.Background()
	if len(r.Visible(Caller{Source: SourceMCP})) != 0 || len(r.Visible(Caller{Source: SourceCLI})) != 0 || len(r.Visible(Caller{Source: SourceApp})) != 1 {
		t.Fatal("visibility")
	}
	if _, terr := r.Invoke(ctx, Caller{Source: SourceCLI}, "only_app", nil); terr == nil || terr.Code != CodeUnknownTool || terr.Message != "没有这个工具：only_app" {
		t.Fatalf("cli %v", terr)
	}
	if _, ok := r.LookupFor(SourceMCP, "only_app"); ok {
		t.Fatal("LookupFor mcp")
	}
	res, terr := r.Invoke(ctx, Caller{Source: SourceApp}, "only_app", nil)
	if terr != nil || ForModel(res) != "short" || ForUI(res).(map[string]any)["full"] != true {
		t.Fatalf("%v %v", res, terr)
	}
	if ForModel(42) != 42 || ForUI(42) != 42 || ForModel(&Shown{Model: 1}) != 1 {
		t.Fatal("plain values pass through")
	}
}
