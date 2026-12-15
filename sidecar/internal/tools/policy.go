package tools

// Texts shared with existing MCP behaviour. Keep them byte-identical.
const (
	TextWriteOff    = "已在设置里关闭歌单与播放权限"
	TextDownloadOff = "已在设置里关闭下载权限"
)

// State is the switch snapshot a decision is made from.
type State struct {
	MCPOn         bool // [mcp] enabled, and this process may serve external agents (not embedded)
	AllowWrite    bool // [mcp] allowWrite
	AllowDownload bool // [mcp] allowDownload
}

// Decision says whether a tool is listed for a caller and, if called, why not.
// A hidden tool is also denied, with the reason, so a caller that calls it anyway learns why.
type Decision struct {
	Visible bool
	Deny    *ToolError
}

func (d Decision) Allowed() bool { return d.Deny == nil }

// Decide is the single place where sources and the [mcp] switches meet.
//
//   - mcp and cli: the master switch hides everything; allowWrite hides the write
//     tier (write, destructive, get_now_playing); allowDownload hides the download tier.
//   - app: [mcp] switches do not apply; the agent runtime does its own approval.
func Decide(c Caller, t Tool, st State) Decision {
	if !c.Source.Valid() {
		return Decision{Deny: New(CodeInvalidArgs, "未知的调用来源", "来源只能是 app、mcp 或 cli")}
	}
	perm := t.Perm()
	var off *ToolError
	if c.Source != SourceApp {
		switch {
		case !st.MCPOn:
			off = New(CodePermissionOff, "已在设置里关闭外部 agent", "请在 OpenTone 设置里打开『外部 agent（MCP）』")
		case perm == PermWrite && !st.AllowWrite:
			off = New(CodePermissionOff, TextWriteOff, "")
		case perm == PermDownload && !st.AllowDownload:
			off = New(CodePermissionOff, TextDownloadOff, "")
		}
	}
	return Decision{Visible: off == nil, Deny: off}
}
