package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/yaw0110/opentone/sidecar/internal/clientsetup"
)

// unsupportedClientText lists the clients this build can write.
const unsupportedClientText = "目前只支持 claude-desktop、cursor、workbuddy"

// handleMCPInstall merges the opentone entry into a client's MCP config
// (Claude Desktop, Cursor, WorkBuddy). It is app-only; the external agent
// credential is refused by auth (D-31). The same implementation backs
// `mcp --install <client>`.
//
// With "openMaster": true the external agent master switch ([mcp].enabled) is
// turned on in the same call, and only then: the settings page's one-click
// confirm says so before it happens. Download permission is never touched.
func (s *Server) handleMCPInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Client     string `json:"client"`
		OpenMaster bool   `json:"openMaster"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "请求不是合法的 JSON", http.StatusBadRequest)
		return
	}
	if body.Client == "" {
		http.Error(w, "缺少 client", http.StatusBadRequest)
		return
	}
	target, ok := clientsetup.Lookup(body.Client)
	if !ok {
		http.Error(w, "不支持的客户端："+body.Client+"（"+unsupportedClientText+"）", http.StatusBadRequest)
		return
	}
	path, err := target.Path()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	res, err := target.Install(mcpCommand(), s.mcpArgs(), path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := map[string]any{
		"client": res.Client, "path": res.Path, "status": res.Status,
	}
	if res.Disabled {
		out["disabled"] = true
	}
	if res.Backup != "" {
		out["backup"] = res.Backup
	}
	if body.OpenMaster {
		enabled, err := s.enableMCPMaster()
		if err != nil {
			// The entry is in the client's file, the master switch is not on. Say both,
			// so the user does not wonder why the client sees no tools.
			log.Printf("mcp install %s: open master switch: %v (written, master switch still off)", res.Client, err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "master_switch_failed",
				"message": "已写入 " + res.Path + "，但外部 agent 总开关没能打开（config.toml 写入失败）；连接在这台机器上仍然连不通，请在设置里再打开一次总开关。",
				"client":  res.Client,
				"path":    res.Path,
				"status":  res.Status,
				"backup":  res.Backup,
			})
			return
		}
		out["mcpEnabled"] = enabled
	}
	writeJSON(w, http.StatusOK, out)
}

// handleMCPClients reports, for every client this build can write, whether it
// looks installed (its config directory exists) and whether its config already
// has an opentone entry. Read-only; app-only like the install.
func (s *Server) handleMCPClients(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	enabled := false
	if s.cfg != nil {
		enabled = s.cfg.Get().MCP.On()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"clients": clientsetup.States(),
		"enabled": enabled,
	})
}

// enableMCPMaster turns [mcp].enabled on and returns the saved value. It uses the
// same read-modify-write as PUT /api/config (and writes mcp-runtime.json like it).
// A failed write is returned, not swallowed: the caller tells the user the file was
// written but the switch is still off. Download permission is never touched.
func (s *Server) enableMCPMaster() (bool, error) {
	if s.cfg == nil {
		return false, errors.New("没有配置")
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	f := s.cfg.Get()
	on := true
	f.MCP.Enabled = &on
	if err := s.cfg.Put(f); err != nil {
		return false, err
	}
	s.syncMCPFile()
	return s.cfg.Get().MCP.On(), nil
}
