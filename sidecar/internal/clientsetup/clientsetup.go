// Package clientsetup writes OpenTone's MCP entry into third-party agent client configs.
// It merges into the existing file instead of replacing it: other servers stay as the
// user wrote them (the file is re-serialized, so formatting and key order are theirs to
// keep, not something we promise).
//
// Every client here is one JSON file with a top-level object of named servers
// (the "mcpServers" shape Claude Desktop, Cursor and WorkBuddy all read), so the
// writer is parameterized by the file path and that top-level key (merge.go). Clients
// whose config mixes other state into the same file (Claude Code's ~/.claude.json) or
// is TOML (Codex) are not written; they keep the copy-paste text in the settings page.
//
// Each client also says how to pick the new entry up (Note / Restart): Claude Desktop
// only reads claude_desktop_config.json at startup, Cursor reloads the server list,
// WorkBuddy has its own enable switch.
package clientsetup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Client ids accepted by the settings API and the command line.
const (
	WorkBuddy     = "workbuddy"
	ClaudeDesktop = "claude-desktop"
	Cursor        = "cursor"
	Codex         = "codex"       // not writable: TOML
	ClaudeCode    = "claude-code" // not writable: mixed into ~/.claude.json
)

// mcpServersKey is the top-level key of the server map in every config this package writes.
const mcpServersKey = "mcpServers"

// Client describes one write target: where its config lives and which top-level
// key holds the servers.
type Client struct {
	ID   string
	Name string
	// Dir is where the client keeps its config, relative to the home directory.
	// The presence of this directory is what GET /api/mcp/clients calls "installed".
	Dir string
	// File is the config file name inside Dir.
	File string
	// Key is the top-level object holding the servers.
	Key string
	// Restart: the client only loads this file at startup, so the user has to quit
	// and reopen it. The settings page says 重新连接 to everyone and adds this hint
	// for these clients.
	Restart bool
	// OffNote: what to do when the client keeps the written entry switched off in
	// its own UI (only clients that read an entry-level "disabled" have one).
	OffNote string
}

// RestartNote is shown for clients that read their config only at startup.
const RestartNote = "它只在启动时读这份配置：完全退出再重新打开才会生效（重启 Claude Desktop）。"

// clients lists the writable clients in the order the settings page shows them.
var clients = []Client{
	{ID: ClaudeDesktop, Name: "Claude Desktop", Dir: "Library/Application Support/Claude", File: "claude_desktop_config.json", Key: mcpServersKey, Restart: true},
	{ID: Cursor, Name: "Cursor", Dir: ".cursor", File: "mcp.json", Key: mcpServersKey},
	{ID: WorkBuddy, Name: "WorkBuddy", Dir: ".workbuddy", File: "mcp.json", Key: mcpServersKey, OffNote: workBuddyOffNote},
}

// OffNoteText is the sentence for an entry that is still switched off in the client.
// Only WorkBuddy has such a switch; the other clients have no way to turn an entry
// off, so a "disabled" key left in their file is something else and the generic
// wording is used instead of pointing at a switch that is not there.
func (c Client) OffNoteText() string {
	if c.OffNote != "" {
		return c.OffNote
	}
	return "这条在 " + c.Name + " 的配置里带着 disabled 字段，OpenTone 不替你改它；如果它在 " + c.Name + " 里不出现，删掉这个字段。"
}

// Clients returns a copy of the writable client list.
func Clients() []Client {
	return append([]Client(nil), clients...)
}

// Lookup finds a writable client by id.
func Lookup(id string) (Client, bool) {
	for _, c := range clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}

// HomeDir is the home directory every path here is relative to (os.UserHomeDir).
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("找不到用户主目录")
	}
	return home, nil
}

// Path is the client's config file. It follows the platform layout of each client:
// macOS puts Claude Desktop's config under ~/Library/Application Support, Windows
// under %APPDATA%\Claude, Linux under ~/.config/Claude; Cursor and WorkBuddy keep
// ~/.cursor and ~/.workbuddy everywhere.
func (c Client) Path() (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return c.PathIn(home), nil
}

// PathIn resolves Path against an explicit home directory (tests, isolated HOME).
func (c Client) PathIn(home string) string {
	if c.ID == ClaudeDesktop {
		if runtime.GOOS == "windows" {
			if appData := os.Getenv("APPDATA"); appData != "" {
				return filepath.Join(appData, "Claude", c.File)
			}
		}
		if runtime.GOOS == "linux" {
			if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
				return filepath.Join(xdg, "Claude", c.File)
			}
			return filepath.Join(home, ".config", "Claude", c.File)
		}
	}
	return filepath.Join(home, filepath.FromSlash(c.Dir), c.File)
}

// DirPath is the client's config directory; its existence means the client is installed.
func (c Client) DirPath() (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return c.DirPathIn(home), nil
}

// DirPathIn is DirPath against an explicit home directory.
func (c Client) DirPathIn(home string) string {
	return filepath.Dir(c.PathIn(home))
}

// Snippet is the entry the settings page shows and `mcp --print` writes: the JSON
// object body, `"opentone": { "command": …, "args": […] }`.
func (c Client) Snippet(command string, args []string) string {
	if args == nil {
		args = []string{}
	}
	return `"` + EntryName + `": { "command": ` + jsonText(command) + `, "args": ` + jsonText(args) + ` }`
}

// Install merges the opentone entry into the client's config file at path.
func (c Client) Install(command string, args []string, path string) (Result, error) {
	res, err := mergeEntry(c, command, args, path)
	res.Client = c.ID
	return res, err
}

// Uninstall removes only the opentone entry from the client's config file at path.
func (c Client) Uninstall(path string) (Result, error) {
	res, err := removeEntry(c, path)
	res.Client = c.ID
	return res, err
}

// State is what GET /api/mcp/clients reports for one client: whether the client
// looks installed and whether its config already has an OpenTone entry.
type State struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Installed: the client's config directory exists. Only then is the one-click button offered.
	Installed bool `json:"installed"`
	// Written: the config has an opentone entry under the client's key.
	Written bool `json:"written"`
	// Writable: this build can write the file (always true for the clients listed here).
	Writable bool `json:"writable"`
	// Restart: the client reads its config only at startup (Claude Desktop).
	Restart bool `json:"restart,omitempty"`
	// Note is the extra line the settings page shows: restart hint, enable hint.
	Note string `json:"note,omitempty"`
}

// States reports every writable client. It only reads; a missing file or directory is not an error.
func States() []State {
	out := make([]State, 0, len(clients))
	for _, c := range clients {
		st := State{ID: c.ID, Name: c.Name, Writable: true, Restart: c.Restart}
		if c.Restart {
			st.Note = RestartNote
		}
		if dir, err := c.DirPath(); err == nil {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				st.Installed = true
			}
		}
		if path, err := c.Path(); err == nil {
			st.Path = path
			st.Written = hasEntry(c, path)
		}
		out = append(out, st)
	}
	return out
}

// hasEntry reads path and reports whether the client's key holds an opentone entry.
// A file that is not readable, not a JSON object, or has no such key holds none (the
// install then fails with the reason).
func hasEntry(c Client, path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	servers, err := serversOf(c, raw)
	if err != nil {
		return false
	}
	_, ok := servers[EntryName]
	return ok
}
