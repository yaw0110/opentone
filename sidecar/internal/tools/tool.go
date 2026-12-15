// Package tools is the protocol-free tool registry shared by MCP, the HTTP tool
// API, the command line and the in-app agent. It knows nothing about api.Server:
// executors are registered by the api package at startup.
package tools

import (
	"context"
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

// ReadOnly is what MCP calls readOnlyHint.
func (t Tool) ReadOnly() bool { return t.Risk == RiskRead }

// Destructive is what MCP calls destructiveHint.
func (t Tool) Destructive() bool { return t.Risk == RiskDestructive }
