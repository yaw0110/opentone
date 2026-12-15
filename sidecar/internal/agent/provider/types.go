// Package provider talks to an OpenAI-compatible chat completions endpoint:
// POST {baseURL}/chat/completions with stream:true and tools. It is written on
// the standard library only and tolerates the differences between vendors
// (missing tool call ids, empty arguments, reasoning_content in the stream).
package provider

import "encoding/json"

// Message is one OpenAI chat message. Content is a pointer so an assistant
// message that only calls tools serialises as "content": null.
type Message struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Text returns the content or "".
func (m Message) Text() string {
	if m.Content == nil {
		return ""
	}
	return *m.Content
}

// Str is a helper for Message.Content.
func Str(s string) *string { return &s }

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolDef is one function the model may call. Parameters is a JSON Schema object.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any
}

func (t ToolDef) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Parameters,
		},
	})
}

// Request is one model round. No tools means the model must answer in text.
type Request struct {
	Messages       []Message
	Tools          []ToolDef
	MaxTokens      int // 0 = provider default
	PromptCacheKey string
	// ToolChoice is sent as tool_choice when set (e.g. "none").
	ToolChoice string
}

// Response is the assembled answer of one round.
type Response struct {
	Content      string
	ToolCalls    []ToolCall
	FinishReason string
	Usage        *Usage // nil when the provider did not report it
}
