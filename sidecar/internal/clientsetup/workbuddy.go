// Package clientsetup writes OpenTone's MCP entry into third-party agent client configs.
// It merges into the existing file instead of replacing it: other servers and
// every other field stay as the user wrote them.
package clientsetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WorkBuddy is the client id accepted by the command line and the settings API.
const WorkBuddy = "workbuddy"

// Status values describe what one install or uninstall changed.
const (
	StatusCreated   = "created"   // the config file did not exist; a new one was written
	StatusAdded     = "added"     // the file existed without an opentone entry
	StatusUpdated   = "updated"   // the file already had an opentone entry
	StatusUnchanged = "unchanged" // the entry already matches
	StatusRemoved   = "removed"   // the opentone entry was removed
	StatusAbsent    = "absent"    // there was no opentone entry to remove
)

// EntryName is the server key OpenTone writes into mcpServers.
const EntryName = "opentone"

// WorkBuddyDisabledNote tells the user the merged entry is still turned off in
// WorkBuddy's own config. Same wording as the settings page (app/src/utils/mcpSetup.ts).
const WorkBuddyDisabledNote = "这条在 WorkBuddy 里当前是停用状态，需要去 WorkBuddy 侧栏 插件 → MCP 服务器 里启用（OpenTone 不会替你改这个开关）。"

// Result is what one install or uninstall changed. Disabled reports that the
// merged opentone entry is turned off in the client's config ("disabled": true);
// the entry's other fields are kept as they are, so the user has to enable it there.
type Result struct {
	Path     string `json:"path"`
	Status   string `json:"status"`
	Backup   string `json:"backup,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// WorkBuddyPath returns ~/.workbuddy/mcp.json.
func WorkBuddyPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("找不到用户主目录")
	}
	return filepath.Join(home, ".workbuddy", "mcp.json"), nil
}

// SidecarCommand is the absolute path of the running executable, symlinks resolved.
func SidecarCommand() string {
	cmd, err := os.Executable()
	if err != nil {
		return ""
	}
	if abs, err := filepath.Abs(cmd); err == nil {
		cmd = abs
	}
	if resolved, err := filepath.EvalSymlinks(cmd); err == nil {
		cmd = resolved
	}
	return cmd
}

// WorkBuddySnippet is the entry the settings page shows and --print writes.
func WorkBuddySnippet(command string, args []string) string {
	if args == nil {
		args = []string{}
	}
	return `"` + EntryName + `": { "command": ` + jsonText(command) + `, "args": ` + jsonText(args) + ` }`
}

// jsonText matches JSON.stringify in the settings page (no HTML escaping).
func jsonText(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return "null"
	}
	return strings.TrimRight(buf.String(), "\n")
}

// InstallWorkBuddy merges the opentone entry into path, keeping every other
// entry, and copies the old file to a backup before writing. Inside the opentone
// entry only command and args are overwritten; every other key the user added
// there (disabled, env, timeout, …) is left untouched.
func InstallWorkBuddy(command string, args []string, path string) (Result, error) {
	res := Result{Path: path}
	if path == "" {
		return res, errors.New("没有 MCP 配置文件路径")
	}
	if command == "" {
		return res, errors.New("找不到 sidecar 可执行文件")
	}
	if args == nil {
		args = []string{}
	}
	raw, err := os.ReadFile(path)
	existed := true
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			existed = false
		} else {
			return res, fmt.Errorf("读取 %s 失败：%s", path, errText(err))
		}
	}

	top := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	if existed {
		if err := json.Unmarshal(raw, &top); err != nil || top == nil {
			return res, fmt.Errorf("%s 不是合法的 JSON 对象", path)
		}
		if rawServers, ok := top["mcpServers"]; ok && !isJSONNull(rawServers) {
			if err := json.Unmarshal(rawServers, &servers); err != nil || servers == nil {
				return res, fmt.Errorf("%s 里的 mcpServers 不是对象", path)
			}
		}
	}
	if servers == nil {
		servers = map[string]json.RawMessage{}
	}

	commandRaw, err := json.Marshal(command)
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	argsRaw, err := json.Marshal(args)
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	previous, hadEntry := servers[EntryName]
	merged := map[string]json.RawMessage{}
	if hadEntry {
		if err := json.Unmarshal(previous, &merged); err != nil || merged == nil {
			// Not an object (or null): start over rather than fail on a value
			// OpenTone cannot merge into.
			merged = map[string]json.RawMessage{}
		}
	}
	if existed && hadEntry && sameJSON(merged["command"], commandRaw) && sameJSON(merged["args"], argsRaw) {
		res.Status = StatusUnchanged
		res.Disabled = entryDisabled(merged)
		return res, nil
	}

	merged["command"] = commandRaw
	merged["args"] = argsRaw
	mergedRaw, err := json.Marshal(merged)
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	servers[EntryName] = mergedRaw
	res.Disabled = entryDisabled(merged)
	serversRaw, err := json.Marshal(servers)
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	top["mcpServers"] = serversRaw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	out = append(out, '\n')

	if existed {
		backup, err := backupFile(path, raw)
		if err != nil {
			return res, fmt.Errorf("备份 %s 失败：%s", path, errText(err))
		}
		res.Backup = backup
	}
	if err := writeFileAtomic(path, out); err != nil {
		return res, fmt.Errorf("写入 %s 失败：%s", path, errText(err))
	}
	switch {
	case !existed:
		res.Status = StatusCreated
	case hadEntry:
		res.Status = StatusUpdated
	default:
		res.Status = StatusAdded
	}
	return res, nil
}

// UninstallWorkBuddy removes only mcpServers.opentone from path.
func UninstallWorkBuddy(path string) (Result, error) {
	res := Result{Path: path}
	if path == "" {
		return res, errors.New("没有 MCP 配置文件路径")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			res.Status = StatusAbsent
			return res, nil
		}
		return res, fmt.Errorf("读取 %s 失败：%s", path, errText(err))
	}
	top := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return res, fmt.Errorf("%s 不是合法的 JSON 对象", path)
	}
	servers := map[string]json.RawMessage{}
	if rawServers, ok := top["mcpServers"]; ok && !isJSONNull(rawServers) {
		if err := json.Unmarshal(rawServers, &servers); err != nil || servers == nil {
			return res, fmt.Errorf("%s 里的 mcpServers 不是对象", path)
		}
	}
	if _, ok := servers[EntryName]; !ok {
		res.Status = StatusAbsent
		return res, nil
	}
	delete(servers, EntryName)
	serversRaw, err := json.Marshal(servers)
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	top["mcpServers"] = serversRaw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return res, errors.New("无法生成 MCP 配置")
	}
	out = append(out, '\n')

	backup, err := backupFile(path, raw)
	if err != nil {
		return res, fmt.Errorf("备份 %s 失败：%s", path, errText(err))
	}
	if err := writeFileAtomic(path, out); err != nil {
		return res, fmt.Errorf("写入 %s 失败：%s", path, errText(err))
	}
	res.Status = StatusRemoved
	res.Backup = backup
	return res, nil
}

// backupFile copies data to <path>.bak-<timestamp>. It never overwrites an
// existing backup; a second backup in the same second gets a numeric suffix.
func backupFile(path string, data []byte) (string, error) {
	base := path + ".bak-" + time.Now().Format("20060102-150405")
	name := base
	for i := 1; ; i++ {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			name = fmt.Sprintf("%s-%d", base, i)
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(name)
			return "", err
		}
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			_ = os.Remove(name)
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(name)
			return "", err
		}
		return name, nil
	}
}

// writeFileAtomic writes data through a 0600 temp file in the same directory and renames it.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mcp.json.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// entryDisabled reads the entry's own "disabled" key; anything but JSON true is off.
func entryDisabled(entry map[string]json.RawMessage) bool {
	raw, ok := entry["disabled"]
	if !ok {
		return false
	}
	var disabled bool
	if err := json.Unmarshal(raw, &disabled); err != nil {
		return false
	}
	return disabled
}

func sameJSON(a, b []byte) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func errText(err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "没有权限"
	case errors.Is(err, fs.ErrNotExist):
		return "路径不存在"
	case errors.Is(err, fs.ErrExist):
		return "文件已存在"
	default:
		return "读写失败"
	}
}
