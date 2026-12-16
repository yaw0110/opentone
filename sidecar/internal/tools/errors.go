package tools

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
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func New(code, message, hint string) *ToolError {
	return &ToolError{Code: code, Message: message, Hint: hint}
}

func (e *ToolError) Error() string { return e.Text() }

// Text is the single line MCP shows. The separator is a Chinese comma so texts
// that existed before the split ("song_ref 已失效，请重新搜索") stay byte-identical.
func (e *ToolError) Text() string {
	if e == nil {
		return ""
	}
	if e.Hint == "" {
		return e.Message
	}
	if e.Message == "" {
		return e.Hint
	}
	return e.Message + "，" + e.Hint
}
