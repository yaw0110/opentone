package clientsetup

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// isolateConfigEnv points every place a client config can be looked up at once into a
// temp dir: HOME, USERPROFILE (Windows home), APPDATA (Claude Desktop on Windows) and
// XDG_CONFIG_HOME (Claude Desktop on Linux). Nothing here may touch the real files.
func isolateConfigEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home
}

// clientPath is the file one client writes under an explicit home (never the real one).
func clientPath(t *testing.T, id, home string) (Client, string) {
	t.Helper()
	c, ok := Lookup(id)
	if !ok {
		t.Fatalf("client %s", id)
	}
	return c, c.PathIn(home)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Both one-click clients take the same "mcpServers.opentone" entry; the only thing
// that differs is the file.
func TestWritableClients(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("layout checked on macOS/Windows only")
	}
	home := t.TempDir()
	cases := []struct{ id, want string }{
		{ClaudeDesktop, filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")},
		{Cursor, filepath.Join(home, ".cursor", "mcp.json")},
		{WorkBuddy, filepath.Join(home, ".workbuddy", "mcp.json")},
	}
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", `C:\Users\someone\AppData\Roaming`)
		cases[0].want = filepath.Join(`C:\Users\someone\AppData\Roaming`, "Claude", "claude_desktop_config.json")
		home = `C:\Users\someone`
		cases[1].want = filepath.Join(home, ".cursor", "mcp.json")
		cases[2].want = filepath.Join(home, ".workbuddy", "mcp.json")
	}
	for _, tc := range cases {
		c, ok := Lookup(tc.id)
		if !ok {
			t.Fatalf("Lookup(%s)", tc.id)
		}
		if got := c.PathIn(home); got != tc.want {
			t.Fatalf("%s path %q, want %q", tc.id, got, tc.want)
		}
		if c.Key != "mcpServers" {
			t.Fatalf("%s key %q", tc.id, c.Key)
		}
	}
	// Claude Code and Codex are listed in the settings page but never written.
	for _, id := range []string{ClaudeCode, Codex} {
		if _, ok := Lookup(id); ok {
			t.Fatalf("%s must not be a write target", id)
		}
	}
	var ids []string
	for _, c := range Clients() {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "claude-desktop,cursor,workbuddy" {
		t.Fatalf("clients %v", ids)
	}
}

// Claude Desktop: a config with other servers and top-level fields keeps all of
// them, and the opentone entry keeps the keys the user added to it.
func TestClaudeDesktopKeepsEverythingElse(t *testing.T) {
	home := t.TempDir()
	claude, path := clientPath(t, ClaudeDesktop, home)
	original := `{
  "mcpServers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem"]},
    "opentone": {"command": "/old/sidecar", "args": ["mcp"], "env": {"KEEP": "1"}}
  },
  "globalShortcut": "Cmd+Shift+Space"
}
`
	writeFile(t, path, original)

	res, err := claude.Install("/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar", []string{"mcp"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Client != ClaudeDesktop || res.Status != StatusUpdated || res.Backup == "" {
		t.Fatalf("result %+v", res)
	}
	got := readJSON(t, path)
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["filesystem"]; !ok {
		t.Fatalf("filesystem entry dropped: %#v", servers)
	}
	entry := servers["opentone"].(map[string]any)
	if entry["command"] != "/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar" {
		t.Fatalf("command %v", entry["command"])
	}
	if env, _ := entry["env"].(map[string]any); env["KEEP"] != "1" {
		t.Fatalf("entry keys dropped: %#v", entry)
	}
	if got["globalShortcut"] != "Cmd+Shift+Space" {
		t.Fatalf("top-level field dropped: %#v", got)
	}
	if res.Disabled {
		t.Fatalf("disabled reported for an entry without the key")
	}
	if strings.Contains(string(mustRead(t, path)), "disabled") {
		t.Fatalf("disabled key invented")
	}
}

// A client that is installed but has no config file yet: created, 0600, and the
// other top-level keys of a fresh file are the client's business (only ours here).
func TestCursorCreatesMissingFile(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o700); err != nil { // Cursor installed
		t.Fatal(err)
	}
	cursor, path := clientPath(t, Cursor, home)
	res, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp", "--config", "/tmp/x.toml"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusCreated || res.Backup != "" {
		t.Fatalf("result %+v", res)
	}
	got := readJSON(t, path)
	entry := got["mcpServers"].(map[string]any)["opentone"].(map[string]any)
	args, _ := entry["args"].([]any)
	if len(args) != 3 || args[0] != "mcp" {
		t.Fatalf("args %#v", entry["args"])
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	// Idempotent: a second write changes nothing.
	second, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp", "--config", "/tmp/x.toml"}, path)
	if err != nil || second.Status != StatusUnchanged || second.Backup != "" {
		t.Fatalf("second %+v %v", second, err)
	}
}

// On Windows Cursor is also ~/.cursor/mcp.json under the (isolated) home.
func TestCursorPathUnderHome(t *testing.T) {
	home := t.TempDir()
	c, path := clientPath(t, Cursor, home)
	if path != filepath.Join(home, ".cursor", "mcp.json") {
		t.Fatalf("path %s", path)
	}
	if c.DirPathIn(home) != filepath.Join(home, ".cursor") {
		t.Fatalf("dir %s", c.DirPathIn(home))
	}
}

func TestUninstallOnlyRemovesOurEntry(t *testing.T) {
	home := t.TempDir()
	claude, path := clientPath(t, ClaudeDesktop, home)
	writeFile(t, path, `{"mcpServers":{"filesystem":{"command":"npx"}},"theme":"dark"}`)
	res, err := claude.Uninstall(path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusAbsent || res.Backup != "" {
		t.Fatalf("absent %+v", res)
	}
	if _, err := claude.Install("/bin/s", []string{"mcp"}, path); err != nil {
		t.Fatal(err)
	}
	res, err = claude.Uninstall(path)
	if err != nil || res.Status != StatusRemoved {
		t.Fatalf("remove %+v %v", res, err)
	}
	got := readJSON(t, path)
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["opentone"]; ok {
		t.Fatalf("opentone still there")
	}
	if _, ok := servers["filesystem"]; !ok || got["theme"] != "dark" {
		t.Fatalf("other data dropped: %#v", got)
	}
}

// States reads the isolated home only: installed = the config directory exists,
// written = the key holds an opentone entry.
func TestStatesUseTheHome(t *testing.T) {
	home := isolateConfigEnv(t)

	states := map[string]State{}
	for _, st := range States() {
		states[st.ID] = st
	}
	for _, id := range []string{ClaudeDesktop, Cursor, WorkBuddy} {
		if st, ok := states[id]; !ok || st.Installed || st.Written || !st.Writable {
			t.Fatalf("%s before: %+v", id, states[id])
		}
	}

	// Install Cursor (directory + config), write into Claude Desktop's file without its directory.
	cursor, cursorPath := clientPath(t, Cursor, home)
	if err := os.MkdirAll(filepath.Dir(cursorPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := cursor.Install("/bin/s", []string{"mcp"}, cursorPath); err != nil {
		t.Fatal(err)
	}
	claude, claudePath := clientPath(t, ClaudeDesktop, home)
	if _, err := claude.Install("/bin/s", []string{"mcp"}, claudePath); err != nil {
		t.Fatal(err)
	}

	states = map[string]State{}
	for _, st := range States() {
		states[st.ID] = st
	}
	if st := states[Cursor]; !st.Installed || !st.Written || st.Path != cursorPath {
		t.Fatalf("cursor %+v", st)
	}
	// The install created the parent directory, so Claude Desktop now counts too.
	if st := states[ClaudeDesktop]; !st.Installed || !st.Written {
		t.Fatalf("claude %+v", st)
	}
	if st := states[WorkBuddy]; st.Installed || st.Written || st.Note != "" || st.Restart {
		t.Fatalf("workbuddy %+v", st)
	}
	raw, err := json.Marshal(states[Cursor])
	if err != nil || strings.Contains(string(raw), `"backup"`) {
		t.Fatalf("state json %s", raw)
	}
}

// backupLatest returns the newest <file>.bak-* entry of list (the one pruneBackups keeps
// last): by timestamp, then by the numeric suffix.
func backupLatest(list []string) (string, bool) {
	if len(list) == 0 {
		return "", false
	}
	key := func(p string) (string, int) {
		rest := p[strings.LastIndex(p, ".bak-")+len(".bak-"):]
		if i := strings.LastIndex(rest, "-"); i > 0 {
			if n, err := strconv.Atoi(rest[i+1:]); err == nil {
				return rest[:i], n
			}
		}
		return rest, 0
	}
	best := list[0]
	bs, bn := key(best)
	for _, p := range list[1:] {
		ps, pn := key(p)
		if ps > bs || (ps == bs && pn > bn) {
			best, bs, bn = p, ps, pn
		}
	}
	return best, true
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A link is a link after the write: the data goes into the file it points at (a
// dotfile manager may keep the config elsewhere), the link itself stays, and the
// backup is made next to the real file.
func TestInstallThroughSymlinkKeepsTheLink(t *testing.T) {
	home := isolateConfigEnv(t)
	claude, link := clientPath(t, ClaudeDesktop, home)
	realDir := t.TempDir()
	real := filepath.Join(realDir, "claude_desktop_config.json")
	original := `{"mcpServers":{"filesystem":{"command":"npx"}},"theme":"dark"}`
	if err := os.WriteFile(real, []byte(original), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks: %v", err)
	}

	res, err := claude.Install("/bin/opentone-sidecar", []string{"mcp"}, link)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusAdded || res.Backup == "" {
		t.Fatalf("result %+v", res)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the config path became a regular file, the link is gone")
	}
	if target, err := os.Readlink(link); err != nil || target != real {
		t.Fatalf("link target %q %v", target, err)
	}
	// The real file got the entry and kept its permissions.
	got := readJSON(t, real)
	if _, ok := got["mcpServers"].(map[string]any)["opentone"]; !ok {
		t.Fatalf("entry not in the linked file: %s", mustRead(t, real))
	}
	if got["theme"] != "dark" {
		t.Fatalf("other top-level field dropped: %s", mustRead(t, real))
	}
	info, err = os.Stat(real)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("existing file mode %v %v", info.Mode().Perm(), err)
	}
	// The backup sits next to the real file, with the original content, and nothing
	// appeared next to the link.
	if wantDir, _ := filepath.EvalSymlinks(realDir); filepath.Dir(res.Backup) != wantDir || !strings.HasPrefix(filepath.Base(res.Backup), "claude_desktop_config.json.bak-") {
		t.Fatalf("backup %s (want next to %s)", res.Backup, real)
	}
	if string(mustRead(t, res.Backup)) != original {
		t.Fatalf("backup content %s", mustRead(t, res.Backup))
	}
	if stray, _ := filepath.Glob(filepath.Dir(link) + "/claude_desktop_config.json*"); len(stray) != 1 {
		t.Fatalf("files next to the link: %v", stray)
	}
	// A dangling link to a file that does not exist yet is not followed either: nothing
	// to write into, so the write fails instead of replacing the link.
	missing := filepath.Join(realDir, "missing.json")
	dangling := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.Install("/bin/opentone-sidecar", []string{"mcp"}, dangling); err == nil {
		t.Fatalf("expected an error for a dangling link")
	}
	if info, err := os.Lstat(dangling); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("dangling link was replaced: %v %v", info, err)
	}
}

// An existing file keeps its permissions (a user may have opened it up to 0644 on
// purpose); only a file OpenTone creates is 0600.
func TestInstallKeepsExistingModeAndCreatesPrivate(t *testing.T) {
	home := isolateConfigEnv(t)
	cursor, path := clientPath(t, Cursor, home)
	writeFile(t, path, `{"mcpServers":{}}`)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp"}, path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("existing file mode changed to %o", info.Mode().Perm())
	}

	claude, fresh := clientPath(t, ClaudeDesktop, home)
	if _, err := claude.Install("/bin/opentone-sidecar", []string{"mcp"}, fresh); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %o", info.Mode().Perm())
	}
}

// The two failures are different, and say which: the file is not JSON, or its
// mcpServers key is not an object.
func TestInstallTellsTheTwoErrorsApart(t *testing.T) {
	home := isolateConfigEnv(t)
	cursor, path := clientPath(t, Cursor, home)
	for _, tc := range []struct{ name, body, want, notWant string }{
		{"bad-json", `{"mcpServers":`, "不是合法的 JSON 对象", "不是对象"},
		{"array-top", `[1,2]`, "不是合法的 JSON 对象", "不是对象"},
		{"bad-servers", `{"mcpServers":[]}`, "mcpServers 不是对象", "不是合法的 JSON 对象"},
		{"string-servers", `{"mcpServers":"x"}`, "mcpServers 不是对象", "不是合法的 JSON 对象"},
	} {
		writeFile(t, path, tc.body)
		_, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp"}, path)
		if err == nil {
			t.Fatalf("%s: expected an error", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.notWant) {
			t.Fatalf("%s: error %q, want %q without %q", tc.name, err, tc.want, tc.notWant)
		}
		if string(mustRead(t, path)) != tc.body {
			t.Fatalf("%s: file changed", tc.name)
		}
	}
}

// A zero-byte file or one with only whitespace is an empty object: the client wrote
// nothing yet, so the entry is added instead of failing.
func TestInstallTreatsEmptyFileAsObject(t *testing.T) {
	home := isolateConfigEnv(t)
	cursor, path := clientPath(t, Cursor, home)
	for _, body := range []string{"", "   \n\t\n"} {
		writeFile(t, path, body)
		res, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp"}, path)
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}
		if res.Status != StatusAdded {
			t.Fatalf("%q: status %s (the file existed, so it is added, not created)", body, res.Status)
		}
		got := readJSON(t, path)
		if _, ok := got["mcpServers"].(map[string]any)["opentone"]; !ok {
			t.Fatalf("%q: entry missing: %s", body, mustRead(t, path))
		}
	}
	// The same for a file whose mcpServers is null.
	writeFile(t, path, `{"mcpServers":null}`)
	if _, err := cursor.Install("/bin/opentone-sidecar", []string{"mcp"}, path); err != nil {
		t.Fatalf("null key: %v", err)
	}
}

// Only the three newest <file>.bak-* copies are kept; each rewrite makes one.
func TestBackupsKeepOnlyTheNewestThree(t *testing.T) {
	home := isolateConfigEnv(t)
	cursor, path := clientPath(t, Cursor, home)
	// Every call changes the entry, so every call after the first makes one backup.
	// Several backups in the same second are <file>.bak-<time>, -1, -2, …; a later
	// second starts again at the bare name, which is why the suffix alone does not give
	// the order and the test asks the file system instead of guessing.
	var made []string
	for i := 0; i < 6; i++ {
		res, err := cursor.Install("/bin/opentone-sidecar-"+strconv.Itoa(i), []string{"mcp"}, path)
		if err != nil {
			t.Fatal(err)
		}
		if res.Backup != "" {
			made = append(made, res.Backup)
		}
	}
	if len(made) < maxBackups {
		t.Fatalf("backups made %d (%v)", len(made), made)
	}
	list := backups(t, path)
	if len(list) != maxBackups {
		t.Fatalf("backups kept %v, want %d", list, maxBackups)
	}
	// A same-second reuse of the bare name (same second, no -n left) is the newest
	// there is: then made[0] is the one that was pruned.
	if made[0] == made[len(made)-1] {
		if _, err := os.Stat(made[0]); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the reused name %s is still there", made[0])
		}
		return
	}
	// Everything but the newest three is gone.
	for _, old := range made[:len(made)-maxBackups] {
		if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("old backup %s still there (kept %v)", old, list)
		}
	}
	// The newest one holds the entry of the write before the last one.
	last, _ := backupLatest(list)
	if !strings.Contains(string(mustRead(t, last)), "/bin/opentone-sidecar-4") {
		t.Fatalf("newest backup %s does not hold the 5th write's entry", mustRead(t, last))
	}

	// A backup from long ago is dropped only once there are more than three.
	old := path + ".bak-20200101-000000"
	if err := os.WriteFile(old, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cursor.Install("/bin/opentone-sidecar-6", []string{"mcp"}, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("oldest backup still there: %v", err)
	}
	if list := backups(t, path); len(list) != maxBackups {
		t.Fatalf("backups %v", list)
	}
	// Uninstall keeps the same limit.
	if _, err := cursor.Uninstall(path); err != nil {
		t.Fatal(err)
	}
	if list := backups(t, path); len(list) != maxBackups {
		t.Fatalf("backups after uninstall %v", list)
	}
}

// The off note is WorkBuddy's own; the other clients get a generic one that does not
// send them to a WorkBuddy menu.
func TestOffNoteIsPerClient(t *testing.T) {
	for _, id := range []string{ClaudeDesktop, Cursor} {
		c, _ := Lookup(id)
		note := c.OffNoteText()
		if strings.Contains(note, "WorkBuddy") || strings.Contains(note, "状态灯") {
			t.Fatalf("%s note %q", id, note)
		}
		if !strings.Contains(note, c.Name) || !strings.Contains(note, "disabled") {
			t.Fatalf("%s note %q", id, note)
		}
	}
	wb, _ := Lookup(WorkBuddy)
	if !strings.Contains(wb.OffNoteText(), "插件 → MCP 服务器") || wb.OffNoteText() != WorkBuddyDisabledNote() {
		t.Fatalf("workbuddy note %q", wb.OffNoteText())
	}
}

// Only Claude Desktop reads its config at startup; the state list says so per client.
func TestStatesCarryRestartPerClient(t *testing.T) {
	isolateConfigEnv(t)
	for _, st := range States() {
		want := st.ID == ClaudeDesktop
		if st.Restart != want || (want && (!strings.Contains(st.Note, "重启") || !strings.Contains(st.Note, "Claude Desktop"))) {
			t.Fatalf("%s restart %v note %q", st.ID, st.Restart, st.Note)
		}
		if !want && st.Note != "" {
			t.Fatalf("%s unexpected note %q", st.ID, st.Note)
		}
	}
}
