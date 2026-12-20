package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// registerTools builds the registry once. Order is the order tools/list and
// GET /api/tools show.
func (s *Server) registerTools() {
	reg := tools.NewRegistry()
	reg.MustRegister(s.readTools()...)
	reg.MustRegister(s.withSummaries(s.writeTools())...)
	reg.MustRegister(s.withSummaries(s.downloadTools())...)
	reg.MustRegister(s.appTools()...)
	reg.MustRegister(s.presentTools()...)
	reg.MustRegister(s.sessionTools()...)
	reg.MustRegister(s.pluginTools()...)
	reg.SetPolicy(func(c tools.Caller, t tools.Tool) tools.Decision {
		return tools.Decide(c, t, s.toolState())
	})
	// Memory only: after a restart the same key runs again (the caller asked for
	// a retry a long time ago). Both clocks go through now(), so a test can
	// move time. Purged on every keyed call and capped at tools.IdemMaxKeys.
	s.replays = tools.NewReplays(s.now)
	reg.SetReplays(s.replays)
	s.toolReg = reg
	setMCPUIDescriptions(reg)
	// Every tool says what it returns (B4); a tool registered without an
	// outputSchema fails TestOutputSchemasCoverEveryTool.
	s.outputs = s.outputSchemas()
}

// setMCPUIDescriptions gives tools/list its per-capability wording without touching the registry:
// the stored Description stays the non-UI one (the OpenTone window is where the tool really runs
// for the command line and for clients without the UI extension), and only a UI-capable session's
// tools/list rows get the UI version. Same fork as _meta.ui.resourceUri (mcp_apps.go:uiCatalogTools):
// these are the tools the card calls and present_songs draws it.
func setMCPUIDescriptions(reg *tools.Registry) {
	ui := map[string]string{"present_songs": presentSongsDescription(true)}
	for name := range uiCatalogTools {
		if name == "present_songs" {
			continue // handled above: it is not a registry tool the window runs
		}
		desc := uiDescription(reg, name)
		if uiCardListTools[name] {
			desc += uiCardListNote
		}
		ui[name] = desc
	}
	mcpUIDescriptions = ui
}

// uiDescription is a catalog tool's description for a card host. The window confirmations in
// download_songs / delete_playlist never happen in the card's own conversation (the card's put
// button calls create_playlist directly), so the sentence says where the user confirms instead.
// Every catalog tool is kept in sync with windowConfirmation by TestMCPUIDescriptionsStayInSync.
func uiDescription(reg *tools.Registry, name string) string {
	t, ok := reg.LookupFor(tools.SourceMCP, name)
	if !ok {
		return ""
	}
	return strings.ReplaceAll(t.Description, windowConfirmation, windowConfirmUI)
}

// mcpUIDescriptions holds the UI-capable wording by tool name, filled at registration.
var mcpUIDescriptions map[string]string

// toolDescriptionFor is the description tools/list shows this request: the UI version for a
// UI-capable session, the registry's own otherwise.
func toolDescriptionFor(name, stored string, ui bool) string {
	if ui {
		if d, ok := mcpUIDescriptions[name]; ok {
			return d
		}
	}
	return stored
}

// toolState snapshots the switches for the policy.
func (s *Server) toolState() tools.State {
	st := tools.State{AllowWrite: s.mcpAllowWrite(), AllowDownload: s.mcpAllowDownload()}
	if s.cfg != nil && !s.embedded {
		st.MCPOn = s.cfg.Get().MCP.On()
	}
	return st
}

type toolCallReply struct {
	OK     bool             `json:"ok"`
	Result any              `json:"result,omitempty"`
	Error  *tools.ToolError `json:"error,omitempty"`
}

type toolListReply struct {
	OK    bool             `json:"ok"`
	Tools []map[string]any `json:"tools"`
}

func writeToolErr(w http.ResponseWriter, status int, terr *tools.ToolError) {
	writeJSON(w, status, toolCallReply{Error: terr})
}

// toolSource checks ?source= / body source against Origin. A browser request
// (any Origin) may only act as app; mcp and cli are for local processes.
func toolSource(r *http.Request, raw string) (tools.Source, int, *tools.ToolError) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", http.StatusBadRequest, tools.New(tools.CodeInvalidArgs, "缺少调用来源 source", "来源只能是 app、mcp 或 cli")
	}
	src, ok := tools.ParseSource(raw)
	if !ok {
		return "", http.StatusBadRequest, tools.New(tools.CodeInvalidArgs, "未知的调用来源", "来源只能是 app、mcp 或 cli")
	}
	if r.Header.Get("Origin") != "" && src != tools.SourceApp {
		return "", http.StatusForbidden, tools.New(tools.CodeSourceDenied, "浏览器里只能以 app 身份调用工具", "")
	}
	// The external agent credential is never the app itself (D-31).
	if viaAgentCred(r) && src == tools.SourceApp {
		return "", http.StatusForbidden, tools.New(tools.CodeSourceDenied, "外部 agent 凭证不能以 app 身份调用工具", "来源只能是 mcp 或 cli")
	}
	return src, 0, nil
}

// GET /api/tools?source=app|mcp|cli lists the tools that source may see.
func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	src, status, terr := toolSource(r, r.URL.Query().Get("source"))
	if terr != nil {
		writeToolErr(w, status, terr)
		return
	}
	list := s.toolReg.Visible(tools.Caller{Source: src})
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, map[string]any{
			"name": t.Name, "description": t.Description, "schema": t.Schema, "risk": t.Risk,
		})
	}
	writeJSON(w, http.StatusOK, toolListReply{OK: true, Tools: out})
}

// POST /api/tools/call {name, arguments, source}. A tool that ran and failed is
// still 200 with ok:false; 400/403 mean the request itself was refused.
func (s *Server) handleToolCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Source    string         `json:"source"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		writeToolErr(w, http.StatusBadRequest, tools.New(tools.CodeInvalidArgs, "请求体不是有效的 JSON", "格式为 {name, arguments, source}"))
		return
	}
	src, status, terr := toolSource(r, body.Source)
	if terr != nil {
		writeToolErr(w, status, terr)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeToolErr(w, http.StatusBadRequest, tools.New(tools.CodeInvalidArgs, "缺少工具名 name", "先用 GET /api/tools 列出可用工具"))
		return
	}
	res, terr := s.toolReg.Invoke(r.Context(), tools.Caller{Source: src}, name, body.Arguments)
	if terr != nil {
		writeJSON(w, http.StatusOK, toolCallReply{Error: terr})
		return
	}
	// External callers (cli, scripts, the window's own calls) get what a model gets.
	res = tools.ForModel(res)
	if res == nil {
		res = map[string]any{}
	}
	writeJSON(w, http.StatusOK, toolCallReply{OK: true, Result: res})
}
