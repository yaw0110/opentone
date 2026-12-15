package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/yaw0110/opentone/sidecar/internal/clientsetup"
)

// handleMCPInstall merges the opentone entry into a client's MCP config
// (currently WorkBuddy only). It is app-only; the external agent credential is
// refused by auth (D-31). The same implementation backs `mcp --install workbuddy`.
func (s *Server) handleMCPInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Client string `json:"client"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "请求不是合法的 JSON", http.StatusBadRequest)
		return
	}
	if body.Client == "" {
		http.Error(w, "缺少 client", http.StatusBadRequest)
		return
	}
	if body.Client != clientsetup.WorkBuddy {
		http.Error(w, "不支持的客户端："+body.Client, http.StatusBadRequest)
		return
	}
	path, err := clientsetup.WorkBuddyPath()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	res, err := clientsetup.InstallWorkBuddy(mcpCommand(), s.mcpArgs(), path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
