package rules

import (
	"errors"
	"strings"
	"testing"
)

func song() Song {
	return Song{
		Key: "netease:1", Title: "\u6674\u5929 (DJ\u7248)", Artist: "\u5468\u6770\u4f26", Album: "\u53f6\u60e0\u7f8e",
		Duration: 269, Platform: "netease", VIP: true,
	}
}

func eval(t *testing.T, rule Rule, s Song, query string) Action {
	t.Helper()
	return New([]Rule{rule}).Evaluate(s, Context{Query: query})
}

func TestTextOpsIgnoreCase(t *testing.T) {
	s := song()
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "contains", Value: "dj"}}}, s, "") != Hide {
		t.Fatal("contains")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "not_contains", Value: "\u4f34\u594f"}}}, s, "") != Hide {
		t.Fatal("not_contains should match when the word is absent")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "not_contains", Value: "dj"}}}, s, "") != None {
		t.Fatal("not_contains should miss when the word is present")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "demote", Conditions: []Condition{{Field: "artist", Op: "equals", Value: "\u5468\u6770\u4f26"}}}, s, "") != Demote {
		t.Fatal("equals")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "artist", Op: "equals", Value: "jay"}}}, s, "") != None {
		t.Fatal("equals is the whole field")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "album", Op: "equals", Value: "\u53f6\u60e0\u7f8e"}}}, s, "") != Hide {
		t.Fatal("album equals")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "regex", Value: "dj"}}}, s, "") != Hide {
		t.Fatal("regex")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "regex", Value: "^\u6674\u5929"}}}, s, "") != Hide {
		t.Fatal("regex anchor")
	}
}

func TestNumberPlatformAndVIP(t *testing.T) {
	s := song()
	num := func(op string, v any) Action {
		return eval(t, Rule{Enabled: true, Match: "all", Action: "demote", Conditions: []Condition{{Field: "duration", Op: op, Value: v}}}, s, "")
	}
	if num("lt", 269) != None || num("lt", 270) != Demote {
		t.Fatal("lt")
	}
	if num("lte", 268) != None || num("lte", 269) != Demote {
		t.Fatal("lte")
	}
	if num("gt", 269) != None || num("gt", 268) != Demote {
		t.Fatal("gt")
	}
	if num("gte", 270) != None || num("gte", 269) != Demote {
		t.Fatal("gte")
	}
	if num("between", []any{float64(200), float64(269)}) != Demote {
		t.Fatal("between inclusive")
	}
	if num("between", []any{float64(1), float64(10)}) != None {
		t.Fatal("between miss")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "platform", Op: "in", Value: []any{"QQ", "netease"}}}}, s, "") != Hide {
		t.Fatal("in")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "platform", Op: "not_in", Value: []any{"kuwo"}}}}, s, "") != Hide {
		t.Fatal("not_in")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "platform", Op: "in", Value: []any{"kuwo"}}}}, s, "") != None {
		t.Fatal("in miss")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "vip", Op: "is", Value: true}}}, s, "") != Hide {
		t.Fatal("vip")
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "vip", Op: "is", Value: false}}}, s, "") != None {
		t.Fatal("vip false")
	}
}

func TestMatchAllAndAny(t *testing.T) {
	s := song()
	conds := []Condition{
		{Field: "title", Op: "contains", Value: "\u6674\u5929"},
		{Field: "artist", Op: "equals", Value: "\u522b\u4eba"},
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "hide", Conditions: conds}, s, "") != None {
		t.Fatal("all needs every condition")
	}
	if eval(t, Rule{Enabled: true, Match: "any", Action: "hide", Conditions: conds}, s, "") != Hide {
		t.Fatal("any needs one condition")
	}
	// A missing duration does not satisfy a number condition, so "all" fails
	// even when the text condition hits.
	short := s
	short.Duration = 0
	mixed := []Condition{
		{Field: "title", Op: "contains", Value: "\u6674\u5929"},
		{Field: "duration", Op: "lt", Value: float64(60)},
	}
	if eval(t, Rule{Enabled: true, Match: "all", Action: "demote", Conditions: mixed}, short, "") != None {
		t.Fatal("missing duration must not satisfy all")
	}
	if eval(t, Rule{Enabled: true, Match: "any", Action: "demote", Conditions: mixed}, short, "") != Demote {
		t.Fatal("any can still hit on the text condition")
	}
}

func TestMissingDurationDoesNotMatchNumbers(t *testing.T) {
	s := song()
	s.Duration = 0
	for _, op := range []string{"lt", "lte", "gt", "gte"} {
		if eval(t, Rule{Enabled: true, Match: "all", Action: "demote", Conditions: []Condition{{Field: "duration", Op: op, Value: float64(1)}}}, s, "") != None {
			t.Fatalf("%s matched a missing duration", op)
		}
	}
	if eval(t, PresetShort(), s, "") != None {
		t.Fatal("preset must ignore a missing duration")
	}
	s.Duration = 30
	if eval(t, PresetShort(), s, "") != Demote {
		t.Fatal("30s should be demoted")
	}
	s.Duration = 60
	if eval(t, PresetShort(), s, "") != None {
		t.Fatal("60s is not under 60")
	}
}

func TestKeywordExemptionAndSongRule(t *testing.T) {
	s := song()
	kw := KeywordRule("DJ")
	if eval(t, kw, s, "\u6674\u5929") != Hide {
		t.Fatal("keyword should hide")
	}
	if eval(t, kw, s, "\u6674\u5929 DJ") != None {
		t.Fatal("keyword in the query is exempt")
	}
	if eval(t, kw, s, "\u6674\u5929dj\u7248") != None {
		t.Fatal("exemption is case-insensitive")
	}
	other := s
	other.Title = "\u4e03\u91cc\u9999"
	other.Artist = "\u5468\u6770\u4f26"
	if eval(t, kw, other, "") != None {
		t.Fatal("keyword should miss")
	}
	if eval(t, SongRule("netease", "1", "\u6674\u5929"), s, "\u6674\u5929") != Hide {
		t.Fatal("song rule")
	}
	if eval(t, SongRule("kuwo", "1", "\u6674\u5929"), s, "") != None {
		t.Fatal("song rule is one key")
	}
}

func TestHideBeatsDemoteAndDisabledIsIgnored(t *testing.T) {
	s := song()
	s.Duration = 30
	eng := New([]Rule{
		PresetShort(),
		SongRule("netease", "1", "\u6674\u5929"),
		{Enabled: false, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "contains", Value: "\u6674"}}},
	})
	if eng.Evaluate(s, Context{}) != Hide {
		t.Fatal("hide wins")
	}
	onlyOff := New([]Rule{{Enabled: false, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "contains", Value: "\u6674"}}}})
	if onlyOff.Evaluate(s, Context{}) != None {
		t.Fatal("disabled")
	}
	got := eng.Actions([]Song{s, {Key: "qq:2", Title: "\u4e03\u91cc\u9999", Duration: 200}}, Context{})
	if len(got) != 2 || got[0] != Hide || got[1] != None {
		t.Fatalf("batch %v", got)
	}
}

func TestValidateRegexAndShape(t *testing.T) {
	bad := Rule{Name: "x", Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "title", Op: "regex", Value: "("}}}
	err := Validate(&bad)
	var inv *Invalid
	if !errors.As(err, &inv) || !strings.Contains(inv.Reason, "\u6b63\u5219") {
		t.Fatalf("regex: %v", err)
	}
	ok := Rule{Name: " \u4e0d\u8981 DJ ", Enabled: true, Match: "any", Action: "demote", Conditions: []Condition{{Field: "title", Op: "contains", Value: " dj "}}}
	if err := Validate(&ok); err != nil {
		t.Fatal(err)
	}
	if ok.Name != "\u4e0d\u8981 DJ" || ok.Conditions[0].Value != "dj" || ok.Builtin != "" {
		t.Fatalf("canon %+v", ok)
	}
	empty := ok
	empty.Name = "  "
	if err := Validate(&empty); err == nil {
		t.Fatal("empty name")
	}
	span := Rule{Name: "n", Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "duration", Op: "between", Value: []any{float64(90), float64(10)}}}}
	if err := Validate(&span); err == nil || !strings.Contains(err.Error(), "\u533a\u95f4") {
		t.Fatalf("between: %v", err)
	}
	wrong := Rule{Name: "n", Enabled: true, Match: "all", Action: "hide", Conditions: []Condition{{Field: "duration", Op: "contains", Value: "x"}}}
	if err := Validate(&wrong); err == nil {
		t.Fatal("op/field mismatch")
	}
}
