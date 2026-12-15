package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	toml "github.com/pelletier/go-toml/v2"
)

func TestDefaultConfigPathUsesUserConfigDir(t *testing.T) {
	SetRootDir("")
	path := DefaultConfigPath()
	if !strings.Contains(path, "opentone") || !strings.HasSuffix(path, "config.toml") {
		t.Fatalf("unexpected path %q", path)
	}
	if runtime.GOOS == "windows" {
		if strings.Contains(path, `\.config\opentone`) {
			t.Fatalf("windows should prefer UserConfigDir, got %q", path)
		}
	}
}

func TestRootDirOverridesDefaults(t *testing.T) {
	dir := t.TempDir()
	SetRootDir(dir)
	SetPublicMusicDir("")
	t.Cleanup(func() {
		SetRootDir("")
		SetPublicMusicDir("")
	})
	if DefaultConfigPath() != filepath.Join(dir, "config.toml") {
		t.Fatalf("config %q", DefaultConfigPath())
	}
	if DefaultDataDir() != filepath.Join(dir, "data") {
		t.Fatalf("data %q", DefaultDataDir())
	}
	if DefaultDownloadDir() != filepath.Join(dir, "downloads") {
		t.Fatalf("download %q", DefaultDownloadDir())
	}
}

func TestLoadMissingUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.toml")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := s.Get()
	if f.DownloadDir == "" {
		t.Fatal("empty downloadDir")
	}
	if f.MCP.On() || f.MCP.AllowWrite == nil || !*f.MCP.AllowWrite || f.MCP.AllowDownload == nil || *f.MCP.AllowDownload {
		t.Fatalf("mcp defaults: %+v", f.MCP)
	}
}

func TestPutPersists0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := s.Get()
	f.DownloadDir = "/tmp/music"
	f.Platforms = []string{"qq", "netease"}
	f.PlatformOrder = []string{"qq"}
	if err := s.Put(f); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("perms %v", info.Mode())
	}
	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Get()
	if got.DownloadDir != "/tmp/music" || strings.Join(got.Platforms, ",") != "qq,netease" ||
		strings.Join(got.PlatformOrder, ",") != "qq" {
		t.Fatalf("%+v", got)
	}
}

func TestDefaultDownloadDirKeepsMusicHub(t *testing.T) {
	SetPublicMusicDir("")
	SetRootDir("")
	t.Cleanup(func() { SetPublicMusicDir("") })
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := filepath.Join(home, "Music", "MusicHub")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "a.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultDownloadDir(); got != old {
		t.Fatalf("got %s want %s", got, old)
	}
	neu := filepath.Join(home, "Music", "OpenTone")
	_ = os.MkdirAll(neu, 0o755)
	_ = os.WriteFile(filepath.Join(neu, "b.mp3"), []byte("x"), 0o644)
	if got := DefaultDownloadDir(); got != neu {
		t.Fatalf("got %s want %s", got, neu)
	}
}

func TestPublicMusicDirBecomesDefault(t *testing.T) {
	root := t.TempDir()
	music := filepath.Join(t.TempDir(), "Music")
	SetRootDir(root)
	SetPublicMusicDir(music)
	t.Cleanup(func() {
		SetRootDir("")
		SetPublicMusicDir("")
	})
	want := filepath.Join(music, "OpenTone")
	if got := DefaultDownloadDir(); got != want {
		t.Fatalf("default %q want %q", got, want)
	}

	path := filepath.Join(root, "config.toml")
	write := func(dir, format string) {
		t.Helper()
		raw, err := toml.Marshal(File{DownloadDir: dir, DownloadFormat: format})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "downloads"), "mp3")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.DownloadDir != want || got.DownloadFormat != "original" {
		t.Fatalf("legacy upgrade %+v", got)
	}

	write("/sdcard/Keep", "mp3")
	s, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.DownloadDir != "/sdcard/Keep" || got.DownloadFormat != "original" {
		t.Fatalf("custom dir %+v", got)
	}
}

// Get hands out copies: decoding a request into the copy (json reuses the slice's backing array)
// must not change the running config (P4 review: a rejected PUT corrupted localFolders).
func TestGetCopiesLocalFolders(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	f := st.Get()
	f.LocalFolders = []string{"/a", "/b"}
	if err := st.Put(f); err != nil {
		t.Fatal(err)
	}
	cp := st.Get()
	cp.LocalFolders[0] = "/changed"
	if got := st.Get().LocalFolders; got[0] != "/a" {
		t.Fatalf("running config changed through a copy: %v", got)
	}
}
