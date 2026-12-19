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

// bulkInstallResult is one client of POST /api/mcp/install-all: either the write result or why it
// failed. A failure never stops the others.
type bulkInstallResult struct {
	Client   string `json:"client"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Status   string `json:"status,omitempty"`
	Backup   string `json:"backup,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Error    string `json:"error,omitempty"`
}

// handleMCPInstallAll writes the opentone entry into every installed writable client at once (the
// first-start guide asks once and then calls this). Each client is independent; the master switch
// opens only when at least one write succeeded. The answer is always 200 with per-client results:
// the caller must show both the successes and the failures, not replace them with one error.
func (s *Server) handleMCPInstallAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		OpenMaster bool `json:"openMaster"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "请求不是合法的 JSON", http.StatusBadRequest)
		return
	}
	results := []bulkInstallResult{}
	wrote := false
	for _, st := range clientsetup.States() {
		if !st.Installed {
			continue
		}
		out := bulkInstallResult{Client: st.ID, Name: st.Name, Path: st.Path}
		target, ok := clientsetup.Lookup(st.ID)
		if !ok || st.Path == "" {
			out.Error = "找不到这个客户端的配置文件"
			results = append(results, out)
			continue
		}
		res, err := target.Install(mcpCommand(), s.mcpArgs(), st.Path)
		if err != nil {
			out.Error = err.Error()
			results = append(results, out)
			continue
		}
		wrote = true
		out.Status, out.Backup, out.Disabled = res.Status, res.Backup, res.Disabled
		results = append(results, out)
	}
	out := map[string]any{"results": results}
	if body.OpenMaster && wrote {
		enabled, err := s.enableMCPMaster()
		if err != nil {
			log.Printf("mcp install-all: open master switch: %v (clients written, master switch still off)", err)
			out["masterError"] = "客户端已接入，但外部 agent 总开关没能打开（config.toml 写入失败），请在设置里再打开一次。"
		} else {
			out["mcpEnabled"] = enabled
		}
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
