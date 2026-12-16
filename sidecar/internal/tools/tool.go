// Package tools is the protocol-free tool registry shared by MCP, the HTTP tool
// API, the command line and the in-app agent. It knows nothing about api.Server:
// executors are registered by the api package at startup.
package tools

import (
	"context"
	"fmt"
	"strings"
)

// Risk is how much a tool can change. Approval and permissions are decided by it.
type Risk string

const (
	RiskRead        Risk = "read"        // only reads
	RiskWrite       Risk = "write"       // a change the user can undo
	RiskDestructive Risk = "destructive" // deletes something
	RiskDownload    Risk = "download"    // uses disk and reaches the platforms
)

// Perm is the [mcp] permission tier that guards a tool for mcp and cli callers.
type Perm string

const (
	PermRead     Perm = "read"     // only the master switch
	PermWrite    Perm = "write"    // mcp.allowWrite
	PermDownload Perm = "download" // mcp.allowDownload
)

// Source is who is calling.
type Source string

const (
	SourceApp Source = "app" // the in-app agent; approval is its own business
	SourceMCP Source = "mcp" // /mcp
	SourceCLI Source = "cli" // the tool subcommand / scripts
)

func (s Source) Valid() bool {
	return s == SourceApp || s == SourceMCP || s == SourceCLI
}

// ParseSource returns false for anything but app, mcp or cli.
func ParseSource(v string) (Source, bool) {
	s := Source(v)
	return s, s.Valid()
}

// Caller travels in the context handed to Tool.Call.
type Caller struct {
	Source Source
	// Confirmed is set by the in-app agent runtime when the user approved this
	// very call in the conversation. With Source app it lets a tool skip its own
	// window confirmation (delete_playlist, download_songs). Nothing outside the
	// runtime sets it.
	Confirmed bool
	// SessionID is the in-app agent session this call belongs to. Only the runtime
	// sets it (Source app); MCP and CLI calls have none. The window uses it to file
	// what the call queues under that conversation.
	SessionID string
}

// ConfirmedInChat reports whether the window confirmation may be skipped.
func (c Caller) ConfirmedInChat() bool { return c.Source == SourceApp && c.Confirmed }

type callerKey struct{}

func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerFrom returns the caller Invoke put in ctx.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// Tool is defined once and served to every entry point.
type Tool struct {
	Name        string
	Description string
	// Schema is a hand-written JSON Schema object. Invoke checks required,
	// type (string, integer, number, boolean, array, object), array item type and enum.
	Schema    map[string]any
	Risk      Risk
	OpenWorld bool
	// Gate overrides the permission tier. Empty derives it from Risk.
	// get_now_playing is Risk read (it changes nothing) but goes through the
	// window channel, so it sits in the write tier.
	Gate Perm
	// Call returns *ToolError for anything the caller should see. Any other error
	// is logged and replaced by a generic internal error.
	Call func(ctx context.Context, args map[string]any) (any, error)
	// Summary is an optional one-line Chinese description of a call for the
	// approval card, e.g. 「删除歌单『跑步』」. Args are already validated.
	Summary func(args map[string]any) string
	// Sources limits who may see and call the tool. Empty means every source.
	// For any other source the tool does not exist: it is not listed and a call
	// is unknown_tool (show_songs is only for the in-app conversation).
	Sources []Source
	// Idempotent marks a tool that changes something: its schema gets the optional
	// idempotency_key and the registry replays the first result for a repeated key
	// (idem.go, D-50). The executor never sees the key.
	Idempotent bool
}

// For reports whether the tool exists for this source.
func (t Tool) For(src Source) bool {
	if len(t.Sources) == 0 {
		return true
	}
	for _, s := range t.Sources {
		if s == src {
			return true
		}
	}
	return false
}

// Shown is a result with two faces: Model is what the model, MCP and the
// command line get (compact), UI is what the in-app conversation draws (full:
// covers, whole song objects). A Call may return it instead of a plain value.
type Shown struct {
	Model any
	UI    any
}

// ForModel is the part of a result a model or an external caller sees.
func ForModel(v any) any {
	if s, ok := v.(Shown); ok {
		return s.Model
	}
	if s, ok := v.(*Shown); ok && s != nil {
		return s.Model
	}
	return v
}

// ForUI is the part of a result the in-app interface draws.
func ForUI(v any) any {
	if s, ok := v.(Shown); ok {
		return s.UI
	}
	if s, ok := v.(*Shown); ok && s != nil {
		return s.UI
	}
	return v
}

// Describe returns Summary(args), or the description when there is none.
func (t Tool) Describe(args map[string]any) string {
	if t.Summary != nil {
		if s := t.Summary(args); s != "" {
			return s
		}
	}
	return t.Description
}

// Perm is the tier that guards the tool.
func (t Tool) Perm() Perm {
	if t.Gate != "" {
		return t.Gate
	}
	switch t.Risk {
	case RiskWrite, RiskDestructive:
		return PermWrite
	case RiskDownload:
		return PermDownload
	default:
		return PermRead
	}
}

// IdemKeyDescription is the schema text for the optional idempotency_key of an
// idempotent tool. One key names one operation; a retry of that same operation
// carries it again, a different operation gets a new one.
const IdemKeyDescription = "可选。重试同一次操作请带同一个 key（例如窗口确认超时 ui_timeout、连接中断后重发）：10 分钟内重复调用不会再次执行，直接返回第一次的结果并标明 replayed: true。不同操作必须用不同的 key，否则会拿到上一个操作的结果。1~64 个可见 ASCII 字符（0x21-0x7E，不含空格）。"

// idemKeyProp is the schema entry addIdemKey attaches.
func idemKeyProp() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": IdemKeyDescription,
		"maxLength":   idemKeyMax,
	}
}

// addIdemKey puts the optional idempotency_key in an idempotent tool's schema.
// The properties map is copied first: tools may share one (inspect_plugin and
// install_plugin do), and only the idempotent owner may grow its schema.
func (t *Tool) addIdemKey() {
	if !t.Idempotent || t.Schema == nil {
		return
	}
	props, _ := t.Schema["properties"].(map[string]any)
	if t.Schema["properties"] != nil && props == nil {
		return // a malformed schema is Register's business
	}
	if _, has := props[idemKeyArg]; has {
		return
	}
	grown := make(map[string]any, len(props)+1)
	for k, v := range props {
		grown[k] = v
	}
	grown[idemKeyArg] = idemKeyProp()
	t.Schema["properties"] = grown
}

// SchemaForModel is the schema a model is offered: a copy, because the request
// encoder may touch it, and for an idempotent tool one without idempotency_key —
// the in-app conversation keys its own calls. External callers get the registry's
// itself and keep the key.
func SchemaForModel(t Tool) map[string]any {
	params := make(map[string]any, len(t.Schema)+1)
	for k, v := range t.Schema {
		params[k] = v
	}
	props, _ := params["properties"].(map[string]any)
	if t.Idempotent && props != nil {
		without := make(map[string]any, len(props))
		for k, v := range props {
			if k != idemKeyArg {
				without[k] = v
			}
		}
		props = without
	}
	if props == nil {
		props = map[string]any{} // some vendors insist on it
	}
	params["properties"] = props
	return params
}

// IdempotencyKeyArg is the argument name of an idempotent tool's key.
const IdempotencyKeyArg = idemKeyArg

// IdempotencyKey is the key an idempotent tool recognizes, checked, for a caller
// that runs a tool itself (the in-app agent runtime runs approval between the
// checks and the call, so it cannot use Registry.Invoke alone).
func IdempotencyKey(args map[string]any) (string, *ToolError) { return idemKey(args) }

// WithoutIdempotencyKey is args without the key, which no tool acts on.
func WithoutIdempotencyKey(args map[string]any) map[string]any {
	if _, has := args[idemKeyArg]; !has {
		return args
	}
	rest := make(map[string]any, len(args))
	for k, v := range args {
		if k != idemKeyArg {
			rest[k] = v
		}
	}
	return rest
}

// idemKey reads and checks the caller's idempotency_key. A missing or blank key
// means "no key". The check is literal: the key is not trimmed, so "," and ", "
// stay different keys.
func idemKey(args map[string]any) (string, *ToolError) {
	raw, ok := args[idemKeyArg]
	if !ok || raw == nil {
		return "", nil
	}
	key, ok := raw.(string)
	if !ok {
		return "", New(CodeInvalidArgs, "idempotency_key 必须是字符串", "")
	}
	if strings.TrimSpace(key) == "" {
		return "", nil
	}
	if len(key) > idemKeyMax {
		return "", New(CodeInvalidArgs,
			fmt.Sprintf("idempotency_key 太长（%d 个字符，上限 %d）", len(key), idemKeyMax),
			"用一个短一点的 key，例如重试时沿用第一次的 key")
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return "", New(CodeInvalidArgs, "idempotency_key 只能包含可见 ASCII 字符（字母、数字、标点，不含空格）",
				"例如 7f3c1a9e-2b44-4b0e-9a55-1c2d3e4f5a6b")
		}
	}
	return key, nil
}

// ReadOnly is what MCP calls readOnlyHint.
func (t Tool) ReadOnly() bool { return t.Risk == RiskRead }

// Destructive is what MCP calls destructiveHint.
func (t Tool) Destructive() bool { return t.Risk == RiskDestructive }
