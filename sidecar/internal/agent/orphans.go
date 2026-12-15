package agent

import (
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// A turn stores the assistant's tool_calls first and each tool result after it
// runs. A process killed in between leaves tool_calls without results, and
// OpenAI-style APIs reject such a history with 400 (D-33). The stored rows stay
// as they are; whoever reads them fills the gap.

// TextOrphan is the synthetic result of a call that never finished.
const TextOrphan = "这次调用没有完成（应用在执行中退出）"

func orphanError() *tools.ToolError { return tools.New(CodeCancelled, TextOrphan, "") }

// fillOrphans returns history where every assistant tool_call has a tool
// message: missing ones are added right after that round's results.
func fillOrphans(msgs []provider.Message) []provider.Message {
	var out []provider.Message
	changed := false
	for i := 0; i < len(msgs); {
		m := msgs[i]
		out = append(out, m)
		i++
		if m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		have := map[string]bool{}
		for i < len(msgs) && msgs[i].Role == "tool" {
			have[msgs[i].ToolCallID] = true
			out = append(out, msgs[i])
			i++
		}
		for _, c := range m.ToolCalls {
			if !have[c.ID] {
				changed = true
				out = append(out, provider.Message{Role: "tool", ToolCallID: c.ID, Content: provider.Str(orphanError().Text())})
			}
		}
	}
	if !changed {
		return msgs
	}
	return out
}

// fillOrphansUI does the same for the session view: a missing result is a
// cancelled step. While a turn runs, calls after the last user message are
// still in flight and left alone.
func fillOrphansUI(msgs []UIMessage, running bool) []UIMessage {
	limit := len(msgs)
	if running {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" {
				limit = i
				break
			}
		}
	}
	var out []UIMessage
	changed := false
	for i := 0; i < len(msgs); {
		m := msgs[i]
		out = append(out, m)
		i++
		if i > limit || m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		have := map[string]bool{}
		for i < len(msgs) && msgs[i].Role == "tool" {
			have[msgs[i].ID] = true
			out = append(out, msgs[i])
			i++
		}
		for _, c := range m.ToolCalls {
			if !have[c.ID] {
				changed = true
				out = append(out, UIMessage{
					Seq: m.Seq, Role: "tool", ID: c.ID, Name: c.Name, Arguments: c.Arguments,
					OK: boolp(false), Error: orphanError(), Cancelled: true, CreatedAt: m.CreatedAt,
				})
			}
		}
	}
	if !changed {
		return msgs
	}
	return out
}
