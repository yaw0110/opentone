// Package local is the built-in 本地音乐 source: folders the user picked are scanned into the
// local_tracks table and served as the provider "local".
package local

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// ID is the provider id of the local library (reserved for it: plugins may not take it).
const ID = "local"

// maxFiles bounds one scan; a folder with more audio files than this is only partly indexed.
const maxFiles = 50000

// by is what the scanner writes into created_by / updated_by / deleted_by.
const by = "system"

// TrackID is the stable id of the file at abs: songs in playlists refer to it.
func TrackID(abs string) string {
	sum := sha1.Sum([]byte(filepath.Clean(abs)))
	return hex.EncodeToString(sum[:8])
}

// Status is what /api/local reports.
type Status struct {
	Folders   []string `json:"folders"`
	Count     int      `json:"count"`
	Scanning  bool     `json:"scanning"`
	ScannedAt int64    `json:"scannedAt,omitempty"` // unix ms of the last finished scan
	Added     int      `json:"added"`
	Updated   int      `json:"updated"`
	Removed   int      `json:"removed"`
	Failed    int      `json:"failed,omitempty"`  // audio files whose tags could not be read
	Missing   []string `json:"missing,omitempty"` // folders that could not be read (their tracks are kept)
	Truncated bool     `json:"truncated,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// Library scans folders into the database. One scan runs at a time (runMu); a background scan
// asked for while one runs is remembered and run right after.
type Library struct {
	db     *store.DB
	onDone func(Status)
	runMu  sync.Mutex

	mu      sync.Mutex
	status  Status
	loop    bool // the background loop is running
	active  int  // synchronous scans in progress
	pending []string
	again   bool
}

// New returns the library over db. onDone (may be nil) is called after each scan.
func New(db *store.DB, onDone func(Status)) *Library {
	return &Library{db: db, onDone: onDone}
}

// Status returns the last scan's result with a fresh count and whether a scan is running.
func (l *Library) Status() Status {
	l.mu.Lock()
	st := l.status
	st.Folders = append([]string(nil), st.Folders...)
	st.Missing = append([]string(nil), st.Missing...)
	st.Scanning = l.loop || l.active > 0
	l.mu.Unlock()
	if n, err := l.db.CountLocalTracks(); err == nil {
		st.Count = n
	}
	return st
}

// ScanAsync scans folders in the background (or queues it behind the running background scan).
func (l *Library) ScanAsync(folders []string) {
	folders = append([]string(nil), folders...)
	l.mu.Lock()
	if l.loop {
		l.pending, l.again = folders, true
		l.mu.Unlock()
		return
	}
	l.loop = true
	l.mu.Unlock()
	go func() {
		for {
			l.run(context.Background(), folders)
			l.mu.Lock()
			if !l.again {
				l.loop = false
				l.mu.Unlock()
				return
			}
			folders, l.again = l.pending, false
			l.mu.Unlock()
		}
	}()
}

// Scan scans now and returns the result (waits for a running scan first).
func (l *Library) Scan(ctx context.Context, folders []string) Status {
	l.mu.Lock()
	l.active++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.active--
		l.mu.Unlock()
	}()
	return l.run(ctx, folders)
}

func (l *Library) run(ctx context.Context, folders []string) Status {
	l.runMu.Lock()
	defer l.runMu.Unlock()
	return l.scanOnce(ctx, folders)
}

// readMeta is ReadMeta that turns a panic in a tag parser (a malformed file) into an error.
func readMeta(path string) (m Meta, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("reading tags: %v", r)
		}
	}()
	return ReadMeta(path)
}

func (l *Library) scanOnce(ctx context.Context, folders []string) Status {
	st := Status{Folders: folders}
	existing := map[string]store.LocalTrack{}
	rows, err := l.db.LiveLocalTracks()
	if err != nil {
		st.Error = err.Error()
		return l.finish(st)
	}
	for _, t := range rows {
		existing[t.TrackID] = t
	}
	seen := map[string]bool{}
	// keep: directories that could not be read this time; the tracks under them stay.
	var keep, walked []string
	files := 0
	for _, root := range folders {
		real, err := filepath.EvalSymlinks(root) // a library folder may itself be a link
		if err == nil {
			real, err = filepath.Abs(real)
		}
		if err == nil {
			if info, e := os.Stat(real); e != nil || !info.IsDir() {
				err = fmt.Errorf("not a folder")
			} else if _, e := os.ReadDir(real); e != nil {
				err = e
			}
		}
		if err != nil {
			st.Missing = append(st.Missing, root)
			keep = append(keep, filepath.Clean(root), resolveExisting(root))
			continue
		}
		walked = append(walked, real)
		_ = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if d != nil && d.IsDir() {
					keep = append(keep, path) // an unreadable directory: what was under it stays
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if path != real && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") || !d.Type().IsRegular() || !IsAudioExt(extOf(name)) {
				return nil
			}
			if files >= maxFiles {
				st.Truncated = true
				return filepath.SkipAll
			}
			files++
			id := TrackID(path)
			if seen[id] {
				return nil
			}
			seen[id] = true // from here on the file exists: never treat it as gone
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			lrc := LyricsFile(path)
			old, had := existing[id]
			if had && old.Size == fi.Size() && old.Mtime == fi.ModTime().Unix() && old.Path == path {
				changed := false
				if old.LyricsFile != lrc {
					old.LyricsFile, changed = lrc, true
				}
				if !old.HasCover && folderCover(filepath.Dir(path)) != "" {
					old.HasCover, changed = true, true
				}
				if changed && l.db.SaveLocalTrack(old, by) == nil {
					st.Updated++
				}
				return nil
			}
			m, err := readMeta(path)
			if err != nil {
				st.Failed++
				return nil
			}
			t := store.LocalTrack{TrackID: id, Path: path, Size: fi.Size(), Mtime: fi.ModTime().Unix(), Title: m.Title,
				Artist: m.Artist, Album: m.Album, Duration: m.Duration, Ext: m.Format, HasCover: m.HasCover, LyricsFile: lrc}
			if l.db.SaveLocalTrack(t, by) == nil {
				if had {
					st.Updated++
				} else {
					st.Added++
				}
			}
			return nil
		})
	}
	if ctx.Err() != nil {
		st.Error = ctx.Err().Error()
		return l.finish(st)
	}
	// Gone: not seen, not under a folder that could not be read, and not left out by a cut-short scan.
	var gone []string
	for id, t := range existing {
		switch {
		case seen[id]:
		case under(t.Path, keep):
		case st.Truncated && under(t.Path, walked):
		default:
			gone = append(gone, id)
		}
	}
	if err := l.db.SoftDeleteLocalTracks(gone, by); err == nil {
		st.Removed = len(gone)
	} else {
		st.Error = err.Error()
	}
	return l.finish(st)
}

func (l *Library) finish(st Status) Status {
	st.ScannedAt = time.Now().UnixMilli()
	if n, err := l.db.CountLocalTracks(); err == nil {
		st.Count = n
	}
	l.mu.Lock()
	l.status = st
	cb := l.onDone
	l.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return st
}

// resolveExisting resolves the symlinks of the deepest part of p that still exists (a missing
// folder under /tmp is /private/tmp/... on macOS, which is how its tracks were stored).
func resolveExisting(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for dir := p; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if parent := filepath.Dir(dir); parent == dir {
			return p
		} else {
			rest = filepath.Join(filepath.Base(dir), rest)
		}
	}
}

func under(path string, roots []string) bool {
	for _, r := range roots {
		r = filepath.Clean(r)
		if path == r || strings.HasPrefix(path, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
