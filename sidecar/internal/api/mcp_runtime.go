package api

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

func (s *Server) runtimePath() string {
	return filepath.Join(filepath.Dir(s.cfg.Path()), "mcp-runtime.json")
}

// syncMCPFile writes mcp-runtime.json while the switch is on and this process is listening,
// and deletes it when the switch is off. Embedded mode never writes.
func (s *Server) syncMCPFile() {
	if s.embedded || s.cfg == nil {
		return
	}
	path := s.runtimePath()
	if !s.cfg.Get().MCP.On() {
		removeRuntimeIfOurs(path)
		// A copy of the old credential must not work after the next switch-on.
		s.rotateAgentToken()
		return
	}
	s.mu.Lock()
	url := s.publicURL
	tok := s.agentToken
	s.mu.Unlock()
	if url == "" {
		return
	}
	// Only the external agent credential goes into the file, never the app token (D-31).
	if err := writeRuntime(path, url, tok, os.Getpid()); err != nil {
		// The token stays in the file only. Don't log the payload.
		log.Printf("mcp runtime: %v", err)
	}
}

func (s *Server) removeOwnRuntime() {
	if s.cfg == nil {
		return
	}
	removeRuntimeIfOurs(s.runtimePath())
}

func writeRuntime(path, url, token string, pid int) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"url": url, "token": token, "pid": pid})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmp, err := os.CreateTemp(dir, ".mcp-runtime-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// removeRuntimeIfOurs deletes the file only when its pid is this process.
func removeRuntimeIfOurs(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var rt struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(data, &rt) != nil || rt.PID != os.Getpid() {
		return
	}
	_ = os.Remove(path)
}
