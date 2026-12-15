package clientsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	list, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(list)
	return list
}

func TestInstallKeepsOtherEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".workbuddy", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{
  "mcpServers": {
    "rhino": {
      "command": "/usr/local/bin/rhino",
      "args": ["serve", "--port", "8000"],
      "disabled": true,
      "env": {"RHINO_TOKEN": "secret"}
    },
    "remote": {"type": "streamableHttp", "url": "https://example.com/mcp"}
  },
  "theme": {"mode": "dark", "compact": true}
}
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := InstallWorkBuddy("/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar", []string{"mcp"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusAdded {
		t.Fatalf("status %s", res.Status)
	}
	got := readJSON(t, path)
	servers := got["mcpServers"].(map[string]any)
	wantRhino := map[string]any{
		"command":  "/usr/local/bin/rhino",
		"args":     []any{"serve", "--port", "8000"},
		"disabled": true,
		"env":      map[string]any{"RHINO_TOKEN": "secret"},
	}
	if !reflect.DeepEqual(servers["rhino"], wantRhino) {
		t.Fatalf("rhino changed: %#v", servers["rhino"])
	}
	wantRemote := map[string]any{"type": "streamableHttp", "url": "https://example.com/mcp"}
	if !reflect.DeepEqual(servers["remote"], wantRemote) {
		t.Fatalf("remote changed: %#v", servers["remote"])
	}
	wantTheme := map[string]any{"mode": "dark", "compact": true}
	if !reflect.DeepEqual(got["theme"], wantTheme) {
		t.Fatalf("top-level field changed: %#v", got["theme"])
	}
	wantEntry := map[string]any{
		"command": "/Applications/OpenTone.app/Contents/MacOS/opentone-sidecar",
		"args":    []any{"mcp"},
	}
	if !reflect.DeepEqual(servers["opentone"], wantEntry) {
		t.Fatalf("opentone %#v", servers["opentone"])
	}
}

func TestInstallIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(path, []byte(`{"mcpServers":{"rhino":{"command":"rhino"},"opentone":{"command":"old","args":[]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := InstallWorkBuddy("/bin/opentone-sidecar", []string{"mcp"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != StatusUpdated {
		t.Fatalf("first status %s", first.Status)
	}
	afterFirst, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(backups(t, path)); n != 1 {
		t.Fatalf("backups after first run %d", n)
	}
	second, err := InstallWorkBuddy("/bin/opentone-sidecar", []string{"mcp"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != StatusUnchanged {
		t.Fatalf("second status %s", second.Status)
	}
	if second.Backup != "" {
		t.Fatalf("no backup expected on unchanged run: %s", second.Backup)
	}
	afterSecond, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterFirst) != string(afterSecond) {
		t.Fatalf("file changed on second run:\n%s\n---\n%s", afterFirst, afterSecond)
	}
	if n := len(backups(t, path)); n != 1 {
		t.Fatalf("backups after second run %d", n)
	}
}

func TestInstallCreatesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	original := `{"mcpServers":{"rhino":{"command":"rhino"}}}` + "\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := InstallWorkBuddy("/bin/opentone-sidecar", []string{"mcp"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" {
		t.Fatal("no backup path in result")
	}
	base := filepath.Base(res.Backup)
	if !strings.HasPrefix(base, "mcp.json.bak-") {
		t.Fatalf("backup name %s", base)
	}
	if filepath.Dir(res.Backup) != dir {
		t.Fatalf("backup dir %s", res.Backup)
	}
	raw, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("backup content:\n%s", raw)
	}
	info, err := os.Stat(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode %o", info.Mode().Perm())
	}
}

func TestInstallCreatesMissingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", ".workbuddy", "mcp.json")
	res, err := InstallWorkBuddy("/bin/opentone-sidecar", []string{"mcp", "--config", "/tmp/a b/config.toml"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusCreated {
		t.Fatalf("status %s", res.Status)
	}
	if res.Backup != "" {
		t.Fatalf("unexpected backup %s", res.Backup)
	}
	if n := len(backups(t, path)); n != 0 {
		t.Fatalf("backups %d", n)
	}
	got := readJSON(t, path)
	servers := got["mcpServers"].(map[string]any)
	entry, ok := servers["opentone"].(map[string]any)
	if !ok {
		t.Fatalf("opentone %#v", servers["opentone"])
	}
	if entry["command"] != "/bin/opentone-sidecar" {
		t.Fatalf("command %v", entry["command"])
	}
	args, _ := entry["args"].([]any)
	if len(args) != 3 || args[0] != "mcp" || args[1] != "--config" || args[2] != "/tmp/a b/config.toml" {
		t.Fatalf("args %#v", entry["args"])
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("dir mode %o", dirInfo.Mode().Perm())
	}
}

func TestUninstallKeepsOtherEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	original := `{"mcpServers":{"rhino":{"command":"rhino"},"opentone":{"command":"x","args":["mcp"]}},"theme":"dark"}` + "\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := UninstallWorkBuddy(path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusRemoved || res.Backup == "" {
		t.Fatalf("result %+v", res)
	}
	got := readJSON(t, path)
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["opentone"]; ok {
		t.Fatalf("opentone still present: %#v", servers)
	}
	if !reflect.DeepEqual(servers["rhino"], map[string]any{"command": "rhino"}) {
		t.Fatalf("rhino changed: %#v", servers["rhino"])
	}
	if got["theme"] != "dark" {
		t.Fatalf("theme %v", got["theme"])
	}
	raw, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("backup content:\n%s", raw)
	}
	again, err := UninstallWorkBuddy(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != StatusAbsent || again.Backup != "" {
		t.Fatalf("second uninstall %+v", again)
	}
	if n := len(backups(t, path)); n != 1 {
		t.Fatalf("backups %d", n)
	}
	missing, err := UninstallWorkBuddy(filepath.Join(dir, "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if missing.Status != StatusAbsent {
		t.Fatalf("missing %+v", missing)
	}
}

func TestInstallRejectsBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, body string }{
		{"bad-json", `{"mcpServers":`},
		{"array-top", `[]`},
		{"bad-servers", `{"mcpServers":[]}`},
	} {
		path := filepath.Join(dir, tc.name+".json")
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := InstallWorkBuddy("/bin/opentone-sidecar", []string{"mcp"}, path); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != tc.body {
			t.Fatalf("%s: file changed to %s", tc.name, raw)
		}
		if n := len(backups(t, path)); n != 0 {
			t.Fatalf("%s: backups %d", tc.name, n)
		}
	}
}

func TestSnippetAndPath(t *testing.T) {
	snippet := WorkBuddySnippet("/Users/a/My Apps/opentone-sidecar", []string{"mcp", "--config", "/tmp/a b/config.toml"})
	var parsed map[string]struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal([]byte("{"+snippet+"}"), &parsed); err != nil {
		t.Fatalf("snippet is not valid JSON: %s", snippet)
	}
	got := parsed["opentone"]
	if got.Command != "/Users/a/My Apps/opentone-sidecar" || !reflect.DeepEqual(got.Args, []string{"mcp", "--config", "/tmp/a b/config.toml"}) {
		t.Fatalf("snippet %+v", got)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path, err := WorkBuddyPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, ".workbuddy", "mcp.json") {
		t.Fatalf("path %s", path)
	}
}
