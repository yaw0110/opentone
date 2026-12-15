package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// record is what agent_messages.payload holds: the OpenAI message as sent to
// the model, plus a ui part the model never sees.
type record struct {
	provider.Message
	UI *recordUI `json:"ui,omitempty"`
}

type recordUI struct {
	Name      string           `json:"name,omitempty"`
	Arguments any              `json:"arguments,omitempty"`
	OK        *bool            `json:"ok,omitempty"`
	Result    any              `json:"result,omitempty"`
	Error     *tools.ToolError `json:"error,omitempty"`
	// Approval: none (no approval needed), approved, rejected, timeout.
	Approval  string `json:"approval,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
	// Failed is the model error that cut an assistant message short.
	Failed *provider.Error `json:"failed,omitempty"`
	// DurationMs (tool): time from the call to its result, approval wait included.
	DurationMs int64 `json:"durationMs,omitempty"`
	// Usage (the assistant message that ends a turn): the turn's total, when the model reported one.
	Usage *provider.Usage `json:"usage,omitempty"`
	// Hidden: do not show in the chat UI (wrap-up hint user messages).
	Hidden bool `json:"hidden,omitempty"`
	// Attempts (assistant): failed tries of this model request before it went through (D-40).
	// The model never sees them.
	Attempts []Attempt `json:"attempts,omitempty"`
	// Queued (user): the message was sent while a turn ran and handed to the model in the middle
	// of that turn (H1c); it did not start the turn.
	Queued bool `json:"queued,omitempty"`
	// Reason (assistant): why the turn ended when it was not simply completed (limit, truncated).
	Reason string `json:"reason,omitempty"`
	// Service and Model (assistant): the saved service (its id in agent.toml) and the model name that
	// produced this reply, so a conversation that moved between models says where each part came from
	// (H1e). The interface does not show them.
	Service string `json:"service,omitempty"`
	Model   string `json:"model,omitempty"`
	// Request (assistant): what the request that produced this reply was made of (H1e).
	Request *RequestInfo `json:"request,omitempty"`
	// Kind (user, hidden): the interface wrote this about something the user did (H1d): card_action
	// or undo. The text goes to the model with the history; it is never shown as a chat bubble.
	Kind string `json:"kind,omitempty"`
	// Ref (note): the tool call id of the card a card_action belongs to.
	Ref string `json:"ref,omitempty"`
	// Data (note): what the interface needs to draw the state again after a reload. The model never sees it.
	Data json.RawMessage `json:"data,omitempty"`
}

// RequestInfo says which request a reply answered, enough to tell whether two requests had the same
// system prompt and tool list without storing either again (H1e). The first reply of a turn has every
// field; a later reply only has ToolChoice, and only when one was sent.
type RequestInfo struct {
	// PromptHash and ToolsHash: first 16 hex digits of the SHA-256 of the system prompt and of the
	// tool list as sent (JSON).
	PromptHash string `json:"promptHash,omitempty"`
	ToolsHash  string `json:"toolsHash,omitempty"`
	// ToolChoice is the tool_choice sent ("" = left to the model).
	ToolChoice string `json:"toolChoice,omitempty"`
	// ContextWindow is the window in tokens the compaction rules used for this turn.
	ContextWindow int `json:"contextWindow,omitempty"`
}

// shortHash is the first 16 hex digits of the SHA-256 of b.
func shortHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// toolsHash fingerprints the tool list the way it goes on the wire.
func toolsHash(defs []provider.ToolDef) string {
	raw, err := json.Marshal(defs)
	if err != nil {
		return ""
	}
	return shortHash(raw)
}

// Attempt is one failed try of a model request that was retried.
type Attempt struct {
	Code    string `json:"code"`
	DelayMs int64  `json:"delayMs"`
}

func boolp(b bool) *bool { return &b }

// UIToolCall is a tool call as the interface shows it.
type UIToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments any    `json:"arguments"`
}

// UIMessage is one message in the interface format of GET /api/agent/sessions/{id}.
type UIMessage struct {
	Seq        int              `json:"seq"`
	Role       string           `json:"role"` // user | assistant | tool | compaction
	Compaction bool             `json:"compaction,omitempty"`
	Text       string           `json:"text,omitempty"`
	ToolCalls  []UIToolCall     `json:"toolCalls,omitempty"`
	ID         string           `json:"id,omitempty"` // tool: the call id
	Name       string           `json:"name,omitempty"`
	Arguments  any              `json:"arguments,omitempty"`
	OK         *bool            `json:"ok,omitempty"`
	Result     any              `json:"result,omitempty"`
	Error      *tools.ToolError `json:"error,omitempty"`
	Approval   string           `json:"approval,omitempty"`
	Cancelled  bool             `json:"cancelled,omitempty"`
	Failed     *provider.Error  `json:"failed,omitempty"`
	DurationMs int64            `json:"durationMs,omitempty"`
	Usage      *provider.Usage  `json:"usage,omitempty"`
	// Attempts (assistant): failed tries of the model request before this reply came (D-40, H1e).
	Attempts []Attempt `json:"attempts,omitempty"`
	// Queued (user): sent during a turn, not the one that started it.
	Queued bool `json:"queued,omitempty"`
	// Reason (assistant): limit or truncated, when the turn ended that way.
	Reason    string `json:"reason,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// parseArgs decodes tool call arguments. Anything that is not a JSON object is
// returned as the raw string with ok false.
func parseArgs(raw string) (map[string]any, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

func argsForUI(raw string) any {
	if m, ok := parseArgs(raw); ok {
		return m
	}
	return raw
}

// Kinds of interface notes (H1d).
const (
	NoteCardAction = "card_action"
	NoteUndo       = "undo"
)

// UINote is one interface note of GET /api/agent/sessions/{id}: what the user did in the interface,
// as the sidecar stored it. The chat does not draw it; cards read their state from it.
type UINote struct {
	Seq       int             `json:"seq"`
	Kind      string          `json:"kind"`
	Text      string          `json:"text"`
	Ref       string          `json:"ref,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt int64           `json:"createdAt"`
}

// isNote reports whether a stored record is an interface note.
func (rec *record) isNote() bool {
	return rec.Role == "user" && rec.UI != nil && rec.UI.Kind != ""
}

func toNotes(rows []store.AgentMessage) []UINote {
	var out []UINote
	for _, row := range rows {
		if row.Role != "user" {
			continue
		}
		var rec record
		if json.Unmarshal(row.Payload, &rec) != nil || !rec.isNote() {
			continue
		}
		out = append(out, UINote{Seq: row.Seq, Kind: rec.UI.Kind, Text: rec.Text(), Ref: rec.UI.Ref, Data: rec.UI.Data, CreatedAt: row.CreatedAt})
	}
	return out
}

func toUI(rows []store.AgentMessage) []UIMessage {
	out := make([]UIMessage, 0, len(rows))
	for _, row := range rows {
		if row.Role == "compaction" {
			out = append(out, UIMessage{Seq: row.Seq, Role: "compaction", Compaction: true, CreatedAt: row.CreatedAt})
			continue
		}
		var rec record
		if json.Unmarshal(row.Payload, &rec) != nil {
			continue
		}
		if rec.UI != nil && rec.UI.Hidden {
			continue
		}
		m := UIMessage{Seq: row.Seq, Role: rec.Role, Text: rec.Text(), CreatedAt: row.CreatedAt}
		switch rec.Role {
		case "assistant":
			for _, c := range rec.ToolCalls {
				m.ToolCalls = append(m.ToolCalls, UIToolCall{ID: c.ID, Name: c.Function.Name, Arguments: argsForUI(c.Function.Arguments)})
			}
		case "tool":
			m.ID = rec.ToolCallID
			m.Text = ""
		}
		if ui := rec.UI; ui != nil {
			m.Cancelled, m.Failed, m.Usage, m.Attempts = ui.Cancelled, ui.Failed, ui.Usage, ui.Attempts
			m.Queued, m.Reason = ui.Queued, ui.Reason
			if rec.Role == "tool" {
				m.DurationMs = ui.DurationMs
				m.Name, m.Arguments, m.OK, m.Result, m.Error, m.Approval = ui.Name, ui.Arguments, ui.OK, ui.Result, ui.Error, ui.Approval
			}
		}
		out = append(out, m)
	}
	return out
}
