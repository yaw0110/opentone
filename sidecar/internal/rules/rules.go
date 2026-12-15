// Package rules evaluates user filter rules against songs.
// It is pure: no database and no HTTP. Callers load rules and pass them in.
package rules

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Action is what a matching rule does to a song. None means no rule matched.
// Hide wins over Demote when several rules match.
type Action string

const (
	None   Action = ""
	Hide   Action = "hide"
	Demote Action = "demote"
)

// Song is the slice of a track a rule can see.
// Duration 0 means the platform did not report a length.
type Song struct {
	Key      string // source:id
	Title    string
	Artist   string
	Album    string
	Duration int
	Platform string
	VIP      bool
}

// Context is the text the user already asked for. A keyword blacklist rule
// does not fire when Query contains that keyword (the search text, or the
// title of the song being substituted).
type Context struct {
	Query string
}

// Condition is one comparison. Value's shape depends on Op:
// text ops take a string, between takes two numbers, in/not_in take strings,
// is takes a bool, other number ops take one number.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// Rule is one filter. Match is "all" or "any". Builtin is set only for rules
// synthesized from the keyword and song blacklists; stored rules leave it empty.
type Rule struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Enabled    bool        `json:"enabled"`
	Match      string      `json:"match"`
	Conditions []Condition `json:"conditions"`
	Action     string      `json:"action"`
	Builtin    string      `json:"builtin,omitempty"`
}

// Invalid is a rule the user cannot save. Reason is Chinese, for the API.
type Invalid struct {
	Reason string
}

func (e *Invalid) Error() string { return e.Reason }

func invalid(reason string) error { return &Invalid{Reason: reason} }

// PresetShortID is the duration rule inserted once into a new database.
const PresetShortID = "preset-short"

// PresetShort demotes tracks shorter than a minute. Users may disable or delete it.
func PresetShort() Rule {
	return Rule{
		ID:      PresetShortID,
		Name:    "时长少于 60 秒的片段",
		Enabled: true,
		Match:   "all",
		Conditions: []Condition{
			{Field: "duration", Op: "lt", Value: float64(60)},
		},
		Action: "demote",
	}
}

// KeywordRule hides songs whose title or artist contains keyword, unless the
// user already typed that word.
func KeywordRule(keyword string) Rule {
	k := strings.ToLower(strings.TrimSpace(keyword))
	return Rule{
		ID:      "kw:" + k,
		Name:    k,
		Enabled: true,
		Match:   "any",
		Conditions: []Condition{
			{Field: "title", Op: "contains", Value: k},
			{Field: "artist", Op: "contains", Value: k},
		},
		Action:  "hide",
		Builtin: "keyword",
	}
}

// SongRule hides one source:id. name is only a label.
func SongRule(source, id, name string) Rule {
	key := strings.TrimSpace(source) + ":" + strings.TrimSpace(id)
	return Rule{
		ID:      "song:" + key,
		Name:    name,
		Enabled: true,
		Match:   "all",
		Conditions: []Condition{
			{Field: "key", Op: "equals", Value: key},
		},
		Action:  "hide",
		Builtin: "song",
	}
}

var fieldOps = map[string][]string{
	"title":    {"contains", "not_contains", "equals", "regex"},
	"artist":   {"contains", "not_contains", "equals", "regex"},
	"album":    {"contains", "not_contains", "equals", "regex"},
	"duration": {"lt", "lte", "gt", "gte", "between"},
	"platform": {"in", "not_in"},
	"vip":      {"is"},
}

var fieldName = map[string]string{
	"title": "歌名", "artist": "歌手", "album": "专辑",
	"duration": "时长", "platform": "平台", "vip": "VIP",
}

// Validate checks a user-authored rule and rewrites values into the canonical
// shape stored in the database. Builtin blacklist rules are not validated here:
// they use the internal "key" field.
func Validate(r *Rule) error {
	if r == nil {
		return invalid("规则格式不对")
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return invalid("请填写规则名称")
	}
	if utf8.RuneCountInString(r.Name) > 64 {
		return invalid("规则名称最多 64 个字")
	}
	if r.Match != "all" && r.Match != "any" {
		return invalid("条件组合只能是全部满足或任一满足")
	}
	if r.Action != string(Hide) && r.Action != string(Demote) {
		return invalid("动作只能是隐藏或降权")
	}
	if len(r.Conditions) == 0 {
		return invalid("至少要有一个条件")
	}
	r.Builtin = ""
	for i := range r.Conditions {
		if err := canon(&r.Conditions[i]); err != nil {
			return err
		}
	}
	return nil
}

func canon(c *Condition) error {
	ops := fieldOps[c.Field]
	if ops == nil {
		return invalid(fmt.Sprintf("不认识的字段「%s」", c.Field))
	}
	if !containsStr(ops, c.Op) {
		return invalid(fmt.Sprintf("「%s」不能用这种运算", fieldName[c.Field]))
	}
	switch c.Field {
	case "title", "artist", "album":
		s, ok := c.Value.(string)
		if !ok {
			return invalid(fmt.Sprintf("「%s」的值要是文本", fieldName[c.Field]))
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return invalid("条件的值不能为空")
		}
		if c.Op == "regex" {
			if _, err := regexp.Compile("(?i)" + s); err != nil {
				return invalid("正则表达式无效")
			}
		}
		c.Value = s
	case "duration":
		if c.Op == "between" {
			a, b, ok := twoFloats(c.Value)
			if !ok {
				return invalid("区间需要两个数字")
			}
			if a > b {
				return invalid("区间的起始不能大于结束")
			}
			c.Value = []any{a, b}
			return nil
		}
		n, ok := asFloat(c.Value)
		if !ok {
			return invalid("时长需要数字")
		}
		c.Value = n
	case "platform":
		list, ok := asStrings(c.Value)
		if !ok || len(list) == 0 {
			return invalid("请选择至少一个平台")
		}
		out := make([]any, 0, len(list))
		for _, p := range list {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			return invalid("请选择至少一个平台")
		}
		c.Value = out
	case "vip":
		b, ok := c.Value.(bool)
		if !ok {
			return invalid("VIP 的值只能是是或否")
		}
		c.Value = b
	default:
		return invalid(fmt.Sprintf("不认识的字段「%s」", c.Field))
	}
	return nil
}

// Engine evaluates a fixed list of rules. It is safe for concurrent use.
type Engine struct {
	rules []compiled
}

type compiled struct {
	rule Rule
	re   []*regexp.Regexp
}

// New compiles regex conditions. A rule whose regex does not compile is skipped,
// so a damaged row cannot hide every song.
func New(in []Rule) Engine {
	out := make([]compiled, 0, len(in))
	for _, rule := range in {
		if !rule.Enabled || (rule.Action != string(Hide) && rule.Action != string(Demote)) {
			continue
		}
		c := compiled{rule: rule, re: make([]*regexp.Regexp, len(rule.Conditions))}
		bad := false
		for i, cond := range rule.Conditions {
			if cond.Op != "regex" {
				continue
			}
			pat, _ := cond.Value.(string)
			re, err := regexp.Compile("(?i)" + pat)
			if err != nil {
				bad = true
				break
			}
			c.re[i] = re
		}
		if !bad {
			out = append(out, c)
		}
	}
	return Engine{rules: out}
}

// Evaluate returns Hide if any matching rule hides the song, otherwise Demote
// if any matching rule demotes it.
func (e Engine) Evaluate(song Song, ctx Context) Action {
	var demote bool
	for _, c := range e.rules {
		if !c.matches(song, ctx) {
			continue
		}
		if c.rule.Action == string(Hide) {
			return Hide
		}
		demote = true
	}
	if demote {
		return Demote
	}
	return None
}

// Actions evaluates songs in order. The result lines up with songs.
func (e Engine) Actions(songs []Song, ctx Context) []Action {
	out := make([]Action, len(songs))
	for i, song := range songs {
		out[i] = e.Evaluate(song, ctx)
	}
	return out
}

func (c compiled) matches(song Song, ctx Context) bool {
	if len(c.rule.Conditions) == 0 {
		return false
	}
	if c.rule.Builtin == "keyword" && keywordInQuery(c.rule, ctx.Query) {
		return false
	}
	any := c.rule.Match == "any"
	for i, cond := range c.rule.Conditions {
		ok := condMatches(song, cond, c.re[i])
		if any && ok {
			return true
		}
		if !any && !ok {
			return false
		}
	}
	return !any
}

func keywordInQuery(rule Rule, query string) bool {
	if strings.TrimSpace(query) == "" {
		return false
	}
	q := strings.ToLower(query)
	for _, c := range rule.Conditions {
		s, ok := c.Value.(string)
		if ok && s != "" && strings.Contains(q, strings.ToLower(s)) {
			return true
		}
	}
	return false
}

func condMatches(song Song, c Condition, re *regexp.Regexp) bool {
	switch c.Field {
	case "title", "artist", "album":
		return textOp(fieldText(song, c.Field), c.Op, c.Value, re)
	case "duration":
		if song.Duration <= 0 {
			return false
		}
		return numOp(float64(song.Duration), c.Op, c.Value)
	case "platform":
		return listOp(song.Platform, c.Op, c.Value)
	case "vip":
		want, ok := c.Value.(bool)
		return ok && c.Op == "is" && song.VIP == want
	case "key":
		s, ok := c.Value.(string)
		return ok && c.Op == "equals" && song.Key == s
	default:
		return false
	}
}

func fieldText(song Song, field string) string {
	switch field {
	case "title":
		return song.Title
	case "artist":
		return song.Artist
	case "album":
		return song.Album
	default:
		return ""
	}
}

func textOp(text, op string, value any, re *regexp.Regexp) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	switch op {
	case "contains":
		return strings.Contains(strings.ToLower(text), strings.ToLower(s))
	case "not_contains":
		return !strings.Contains(strings.ToLower(text), strings.ToLower(s))
	case "equals":
		return strings.EqualFold(text, s)
	case "regex":
		return re != nil && re.MatchString(text)
	default:
		return false
	}
}

func numOp(n float64, op string, value any) bool {
	if op == "between" {
		a, b, ok := twoFloats(value)
		return ok && n >= a && n <= b
	}
	v, ok := asFloat(value)
	if !ok {
		return false
	}
	switch op {
	case "lt":
		return n < v
	case "lte":
		return n <= v
	case "gt":
		return n > v
	case "gte":
		return n >= v
	default:
		return false
	}
}

func listOp(platform, op string, value any) bool {
	list, ok := asStrings(value)
	if !ok {
		return false
	}
	hit := false
	for _, p := range list {
		if strings.EqualFold(strings.TrimSpace(p), platform) {
			hit = true
			break
		}
	}
	switch op {
	case "in":
		return hit
	case "not_in":
		return !hit
	default:
		return false
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func twoFloats(v any) (float64, float64, bool) {
	switch x := v.(type) {
	case []any:
		if len(x) != 2 {
			return 0, 0, false
		}
		a, aok := asFloat(x[0])
		b, bok := asFloat(x[1])
		return a, b, aok && bok
	case []float64:
		if len(x) != 2 {
			return 0, 0, false
		}
		return x[0], x[1], true
	default:
		return 0, 0, false
	}
}

func asStrings(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
