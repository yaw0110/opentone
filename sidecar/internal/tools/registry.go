package tools

import (
	"context"
	"fmt"
	"log"
	"math"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
)

// Policy decides visibility and permission for one caller and tool.
type Policy func(Caller, Tool) Decision

// Registry holds tools in registration order.
type Registry struct {
	mu     sync.RWMutex
	order  []string
	byName map[string]Tool
	policy Policy
	replay *Replays // nil: an idempotent tool always runs
}

func NewRegistry() *Registry {
	return &Registry{byName: map[string]Tool{}}
}

// Register adds a tool. Names must be unique, lowercase with underscores, and the
// tool must have a risk, an object schema and an executor.
func (r *Registry) Register(t Tool) error {
	if t.Name == "" || strings.ToLower(t.Name) != t.Name || strings.ContainsAny(t.Name, " -.") {
		return fmt.Errorf("tools: bad name %q", t.Name)
	}
	switch t.Risk {
	case RiskRead, RiskWrite, RiskDestructive, RiskDownload:
	default:
		return fmt.Errorf("tools: %s: bad risk %q", t.Name, t.Risk)
	}
	switch t.Gate {
	case "", PermRead, PermWrite, PermDownload:
	default:
		return fmt.Errorf("tools: %s: bad gate %q", t.Name, t.Gate)
	}
	if t.Call == nil {
		return fmt.Errorf("tools: %s: no executor", t.Name)
	}
	if t.Schema == nil || t.Schema["type"] != "object" {
		return fmt.Errorf("tools: %s: schema must be an object", t.Name)
	}
	t.addIdemKey()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.byName[t.Name]; dup {
		return fmt.Errorf("tools: duplicate %s", t.Name)
	}
	r.byName[t.Name] = t
	r.order = append(r.order, t.Name)
	return nil
}

// MustRegister panics on a bad definition: tools are static, a mistake is a bug.
func (r *Registry) MustRegister(ts ...Tool) {
	for _, t := range ts {
		if err := r.Register(t); err != nil {
			panic(err)
		}
	}
}

// SetReplays installs the idempotency store. Without one an idempotency_key is
// checked and dropped and the tool runs every time.
func (r *Registry) SetReplays(rp *Replays) {
	r.mu.Lock()
	r.replay = rp
	r.mu.Unlock()
}

// Replays is the installed idempotency store (nil when there is none).
func (r *Registry) Replays() *Replays {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.replay
}

// SetPolicy installs the gate. Without one every source sees and may call everything.
func (r *Registry) SetPolicy(p Policy) {
	r.mu.Lock()
	r.policy = p
	r.mu.Unlock()
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.byName[name]
	return t, ok
}

// All lists every tool in registration order, ignoring the policy.
func (r *Registry) All() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Tool, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.byName[n])
	}
	return out
}

// Visible lists the tools this caller may see, in registration order.
func (r *Registry) Visible(c Caller) []Tool {
	all := r.All()
	out := make([]Tool, 0, len(all))
	for _, t := range all {
		if r.Decide(c, t).Visible {
			out = append(out, t)
		}
	}
	return out
}

// LookupFor is Lookup for one source: a tool limited to other sources is not found.
func (r *Registry) LookupFor(src Source, name string) (Tool, bool) {
	t, ok := r.Lookup(name)
	if !ok || !t.For(src) {
		return Tool{}, false
	}
	return t, true
}

// Decide applies the installed policy. A tool limited to other sources is
// invisible and unknown to this caller, whatever the policy says.
func (r *Registry) Decide(c Caller, t Tool) Decision {
	if c.Source.Valid() && !t.For(c.Source) {
		return Decision{Deny: unknownTool(t.Name)}
	}
	r.mu.RLock()
	p := r.policy
	r.mu.RUnlock()
	if p == nil {
		if !c.Source.Valid() {
			return Decision{Deny: New(CodeInvalidArgs, "未知的调用来源", "来源只能是 app、mcp 或 cli")}
		}
		return Decision{Visible: true}
	}
	return p(c, t)
}

// Invoke looks the tool up, applies the policy, checks arguments against the
// schema, and runs it with the caller in ctx. Errors are always *ToolError.
func (r *Registry) Invoke(ctx context.Context, c Caller, name string, args map[string]any) (any, *ToolError) {
	t, ok := r.Lookup(name)
	if !ok || (c.Source.Valid() && !t.For(c.Source)) {
		return nil, unknownTool(name)
	}
	if d := r.Decide(c, t); d.Deny != nil {
		return nil, d.Deny
	}
	if args == nil {
		args = map[string]any{}
	}
	if terr := Validate(t.Schema, args); terr != nil {
		return nil, terr
	}
	var key string
	if t.Idempotent && r.Replays() != nil {
		var terr *ToolError
		if key, terr = idemKey(args); terr != nil {
			return nil, terr
		}
	}
	// The executor never sees the key: it is not part of what a tool acts on.
	rest := WithoutIdempotencyKey(args)
	run := func() (any, *ToolError) {
		callCtx := WithCaller(WithReplayKey(ctx, key), c)
		if key != "" {
			if inflight, ok := r.Replays().InFlight(c.Source, t.Name, key); ok {
				callCtx = withInFlight(callCtx, inflight)
			}
		}
		res, err := callSafe(callCtx, t, rest)
		return res, AsToolError(t.Name, err) // a typed nil, not a nil error device
	}
	if key == "" {
		return run()
	}
	// Check the key again on a replay: a key that is now malformed was stored by an
	// older build or by an argument that changed; it must not run for it. The key
	// also remembers the arguments: the same key with other arguments is refused
	// rather than answered with the first result (D-50).
	res, terr := r.Replays().Do(c.Source, t.Name, key, argFingerprint(rest), func() *ToolError {
		_, terr := idemKey(args)
		return terr
	}, run)
	return res, terr
}

// callSafe runs a tool and turns a panic into an internal error (D-32): a bug
// in one tool must not take the whole sidecar down. The stack goes to the log.
func callSafe(ctx context.Context, t Tool, args map[string]any) (res any, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("tool %s: panic: %v\n%s", t.Name, p, debug.Stack())
			res, err = nil, New(CodeInternal, "工具内部出错，这次调用没有完成", "请稍后重试")
		}
	}()
	return t.Call(ctx, args)
}

// AsToolError keeps a *ToolError and hides anything else behind a generic one.
// The original text goes to the log only.
func AsToolError(tool string, err error) *ToolError {
	if err == nil {
		return nil
	}
	if te, ok := err.(*ToolError); ok && te != nil {
		return te
	}
	log.Printf("tool %s: %v", tool, err)
	return New(CodeInternal, "操作没有完成", "请稍后重试")
}

// Validate checks args against a hand-written tool schema: required keys,
// property types, string array items and enums. Unknown keys are refused (a
// misspelt parameter, e.g. song_ids for song_refs, would otherwise be silently
// dropped); schemas that allow extras (outputSchema's "additionalProperties":
// true) say so.
// An optional string that is blank counts as omitted (tools treat it so).
// Every error says what to change in ToolError.Fix, and its text names the
// schema's own parameters.
func Validate(schema map[string]any, args map[string]any) *ToolError {
	props, _ := schema["properties"].(map[string]any)
	for _, name := range requiredOf(schema) {
		if v, ok := args[name]; !ok || v == nil {
			return missingParam(props, name)
		}
	}
	for _, name := range sortedKeys(args) {
		if _, known := props[name]; known || args[name] == nil || allowsExtra(schema) {
			continue
		}
		return unknownParam(args, props, name)
	}
	required := map[string]bool{}
	for _, name := range requiredOf(schema) {
		required[name] = true
	}
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		raw := props[name]
		v, ok := args[name]
		if !ok || v == nil {
			continue
		}
		prop, _ := raw.(map[string]any)
		if prop == nil {
			continue
		}
		if s, isStr := v.(string); isStr && !required[name] && strings.TrimSpace(s) == "" {
			continue
		}
		if terr := checkValue(name, prop, v); terr != nil {
			return terr
		}
	}
	return nil
}

func requiredOf(schema map[string]any) []string {
	switch v := schema["required"].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

var typeNames = map[string]string{
	"string": "字符串", "integer": "整数", "number": "数字", "boolean": "布尔值",
	"array": "数组", "object": "对象",
}

func checkValue(name string, prop map[string]any, v any) *ToolError {
	typ, _ := prop["type"].(string)
	if typ != "" && !isType(typ, v) {
		return wrongValue(name, nil, name+" 必须是"+typeNames[typ])
	}
	if typ == "array" {
		items, _ := prop["items"].(map[string]any)
		it, _ := items["type"].(string)
		if it != "" {
			for _, item := range v.([]any) {
				if !isType(it, item) {
					return wrongValue(name, nil, name+" 必须是"+typeNames[it]+"数组")
				}
			}
		}
	}
	if enum := enumOf(prop); len(enum) > 0 {
		s, _ := v.(string)
		for _, want := range enum {
			if s == want {
				return nil
			}
		}
		return New(CodeInvalidArgs, name+" 只能是"+joinOr(enum), "").
			WithFix(&Fix{Action: FixWrongValue, Param: name, Values: enum})
	}
	return nil
}

// missingParam is a required argument the caller left out. The text keeps its
// long-standing wording; Fix.Param names what to add.
func missingParam(props map[string]any, name string) *ToolError {
	f := &Fix{Action: FixMissingParam, Param: name}
	if p, ok := props[name].(map[string]any); ok {
		f.Values = enumOf(p)
	}
	return New(CodeInvalidArgs, "缺少参数 "+name, "").WithFix(f)
}

// unknownParam is a key the schema does not have: often a better name for a
// required one it does (song_ids → song_refs), which the text spells out.
func unknownParam(args, props map[string]any, name string) *ToolError {
	names := sortedKeys(props)
	f := &Fix{Action: FixUnknownParam, Param: name, Values: names}
	msg := "没有参数 " + name
	if misspelt, ok := misspellingFor(args, props, name); ok {
		f.Other = misspelt
		msg += "，是否想用 " + misspelt
	}
	return New(CodeInvalidArgs, msg, "").WithFix(f)
}

// misspellingFor reports whether name looks like a typo of a required argument
// the caller did not send, e.g. song_ids when required song_refs is missing.
func misspellingFor(args, props map[string]any, name string) (string, bool) {
	for _, k := range sortedKeys(props) {
		want := k
		if _, sent := args[want]; sent {
			continue
		}
		if similar(name, want) {
			return want, true
		}
	}
	return "", false
}

// similar: at least half of the longer name's characters are in the other, and
// the prefixes agree (song_ids / song_refs).
func similar(a, b string) bool {
	if a == "" || b == "" || a[0] != b[0] {
		return false
	}
	shared := 0
	for _, r := range a {
		if strings.ContainsRune(b, r) {
			shared++
		}
	}
	longer := max(len([]rune(a)), len([]rune(b)))
	return shared*2 >= longer && len(a) >= 3
}

func wrongValue(name string, values []string, message string) *ToolError {
	return New(CodeInvalidArgs, message, "").WithFix(&Fix{Action: FixWrongValue, Param: name, Values: values})
}

// allowsExtra reports whether the schema says unknown keys are fine.
func allowsExtra(schema map[string]any) bool {
	v, ok := schema["additionalProperties"].(bool)
	return ok && v
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isType(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		switch n := v.(type) {
		case int, int32, int64:
			return true
		case float64:
			return n == math.Trunc(n) && !math.IsInf(n, 0)
		}
		return false
	case "number":
		switch v.(type) {
		case int, int32, int64, float64:
			return true
		}
		return false
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return true
}

func enumOf(prop map[string]any) []string {
	switch v := prop["enum"].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// joinOr renders a、b 或 c, the style the tools already use.
func joinOr(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return " " + list[0]
	}
	return " " + strings.Join(list[:len(list)-1], "、") + " 或 " + list[len(list)-1]
}

func unknownTool(name string) *ToolError {
	return New(CodeUnknownTool, "没有这个工具："+name, "先列出可用工具")
}
