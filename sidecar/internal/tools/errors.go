package tools

import "strings"

// Stable error codes. Clients may branch on them; never rename one.
const (
	CodeInvalidArgs     = "invalid_args"         // missing, wrong type, out of enum
	CodeUnknownTool     = "unknown_tool"         // no tool by that name
	CodePermissionOff   = "permission_off"       // a switch in settings forbids it for this source
	CodeRefExpired      = "ref_expired"          // song_ref unknown or cleaned up
	CodeUIOffline       = "ui_offline"           // no OpenTone window to run it
	CodeUITimeout       = "ui_timeout"           // the window did not answer in time
	CodeRejected        = "rejected"             // the window or the user said no
	CodeMappingRequired = "mapping_required"     // download needs a confirmed mapping first
	CodeNotFound        = "not_found"            // no such playlist, task, platform
	CodeUnsupported     = "unsupported"          // platform lacks the capability
	CodeUpstream        = "upstream_failed"      // the platform failed or timed out
	CodeRateLimited     = "rate_limited"         // too many downloads this minute
	CodeTooMany         = "too_many"             // batch larger than allowed
	CodeInvalidState    = "invalid_state"        // e.g. retrying a running download
	CodeInternal        = "internal"             // our own failure; details only in the log
	CodeSourceDenied    = "source_denied"        // HTTP: a browser (Origin) may only call as app
	CodeIdemConflict    = "idempotency_conflict" // a known idempotency_key used with other arguments
)

// ToolError is what a caller sees when a tool fails. Message is one Chinese
// sentence for the user and the model, Hint the next step, Code a stable short code.
// Neither field carries raw upstream errors, paths or secrets.
// Fix (set by WithFix) names what the caller has to change to get through.
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	Fix     *Fix   `json:"fix,omitempty"`
}

func New(code, message, hint string) *ToolError {
	return &ToolError{Code: code, Message: message, Hint: hint}
}

// Fix is the machine-readable repair for a tool error: the caller reads it
// instead of guessing from the Chinese sentence.
//
// Status is empty when the caller should retry this very tool with the change
// applied; anything else is a step that comes first ("list" = list the tools
// again before retrying; "user" = only the user can do it). Tool is the tool
// the fix applies to (empty = the one that was called).
type Fix struct {
	Action string   `json:"action"`
	Status string   `json:"status,omitempty"`
	Param  string   `json:"param,omitempty"`
	Tool   string   `json:"tool,omitempty"`
	Other  string   `json:"other,omitempty"`
	Values []string `json:"values,omitempty"`
}

// WithFix attaches the machine-readable repair and returns the error. The hint
// is then filled in from it (once: a caller's own hint is never overwritten).
func (e *ToolError) WithFix(f *Fix) *ToolError {
	if e != nil && e.Fix == nil {
		e.Fix = f
		if e.Hint == "" {
			e.Hint = e.fixText()
		}
	}
	return e
}

// Values of Fix.Action: what the caller does before retrying.
const (
	FixList         = "list"          // list the tools again, then retry
	FixUser         = "user"          // only the user can unblock it
	FixMissingParam = "missing_param" // add Fix.Param (see also Fix.Other)
	FixWrongValue   = "wrong_value"   // set Fix.Param to one of Fix.Values
	FixUnknownParam = "unknown_param" // drop Fix.Param, or use Fix.Other
	FixDropParam    = "drop_param"    // give only one of Fix.Param and Fix.Other
	FixUnknownTool  = "unknown_tool"  // the name does not exist
)

func (e *ToolError) Error() string { return e.Text() }

// Text is the single line MCP shows. The separator is a Chinese comma so texts
// that existed before the split ("song_ref 已失效，请重新搜索") stay byte-identical.
// The machine-readable Fix is never part of it: the text is for whoever reads.
func (e *ToolError) Text() string {
	if e == nil {
		return ""
	}
	hint := e.Hint
	if e.Fix != nil {
		hint = e.fixText()
	}
	if hint == "" {
		return e.Message
	}
	if e.Message == "" {
		return hint
	}
	return e.Message + "，" + hint
}

// fixText says the repair in Chinese, naming the schema's own parameters: an
// agent that guessed "song_ids" learns "song_refs".
func (e *ToolError) fixText() string {
	f := e.Fix
	switch f.Action {
	case FixMissingParam:
		s := "按工具说明补上再调用"
		if f.Tool != "" {
			s += "（" + f.Tool + "）"
		}
		if f.Other != "" {
			s += "，不是 " + f.Other
		}
		if len(f.Values) > 0 {
			s += "；可用值 " + strings.Join(f.Values, "、")
		}
		return s
	case FixWrongValue:
		if len(f.Values) == 0 {
			return ""
		}
		if strings.Contains(e.Message, f.Param) {
			return "" // e.g. "mode 只能是 now、next 或 append": already says it
		}
		return strings.Join(f.Values, "、") + " 之一"
	case FixUnknownParam:
		return "可用参数 " + strings.Join(f.Values, "、")
	case FixDropParam:
		return f.Param + " 与 " + f.Other + " 只能给一个，请只保留一个"
	case FixUnknownTool:
		return "先列出可用工具，再用清单里的名字调用"
	}
	return e.Hint
}
