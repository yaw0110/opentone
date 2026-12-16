package clientsetup

// Shared writer for every client in this package: one JSON file with a top-level
// object of named servers. mergeEntry / removeEntry change only the opentone entry
// under the client's key, leave the rest of the file's content as it is, back the old
// file up under <file>.bak-<timestamp> (at most maxBackups kept per file) and replace
// the file atomically.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Status values describe what one install or uninstall changed.
const (
	StatusCreated   = "created"   // the config file did not exist; a new one was written
	StatusAdded     = "added"     // the file existed without an opentone entry
	StatusUpdated   = "updated"   // the file already had an opentone entry
	StatusUnchanged = "unchanged" // the entry already matches
	StatusRemoved   = "removed"   // the opentone entry was removed
	StatusAbsent    = "absent"    // there was no opentone entry to remove
)

// EntryName is the server key OpenTone writes into the client's server map.
const EntryName = "opentone"

// maxBackups is how many <file>.bak-<timestamp> copies are kept per config file; the
// oldest ones are deleted after a new backup is written.
const maxBackups = 3

// Result is what one install or uninstall changed. Disabled reports that the
// merged opentone entry is turned off in the client's config ("disabled": true);
// the entry's other fields are kept as they are, so the user has to enable it
// in that client.
type Result struct {
	Client   string `json:"client"`
	Path     string `json:"path"`
	Status   string `json:"status"`
	Backup   string `json:"backup,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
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

// parseConfig splits a client config into its top-level object and the server map
// under the client's key. An empty or whitespace-only file is an empty object (the
// client has not written anything yet). The two failures are told apart: the file not
// being a JSON object, and the client's key not holding an object.
func parseConfig(c Client, raw []byte) (top, servers map[string]json.RawMessage, err error) {
	top = map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &top); err != nil || top == nil {
			return nil, nil, errors.New("不是合法的 JSON 对象")
		}
	}
	servers = map[string]json.RawMessage{}
	if rawServers, ok := top[c.Key]; ok && !isJSONNull(rawServers) {
		if err := json.Unmarshal(rawServers, &servers); err != nil || servers == nil {
			return nil, nil, fmt.Errorf("%s 不是对象，拒绝改写", c.Key)
		}
	}
	return top, servers, nil
}

// serversOf is parseConfig for the callers that only need the server map.
func serversOf(c Client, raw []byte) (map[string]json.RawMessage, error) {
	_, servers, err := parseConfig(c, raw)
	return servers, err
}

// readServers reads path into its server map. existed=false means the file is not there.
func readServers(c Client, path string) (servers map[string]json.RawMessage, raw []byte, existed bool, err error) {
	raw, err = os.ReadFile(path)
	existed = true
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]json.RawMessage{}, nil, false, nil
		}
		return nil, nil, false, fmt.Errorf("读取 %s 失败：%s", path, errText(err))
	}
	servers, err = serversOf(c, raw)
	if err != nil {
		return nil, nil, true, fmt.Errorf("%s %s", path, err.Error())
	}
	return servers, raw, true, nil
}

// mergeEntry merges the opentone entry into the client's server map at path, keeping
// every other entry and top-level field, and copies the old file to a backup before
// writing. Inside the opentone entry only command and args are overwritten; every
// other key the user added there (disabled, env, timeout, …) is left untouched.
func mergeEntry(c Client, command string, args []string, path string) (Result, error) {
	res := Result{Client: c.ID, Path: path}
	if path == "" {
		return res, errors.New("没有 MCP 配置文件路径")
	}
	if command == "" {
		return res, errors.New("找不到 sidecar 可执行文件")
	}
	if args == nil {
		args = []string{}
	}
	servers, raw, existed, err := readServers(c, path)
	if err != nil {
		return res, err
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
	backup, err := writeServers(c, path, servers, raw, existed)
	if err != nil {
		return res, err
	}
	res.Backup = backup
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

// removeEntry deletes only servers.opentone from the client's config at path.
func removeEntry(c Client, path string) (Result, error) {
	res := Result{Client: c.ID, Path: path}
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
	servers, err := serversOf(c, raw)
	if err != nil {
		return res, fmt.Errorf("%s %s", path, err.Error())
	}
	if _, ok := servers[EntryName]; !ok {
		res.Status = StatusAbsent
		return res, nil
	}
	delete(servers, EntryName)
	backup, err := writeServers(c, path, servers, raw, true)
	if err != nil {
		return res, err
	}
	res.Status = StatusRemoved
	res.Backup = backup
	return res, nil
}

// writeServers replaces the client's key in path with servers, keeping every other
// top-level field. The old file is copied to a backup first when it existed; the
// backup path comes back so the caller can tell the user about it.
func writeServers(c Client, path string, servers map[string]json.RawMessage, raw []byte, existed bool) (string, error) {
	top, _, err := parseConfig(c, raw)
	if err != nil {
		return "", fmt.Errorf("%s %s", path, err.Error())
	}
	if !existed {
		top = map[string]json.RawMessage{}
	}
	serversRaw, err := json.Marshal(servers)
	if err != nil {
		return "", errors.New("无法生成 MCP 配置")
	}
	top[c.Key] = serversRaw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return "", errors.New("无法生成 MCP 配置")
	}
	out = append(out, '\n')
	backup := ""
	if existed {
		backup, err = backupFile(path, raw)
		if err != nil {
			return "", fmt.Errorf("备份 %s 失败：%s", path, errText(err))
		}
	}
	if err := writeFileAtomic(path, out); err != nil {
		return "", fmt.Errorf("写入 %s 失败：%s", path, errText(err))
	}
	return backup, nil
}

// backupFile copies data to <path>.bak-<timestamp> — next to the file a symbolic link
// points at, not next to the link. It never overwrites an existing backup; a second
// backup in the same second gets a numeric suffix. Only the newest maxBackups are kept.
func backupFile(path string, data []byte) (string, error) {
	target, err := resolveTarget(path)
	if err != nil {
		return "", err
	}
	base := target + ".bak-" + time.Now().Format("20060102-150405")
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
		pruneBackups(target)
		return name, nil
	}
}

// pruneBackups deletes all but the newest maxBackups copies of target. Best effort:
// failing to delete an old copy does not fail the write that already happened.
func pruneBackups(target string) {
	list, err := filepath.Glob(globEscape(target) + ".bak-*")
	if err != nil || len(list) <= maxBackups {
		return
	}
	// Oldest first: by timestamp, then numeric suffix (within one second "…-2" is newer
	// than "…-1", while sorting the strings puts it the other way round). A tie between
	// the bare name and "…-n" cannot be ordered from the names alone; it does not matter,
	// both are the same second and one of them goes.
	sort.SliceStable(list, func(i, j int) bool {
		sa, na := splitBackupStamp(strings.TrimPrefix(list[i], target+".bak-"))
		sb, nb := splitBackupStamp(strings.TrimPrefix(list[j], target+".bak-"))
		if sa != sb {
			return sa < sb
		}
		return na < nb
	})
	for _, old := range list[:len(list)-maxBackups] {
		_ = os.Remove(old)
	}
}

// splitBackupStamp splits "<timestamp>" / "<timestamp>-<n>" into the timestamp and the
// numeric suffix (0 when there is none).
func splitBackupStamp(rest string) (string, int) {
	if i := strings.LastIndex(rest, "-"); i > 0 {
		if n, err := strconv.Atoi(rest[i+1:]); err == nil {
			return rest[:i], n
		}
	}
	return rest, 0
}

// globEscape makes a path literal for filepath.Glob, which has no wildcard escaping of
// its own (a "[" in a file name would otherwise start a character class).
func globEscape(path string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `*`, `\*`, `?`, `\?`).Replace(path)
}

// resolveTarget follows a symbolic link to the file it points at. Users who keep their
// client config in a synced folder (dotfile managers, …) leave a link behind; writing
// must land in the real file, not replace the link with a regular one.
func resolveTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		return "", err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

// writeFileAtomic writes data through a temp file in the same directory and renames it
// over the target: a target that is a symbolic link keeps being a link and the data
// goes into the file it points at. An existing file keeps its permissions; a new one
// is 0600.
func writeFileAtomic(path string, data []byte) error {
	target, err := resolveTarget(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".mcp.json.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(mode); err != nil {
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
	return os.Rename(tmp, target)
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
