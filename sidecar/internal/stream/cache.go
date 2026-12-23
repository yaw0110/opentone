package stream

import (
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const maxCacheBytes int64 = 1 << 30 // 1 GiB

// Cache stores decrypted/streamed audio under data/stream-cache with LRU eviction.
type Cache struct {
	dir string
	max int64
	sf  singleflight.Group
	mu  sync.Mutex
}

func NewCache(dataDir string) (*Cache, error) {
	return NewCacheAt(filepath.Join(dataDir, "stream-cache"), maxCacheBytes)
}

// NewCacheAt is a cache in dir that drops its oldest files once it holds more than max bytes.
func NewCacheAt(dir string, max int64) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Cache{dir: dir, max: max}, nil
}

func (c *Cache) Dir() string { return c.dir }

func (c *Cache) Path(platform, id, ext string) string {
	if ext == "" {
		ext = "mp3"
	}
	return filepath.Join(c.dir, platform+"-"+sanitizeKey(id)+"."+ext)
}

func sanitizeKey(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '-', ch == '_':
			b = append(b, ch)
		default:
			b = append(b, '_')
		}
	}
	if len(b) == 0 {
		return "unknown"
	}
	return string(b)
}

// Ensure runs fn once per key; fn must write the final file at path.
func (c *Cache) Ensure(key, path string, fn func() error) (string, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		_ = os.Chtimes(path, time.Now(), time.Now())
		return path, nil
	}
	_, err, _ := c.sf.Do(key, func() (any, error) {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			return path, nil
		}
		if err := fn(); err != nil {
			_ = os.Remove(path)
			_ = os.Remove(path + ".part")
			return nil, err
		}
		c.mu.Lock()
		_ = c.evictLocked()
		c.mu.Unlock()
		return path, nil
	})
	if err != nil {
		return "", err
	}
	return path, nil
}

type fileInfo struct {
	path    string
	size    int64
	modTime time.Time
}

func (c *Cache) evictLocked() error {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return err
	}
	var files []fileInfo
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) >= 5 && name[len(name)-5:] == ".part" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: filepath.Join(c.dir, name), size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= c.max {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if total <= c.max {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
	return nil
}
