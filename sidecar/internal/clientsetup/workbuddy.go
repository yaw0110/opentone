package clientsetup

// WorkBuddy-specific parts: home-directory helpers and the wording of the hint shown
// when its config keeps the opentone entry switched off. Everything about writing the
// entry itself is shared in merge.go.

// workBuddyOffNote tells the user the merged entry is still turned off in WorkBuddy's
// own config. Same wording as the settings page (app/src/utils/mcpSetup.ts).
const workBuddyOffNote = "这条在 WorkBuddy 里当前是停用状态，需要去 WorkBuddy 侧栏 插件 → MCP 服务器 里启用（OpenTone 不会替你改这个开关）。"

// WorkBuddyDisabledNote is workBuddyOffNote for callers outside the package.
func WorkBuddyDisabledNote() string { return workBuddyOffNote }

// WorkBuddyPath returns ~/.workbuddy/mcp.json.
func WorkBuddyPath() (string, error) {
	c, _ := Lookup(WorkBuddy)
	return c.Path()
}

// WorkBuddySnippet is the entry WorkBuddy's settings tab shows. Every writable client
// takes the same entry into the same "mcpServers" shape.
func WorkBuddySnippet(command string, args []string) string {
	c, _ := Lookup(WorkBuddy)
	return c.Snippet(command, args)
}
