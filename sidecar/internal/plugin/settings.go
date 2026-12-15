package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SettingsFile holds what users typed into plugin settings (PLUGIN-SPEC §5.1): one JSON file
// next to config.toml, 0600, never in the database, the logs or a session export.
type SettingsFile struct {
	path string
	mu   sync.Mutex
	data map[string]map[string]string
}

// OpenSettings reads path; a missing or unreadable file starts empty (unreadable is reported).
func OpenSettings(path string) (*SettingsFile, error) {
	s := &SettingsFile{path: path, data: map[string]map[string]string{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		// Keep the unreadable file for the user instead of overwriting it on the next save.
		s.data = map[string]map[string]string{}
		_ = os.Rename(path, path+".corrupt-"+time.Now().Format("20060102-150405"))
		return s, err
	}
	return s, nil
}

// Get returns the stored value of id.key.
func (s *SettingsFile) Get(id, key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[id][key]
	return v, ok
}

// Values is a copy of id's values.
func (s *SettingsFile) Values(id string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.data[id] {
		out[k] = v
	}
	return out
}

// Replace sets id's values (empty map = forget the plugin) and writes the file atomically.
func (s *SettingsFile) Replace(id string, values map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]map[string]string, len(s.data)+1)
	for k, v := range s.data {
		next[k] = v
	}
	if len(values) == 0 {
		delete(next, id)
	} else {
		cp := make(map[string]string, len(values))
		for k, v := range values {
			cp[k] = v
		}
		next[id] = cp
	}
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.data = next
	return nil
}
