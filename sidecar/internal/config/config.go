package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	toml "github.com/pelletier/go-toml/v2"
)

type File struct {
	DownloadDir    string `toml:"downloadDir" json:"downloadDir"`
	DownloadFormat string `toml:"downloadFormat" json:"downloadFormat"` // mp3 | original
	Mp3Bitrate     int    `toml:"mp3Bitrate" json:"mp3Bitrate"`         // 320 | 192 | 128
	WriteLrc       *bool  `toml:"writeLrc" json:"writeLrc"`
	EmbedLyrics    *bool  `toml:"embedLyrics" json:"embedLyrics"`
	// Empty means "use each platform's defaultEnabled".
	Platforms []string `toml:"platforms,omitempty" json:"platforms"`
	// Priority, highest first; platforms missing here go last in registry order.
	PlatformOrder []string `toml:"platformOrder,omitempty" json:"platformOrder"`
	// AutoConfirm promotes a trial to a confirmed map after AutoConfirmHours.
	AutoConfirm      bool `toml:"autoConfirm" json:"autoConfirm"`
	AutoConfirmHours int  `toml:"autoConfirmHours" json:"autoConfirmHours"`
	// LocalFolders are the folders of the 本地音乐 library (absolute paths). Empty: no local source.
	LocalFolders []string `toml:"localFolders,omitempty" json:"localFolders"`
	// MCP is the local external-agent switch.
	// Enabled is the master switch. AllowWrite gates playlist and playback tools.
	// AllowDownload gates the download tools. Default off.
	MCP MCP `toml:"mcp" json:"mcp"`
}

// MCP is config.toml [mcp]. Nil pointers mean "use the default"
// (enabled false, allowWrite true, allowDownload false).
type MCP struct {
	Enabled       *bool `toml:"enabled" json:"enabled"`
	AllowWrite    *bool `toml:"allowWrite" json:"allowWrite"`
	AllowDownload *bool `toml:"allowDownload" json:"allowDownload"`
}

func (m MCP) On() bool { return m.Enabled != nil && *m.Enabled }

func (m MCP) Write() bool {
	if m.AllowWrite == nil {
		return true
	}
	return *m.AllowWrite
}

func (m MCP) Download() bool {
	return m.AllowDownload != nil && *m.AllowDownload
}

func cloneBool(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func boolPtr(v bool) *bool { return &v }

func (f File) WriteLrcEnabled() bool {
	if f.WriteLrc == nil {
		return true
	}
	return *f.WriteLrc
}

func (f File) EmbedLyricsEnabled() bool {
	if f.EmbedLyrics == nil {
		return true
	}
	return *f.EmbedLyrics
}

func (f File) Format() string {
	if f.DownloadFormat == "original" {
		return "original"
	}
	return "mp3"
}

func (f File) Bitrate() int {
	switch f.Mp3Bitrate {
	case 128, 192, 320:
		return f.Mp3Bitrate
	default:
		return 320
	}
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  File
}

// Optional app-private root (Android / embedded). When set, defaults live under it.
var rootDir string

// publicMusicDir is the system music directory (Android Environment.DIRECTORY_MUSIC),
// passed in by the shell. Empty on desktop. Go does not invent Android paths.
var publicMusicDir string

func SetRootDir(dir string) { rootDir = dir }
func RootDir() string       { return rootDir }

func SetPublicMusicDir(dir string) {
	publicMusicDir = strings.TrimRight(strings.TrimSpace(dir), `/\`)
}
func PublicMusicDir() string { return publicMusicDir }

// DownloadScratchDir holds in-progress .part files. Shared music folders reject that extension.
func DownloadScratchDir() string {
	if rootDir != "" {
		return filepath.Join(rootDir, "cache")
	}
	if d, err := os.UserCacheDir(); err == nil && d != "" {
		return filepath.Join(d, "opentone")
	}
	return os.TempDir()
}

// PrivateDownloadDir is the app-private library used when shared storage refuses a write.
func PrivateDownloadDir() string {
	if rootDir == "" {
		return ""
	}
	return filepath.Join(rootDir, "downloads")
}

func DefaultConfigPath() string {
	if rootDir != "" {
		return filepath.Join(rootDir, "config.toml")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "opentone", "config.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "opentone", "config.toml")
}

// DesktopDBPath is the sqlite file for a desktop launch that was not given --data:
// the same directory as config.toml.
func DesktopDBPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "opentone", "opentone.db")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "opentone", "opentone.db")
}

func DefaultDataDir() string {
	if rootDir != "" {
		return filepath.Join(rootDir, "data")
	}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "opentone")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "opentone")
}

// DefaultDownloadDir is ~/Music/OpenTone on desktop. On Android the shell passes
// PublicMusicDir and the library is <that>/OpenTone. With only RootDir set (no public
// dir), files stay in the app-private downloads folder.
// A library still living in ~/Music/MusicHub (the app's former name) keeps being used while
// the new directory is empty, so the rename never orphans downloads.
func DefaultDownloadDir() string {
	if publicMusicDir != "" {
		return filepath.Join(publicMusicDir, "OpenTone")
	}
	if rootDir != "" {
		return filepath.Join(rootDir, "downloads")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "OpenTone"
	}
	neu, old := filepath.Join(home, "Music", "OpenTone"), filepath.Join(home, "Music", "MusicHub")
	if !dirHasEntries(neu) && dirHasEntries(old) {
		return old
	}
	return neu
}

func dirHasEntries(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) > 0
}

// CleanFolders cleans, de-duplicates and drops empty entries, keeping the order.
func CleanFolders(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, f := range in {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		f = filepath.Clean(f)
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func normalize(f *File) {
	f.LocalFolders = CleanFolders(f.LocalFolders)
	if publicMusicDir != "" {
		legacy := ""
		if rootDir != "" {
			legacy = filepath.Join(rootDir, "downloads")
		}
		// The old mobile default was saved explicitly once the settings form was written.
		if f.DownloadDir == "" || (legacy != "" && f.DownloadDir == legacy) {
			f.DownloadDir = DefaultDownloadDir()
		}
		// No ffmpeg on the phone: downloads keep the source file.
		f.DownloadFormat = "original"
	} else if f.DownloadDir == "" {
		f.DownloadDir = DefaultDownloadDir()
	}
	if f.DownloadFormat != "original" {
		f.DownloadFormat = "mp3"
	}
	if f.Mp3Bitrate != 128 && f.Mp3Bitrate != 192 && f.Mp3Bitrate != 320 {
		f.Mp3Bitrate = 320
	}
	if f.WriteLrc == nil {
		t := true
		f.WriteLrc = &t
	}
	if f.EmbedLyrics == nil {
		t := true
		f.EmbedLyrics = &t
	}
	switch {
	case f.AutoConfirmHours < 1:
		f.AutoConfirmHours = 24
	case f.AutoConfirmHours > 720:
		f.AutoConfirmHours = 720
	}
	if f.MCP.Enabled == nil {
		f.MCP.Enabled = boolPtr(false)
	}
	if f.MCP.AllowWrite == nil {
		f.MCP.AllowWrite = boolPtr(true)
	}
	if f.MCP.AllowDownload == nil {
		f.MCP.AllowDownload = boolPtr(false)
	}
}

func Load(path string) (*Store, error) {
	s := &Store{path: path, cfg: File{}}
	normalize(&s.cfg)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var f File
	if err := toml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	normalize(&f)
	s.cfg = f
	return s, nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) Get() File {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	if s.cfg.WriteLrc != nil {
		v := *s.cfg.WriteLrc
		cp.WriteLrc = &v
	}
	if s.cfg.EmbedLyrics != nil {
		v := *s.cfg.EmbedLyrics
		cp.EmbedLyrics = &v
	}
	cp.Platforms = append([]string(nil), s.cfg.Platforms...)
	cp.PlatformOrder = append([]string(nil), s.cfg.PlatformOrder...)
	cp.LocalFolders = slices.Clone(s.cfg.LocalFolders) // keeps [] as [] (JSON)
	cp.MCP.Enabled = cloneBool(s.cfg.MCP.Enabled)
	cp.MCP.AllowWrite = cloneBool(s.cfg.MCP.AllowWrite)
	cp.MCP.AllowDownload = cloneBool(s.cfg.MCP.AllowDownload)
	return cp
}

func (s *Store) Put(f File) error {
	normalize(&f)
	data, err := toml.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = f
	s.mu.Unlock()
	return nil
}
