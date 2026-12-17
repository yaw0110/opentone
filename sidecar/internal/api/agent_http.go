package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/logsink"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// newAgent opens agent.toml next to config.toml and builds the runtime on the
// tool registry. A broken agent.toml is logged and treated as empty.
func (s *Server) newAgent() {
	cs, err := agent.LoadConfig(agent.ConfigPath(s.cfg.Path()))
	if err != nil {
		log.Printf("agent config: %v", err)
	}
	s.agent = agent.New(agent.Options{Registry: s.toolReg, DB: s.db, Config: cs})
}

func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent/config", s.auth(s.handleAgentConfigGet))
	mux.HandleFunc("PUT /api/agent/config", s.auth(s.handleAgentConfigPut))
	mux.HandleFunc("POST /api/agent/config/test", s.auth(s.handleAgentConfigTest))
	mux.HandleFunc("POST /api/agent/models", s.auth(s.handleAgentModels))
	mux.HandleFunc("POST /api/agent/services", s.auth(s.handleAgentServiceCreate))
	mux.HandleFunc("PUT /api/agent/services/{id}", s.auth(s.handleAgentServiceUpdate))
	mux.HandleFunc("DELETE /api/agent/services/{id}", s.auth(s.handleAgentServiceDelete))
	mux.HandleFunc("POST /api/agent/services/{id}/activate", s.auth(s.handleAgentServiceActivate))
	mux.HandleFunc("GET /api/agent/sessions", s.auth(s.handleAgentSessions))
	mux.HandleFunc("POST /api/agent/sessions", s.auth(s.handleAgentSessionCreate))
	mux.HandleFunc("GET /api/agent/sessions/{id}", s.auth(s.handleAgentSession))
	// PATCH is the natural verb; PUT does the same because the CORS preflight
	// only allows GET, POST, PUT and DELETE (and widening it changes a contract snapshot).
	mux.HandleFunc("PATCH /api/agent/sessions/{id}", s.auth(s.handleAgentSessionRename))
	mux.HandleFunc("PUT /api/agent/sessions/{id}", s.auth(s.handleAgentSessionRename))
	mux.HandleFunc("DELETE /api/agent/sessions/{id}", s.auth(s.handleAgentSessionDelete))
	mux.HandleFunc("GET /api/agent/sessions/{id}/export", s.auth(s.handleAgentSessionExport))
	mux.HandleFunc("POST /api/agent/sessions/{id}/export", s.auth(s.handleAgentSessionExportSave))
	mux.HandleFunc("POST /api/agent/sessions/{id}/messages", s.auth(s.handleAgentSend))
	mux.HandleFunc("DELETE /api/agent/sessions/{id}/pending", s.auth(s.handleAgentWithdraw))
	mux.HandleFunc("POST /api/agent/sessions/{id}/notes", s.auth(s.handleAgentNote))
	mux.HandleFunc("GET /api/agent/sessions/{id}/events", s.auth(s.handleAgentReplay))
	mux.HandleFunc("POST /api/agent/sessions/{id}/cancel", s.auth(s.handleAgentCancel))
	mux.HandleFunc("POST /api/agent/sessions/{id}/approvals/{callId}", s.auth(s.handleAgentApproval))
	mux.HandleFunc("POST /api/tools/songs", s.auth(s.handleToolSongs))
}

type agentErr struct {
	OK    bool            `json:"ok"`
	Error tools.ToolError `json:"error"`
}

func writeAgentErr(w http.ResponseWriter, status int, code, message, hint string) {
	writeJSON(w, status, agentErr{Error: tools.ToolError{Code: code, Message: message, Hint: hint}})
}

func readAgentBody(r *http.Request, v any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return false
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return true
	}
	return json.Unmarshal(raw, v) == nil
}

// F5: the key must not travel in clear text to another machine.
const (
	textNeedHTTPS = "请使用 https 地址"
	hintNeedHTTPS = "http 只用于本机模型（127.0.0.1、localhost、::1，例如 Ollama）"
)

func badBody(w http.ResponseWriter) {
	writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请求体不是有效的 JSON", "")
}

// agentFailure maps runtime errors to HTTP. Anything unknown is logged and 500.
func agentFailure(w http.ResponseWriter, err error) {
	var me *provider.Error
	var ne *agent.NoteError
	switch {
	case errors.As(err, &ne):
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, ne.Msg, "")
	case errors.Is(err, agent.ErrNoSession):
		writeAgentErr(w, http.StatusNotFound, tools.CodeNotFound, "没有这个对话", "")
	case errors.Is(err, agent.ErrBusy):
		writeAgentErr(w, http.StatusConflict, agent.CodeBusy, "这个对话还有一轮没结束", "等它结束，或先取消")
	case errors.Is(err, agent.ErrTooMany):
		writeAgentErr(w, http.StatusTooManyRequests, agent.CodeBusy, "同时进行的对话太多，请稍后", "等其它对话的回答结束，或先取消")
	case errors.Is(err, agent.ErrNoTurn):
		writeAgentErr(w, http.StatusNotFound, "no_turn", "这个对话现在没有进行中的回合", "")
	case errors.Is(err, agent.ErrNoPending):
		writeAgentErr(w, http.StatusNotFound, tools.CodeNotFound, "没有等待确认的这个操作", "可能已超时或已处理")
	case errors.Is(err, agent.ErrEmpty):
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "消息不能为空", "")
	case errors.As(err, &me):
		writeAgentErr(w, http.StatusBadRequest, me.Code, me.Message, me.Hint)
	default:
		log.Printf("agent: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "操作没有完成", "请稍后重试")
	}
}

// ---------- config ----------

// agentServiceView is a saved model service as the interface sees it: never the key.
type agentServiceView struct {
	ID            string `json:"id"`
	BaseURL       string `json:"baseURL"`
	Model         string `json:"model"`
	HasKey        bool   `json:"hasKey"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// agentConfigView: the top-level baseURL/model/hasKey/contextWindow are the active service.
type agentConfigView struct {
	BaseURL       string             `json:"baseURL"`
	Model         string             `json:"model"`
	Approval      string             `json:"approval"`
	HasKey        bool               `json:"hasKey"`
	ContextWindow int                `json:"contextWindow,omitempty"`
	Active        string             `json:"active"`
	Services      []agentServiceView `json:"services"`
}

func (s *Server) agentConfigView() agentConfigView {
	c := s.agent.Config().Get()
	list := make([]agentServiceView, 0, len(c.Services))
	for _, v := range c.Services {
		list = append(list, agentServiceView{ID: v.ID, BaseURL: v.BaseURL, Model: v.Model, HasKey: v.APIKey != "", ContextWindow: v.ContextWindow})
	}
	return agentConfigView{
		BaseURL: c.BaseURL, Model: c.Model, Approval: c.Approval, HasKey: c.APIKey != "",
		ContextWindow: c.ContextWindow, Active: c.Active, Services: list,
	}
}

func (s *Server) handleAgentConfigGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agentConfigView())
}

// agentConfigPatch: a missing field keeps the stored value; apiKey "" clears the key.
type agentConfigPatch struct {
	BaseURL       *string `json:"baseURL"`
	APIKey        *string `json:"apiKey"`
	Model         *string `json:"model"`
	Approval      *string `json:"approval"`
	ContextWindow *int    `json:"contextWindow"`
}

func (p agentConfigPatch) apply(c agent.Config) (agent.Config, bool) {
	if p.BaseURL != nil {
		c.BaseURL = *p.BaseURL
	}
	if p.APIKey != nil {
		c.APIKey = *p.APIKey
	}
	if p.Model != nil {
		c.Model = *p.Model
	}
	if p.Approval != nil {
		switch *p.Approval {
		case agent.ApprovalReadonly, agent.ApprovalAsk, agent.ApprovalAuto:
			c.Approval = *p.Approval
		default:
			return c, false
		}
	}
	if p.ContextWindow != nil {
		if *p.ContextWindow < 0 {
			c.ContextWindow = 0
		} else {
			c.ContextWindow = *p.ContextWindow
		}
	}
	return c, true
}

func (s *Server) handleAgentConfigPut(w http.ResponseWriter, r *http.Request) {
	var p agentConfigPatch
	if !readAgentBody(r, &p) {
		badBody(w)
		return
	}
	next, ok := p.apply(s.agent.Config().Get())
	if !ok {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "approval 只能是 readonly、ask 或 auto", "")
		return
	}
	if u := strings.TrimSpace(next.BaseURL); u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "接口地址要以 http:// 或 https:// 开头", "")
		return
	}
	if !agent.SecureBaseURL(next.BaseURL) {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, textNeedHTTPS, hintNeedHTTPS)
		return
	}
	if err := s.agent.Config().Put(next); err != nil {
		log.Printf("agent config save: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "保存模型设置失败", "请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, s.agentConfigView())
}

// POST /api/agent/config/test tests the stored settings, or the body's fields
// layered over them (so the form can be tested before saving). serviceId layers them over
// that saved service instead of the active one; new layers them over nothing, so a new
// service is never tested with another service's saved key. stageId + index tests one service
// of a staged import (the setup confirmation) with the key it brought: the key stays in the
// sidecar, the response only says whether the service answered.
func (s *Server) handleAgentConfigTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		agentConfigPatch
		ServiceID string `json:"serviceId"`
		New       bool   `json:"new"`
		StageID   string `json:"stageId"` // a staged import (POST /api/setup/inspect)
		Index     int    `json:"index"`   // ...and the service in it
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	p := body.agentConfigPatch
	base := s.agent.Config().Get()
	switch {
	case body.StageID != "":
		m, ok := s.stagedModel(body.StageID, body.Index)
		if !ok {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "这次导入的检查结果已过期或已经用过，请重新检查后再导入", "")
			return
		}
		base.BaseURL, base.APIKey, base.Model, base.ContextWindow = m.BaseURL, m.Key, m.Model, m.ContextWindow
	case body.New:
		base.BaseURL, base.APIKey, base.Model, base.ContextWindow = "", "", "", 0
	case body.ServiceID != "":
		if b, ok := base.Activate(body.ServiceID); ok {
			base = b
		} else {
			writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个服务", "")
			return
		}
	}
	cfg, _ := p.apply(base)
	if body.StageID != "" {
		// a staged service whose input had no model name is tested with the name typed in the
		// confirmation; with none there is nothing to ask for
		if p.Model != nil && strings.TrimSpace(*p.Model) != "" {
			cfg.Model = strings.TrimSpace(*p.Model)
		}
	}
	if !agent.SecureBaseURL(cfg.BaseURL) {
		writeJSON(w, http.StatusOK, agentErr{Error: tools.ToolError{Code: tools.CodeInvalidArgs, Message: textNeedHTTPS, Hint: hintNeedHTTPS}})
		return
	}
	if err := s.agent.Test(r.Context(), cfg); err != nil {
		var me *provider.Error
		if !errors.As(err, &me) {
			me = &provider.Error{Code: provider.CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络"}
		}
		writeJSON(w, http.StatusOK, agentErr{Error: tools.ToolError{Code: me.Code, Message: me.Message, Hint: me.Hint}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// stagedModel is one model service of a staged import (without using the import up).
func (s *Server) stagedModel(stageID string, index int) (setup.Model, bool) {
	st, ok := s.setupStages.Peek(stageID)
	if !ok || index < 0 || index >= len(st.Models) {
		return setup.Model{}, false
	}
	return st.Models[index], true
}

// agentModelsTimeout is how long POST /api/agent/models waits for the service's list (a var so a test
// can shorten it). The request itself is small; a slow service should not hold the confirmation.
var agentModelsTimeout = 10 * time.Second

// agentModelsMax bounds how many names are handed back: a picker, not a full catalogue.
const agentModelsMax = 500

// POST /api/agent/models: the model names one service lists (GET {baseURL}/models), for the two places
// that need a name they do not have — the import confirmation (a service that came without a model
// name) and the model form (R6). The key comes from a staged import, a saved service or the body, is
// used here and nowhere else, and never appears in the response or the log.
//
// Answers 200 with {"ok":true,"models":[…]}, or {"ok":false,"error":{code,message,hint}} when the
// service refused or did not answer with a readable list: the caller falls back to typing the name.
func (s *Server) handleAgentModels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL   string `json:"baseURL"`
		APIKey    string `json:"apiKey"`
		ServiceID string `json:"serviceId"`
		StageID   string `json:"stageId"` // a staged import (POST /api/setup/inspect)
		Index     int    `json:"index"`   // ...and the service in it
		Model     string `json:"model"`   // with stageId: the name picked for a service that came without one
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	base, key := strings.TrimSpace(body.BaseURL), strings.TrimSpace(body.APIKey)
	switch {
	case body.StageID != "":
		m, ok := s.stagedModel(body.StageID, body.Index)
		if !ok {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "这次导入的检查结果已过期或已经用过，请重新检查后再导入", "")
			return
		}
		prev := base
		base, key = m.BaseURL, m.Key
		if prev != "" {
			base = prev // an address typed in place of the staged one
		}
	case body.ServiceID != "":
		svc, ok := s.agent.Config().Get().Service(body.ServiceID)
		if !ok {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "没有这个服务", "")
			return
		}
		base, key = svc.BaseURL, svc.APIKey
		if body.BaseURL != "" {
			base = strings.TrimSpace(body.BaseURL)
		}
		if body.APIKey != "" {
			key = strings.TrimSpace(body.APIKey)
		}
	}
	if base == "" {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请先给出接口地址或已保存的服务", "取了模型名才知道这个服务有哪些模型：给 baseURL、serviceId 或一次导入的 stageId")
		return
	}
	if !agent.SecureBaseURL(base) {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, textNeedHTTPS, hintNeedHTTPS)
		return
	}
	names, err := listModelNames(r.Context(), base, key)
	if err != nil {
		var me *provider.Error
		if !errors.As(err, &me) {
			me = &provider.Error{Code: provider.CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络"}
		}
		writeJSON(w, http.StatusOK, agentErr{Error: tools.ToolError{Code: me.Code, Message: me.Message, Hint: me.Hint}})
		return
	}
	out := map[string]any{"ok": true, "models": names}
	// the import confirmation needs one more thing once a name is picked there: whether the service it
	// would save updates one already saved (the copy brought no name, so the inspect could not tell)
	if body.StageID != "" && strings.TrimSpace(body.Model) != "" {
		if dup, ok := s.ModelDuplicate(body.StageID, body.Index, body.Model); ok && dup != "" {
			out["duplicateOf"] = dup
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// modelListClient asks a model service for its list: no redirects, the caller's context sets the time.
var modelListClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// listModelNames asks {baseURL}/models for the names the service lists. Shapes seen in the wild (all
// OpenAI-compatible): {"data":[{"id":…}]}, {"models":[{"name":…}|{"id":…}|"…"]}, or a bare array.
func listModelNames(ctx context.Context, base, key string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, agentModelsTimeout)
	defer cancel()
	target := strings.TrimRight(base, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "接口地址无效", Hint: "请填写完整地址，例如 https://api.deepseek.com"}
	}
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	// the same address the assistant itself sends this key to (checkService: https anywhere, http only to
	// this machine — local Ollama / LM Studio), so the plugins' outgoing rules (never this machine) do not
	// apply. A redirect is not followed: the key goes nowhere but the address the user gave.
	resp, err := modelListClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			log.Printf("agent models: list timed out")
			return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "模型服务没有回应", Hint: "请稍后重试，或直接填模型名"}
		}
		// the error string holds the address, which may carry a key in its query
		log.Printf("agent models: list: %s", logsink.Redact(strings.ReplaceAll(err.Error(), target, serviceName(base))))
		return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络"}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		log.Printf("agent models: list: status %d: %s", resp.StatusCode, logsink.Redact(oneLineForLog(raw)))
		return nil, provider.ErrFor(resp.StatusCode, string(raw))
	}
	names := modelNamesFrom(raw)
	if len(names) == 0 {
		log.Printf("agent models: list: no names in %d bytes", len(raw))
		return nil, &provider.Error{Code: provider.CodeBadResponse, Message: "这个服务没有列出模型", Hint: "请直接填模型名"}
	}
	return names, nil
}

// modelNamesFrom reads the names out of a /models answer (unique, in the service's order, at most
// agentModelsMax).
func modelNamesFrom(raw []byte) []string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	var items []any
	switch t := v.(type) {
	case []any:
		items = t
	case map[string]any:
		for _, k := range []string{"data", "models"} {
			if list, ok := t[k].([]any); ok {
				items = list
				break
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		var name string
		switch e := it.(type) {
		case string:
			name = e
		case map[string]any:
			for _, k := range []string{"id", "name", "model"} {
				if s, ok := e[k].(string); ok && s != "" {
					name = s
					break
				}
			}
		}
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) == agentModelsMax {
			break
		}
	}
	return out
}

// serviceName is an address with nothing but the scheme, host and path (the log never needs more).
func serviceName(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return "?"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// oneLineForLog keeps an upstream body to one bounded line (it is never sent to the client).
func oneLineForLog(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// ---------- saved services ----------

// agentServiceBody: a missing field keeps the stored value. apiKey "" (or missing) keeps the
// saved key; clearKey removes it. activate defaults to true: saving a service puts it in use.
type agentServiceBody struct {
	BaseURL       *string `json:"baseURL"`
	Model         *string `json:"model"`
	APIKey        *string `json:"apiKey"`
	ClearKey      bool    `json:"clearKey"`
	ContextWindow *int    `json:"contextWindow"`
	Activate      *bool   `json:"activate"`
}

func (b agentServiceBody) apply(v agent.Service) agent.Service {
	if b.BaseURL != nil {
		v.BaseURL = strings.TrimSpace(*b.BaseURL)
	}
	if b.Model != nil {
		v.Model = strings.TrimSpace(*b.Model)
	}
	if b.ClearKey {
		v.APIKey = ""
	} else if b.APIKey != nil && strings.TrimSpace(*b.APIKey) != "" {
		v.APIKey = strings.TrimSpace(*b.APIKey)
	}
	if b.ContextWindow != nil {
		v.ContextWindow = max(*b.ContextWindow, 0)
	}
	return v
}

// checkService says what is wrong with a service, or "" when it can be saved.
func checkService(v agent.Service) (string, string) {
	switch {
	case v.BaseURL == "" || v.Model == "":
		return "请填写接口地址和模型名", ""
	case !strings.HasPrefix(v.BaseURL, "http://") && !strings.HasPrefix(v.BaseURL, "https://"):
		return "接口地址要以 http:// 或 https:// 开头", ""
	case !agent.SecureBaseURL(v.BaseURL):
		return textNeedHTTPS, hintNeedHTTPS
	}
	return "", ""
}

func (s *Server) saveService(w http.ResponseWriter, r *http.Request, id string) {
	var b agentServiceBody
	if !readAgentBody(r, &b) {
		badBody(w)
		return
	}
	cfg := s.agent.Config().Get()
	v := agent.Service{ID: id}
	if id != "" {
		old, ok := cfg.Service(id)
		if !ok {
			writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个服务", "")
			return
		}
		v = old
	}
	v = b.apply(v)
	if msg, hint := checkService(v); msg != "" {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, msg, hint)
		return
	}
	next, sid := cfg.SaveService(v, b.Activate == nil || *b.Activate)
	if err := s.agent.Config().Put(next); err != nil {
		log.Printf("agent config save: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "保存模型设置失败", "请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		agentConfigView
		ID string `json:"id"`
	}{s.agentConfigView(), sid})
}

// POST /api/agent/services adds a service (the key may be empty: a local model).
func (s *Server) handleAgentServiceCreate(w http.ResponseWriter, r *http.Request) {
	s.saveService(w, r, "")
}

// PUT /api/agent/services/{id} edits a saved service.
func (s *Server) handleAgentServiceUpdate(w http.ResponseWriter, r *http.Request) {
	s.saveService(w, r, r.PathValue("id"))
}

// DELETE /api/agent/services/{id}; deleting the active one puts the first remaining in use.
func (s *Server) handleAgentServiceDelete(w http.ResponseWriter, r *http.Request) {
	next, ok := s.agent.Config().Get().DeleteService(r.PathValue("id"))
	if !ok {
		writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个服务", "")
		return
	}
	if err := s.agent.Config().Put(next); err != nil {
		log.Printf("agent config save: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "保存模型设置失败", "请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, s.agentConfigView())
}

// POST /api/agent/services/{id}/activate puts a saved service in use.
func (s *Server) handleAgentServiceActivate(w http.ResponseWriter, r *http.Request) {
	next, ok := s.agent.Config().Get().Activate(r.PathValue("id"))
	if !ok {
		writeAgentErr(w, http.StatusNotFound, tools.CodeInvalidArgs, "没有这个服务", "")
		return
	}
	if err := s.agent.Config().Put(next); err != nil {
		log.Printf("agent config save: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "保存模型设置失败", "请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, s.agentConfigView())
}

// ---------- sessions ----------

type sessionItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	Running   bool   `json:"running"`
}

func (s *Server) handleAgentSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.agent.Sessions()
	if err != nil {
		agentFailure(w, err)
		return
	}
	out := make([]sessionItem, 0, len(list))
	for _, a := range list {
		out = append(out, sessionItem{ID: a.ID, Title: a.Title, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, Running: s.agent.Turn(a.ID) != nil})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *Server) handleAgentSessionCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	sess, err := s.agent.CreateSession(body.Title)
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionItem{ID: sess.ID, Title: sess.Title, CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt})
}

func (s *Server) handleAgentSession(w http.ResponseWriter, r *http.Request) {
	v, err := s.agent.Session(r.PathValue("id"))
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAgentSessionExport(w http.ResponseWriter, r *http.Request) {
	v, err := s.agent.Export(r.PathValue("id"))
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /api/agent/sessions/{id}/export {path}: the desktop app asks the system for a file name
// (save dialog) and has the sidecar write the export there, because the webview cannot write files
// (no fs plugin). Only an absolute path to a new or existing .json file in an existing folder.
func (s *Server) handleAgentSessionExportSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	path := filepath.Clean(strings.TrimSpace(body.Path))
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "导出文件必须是绝对路径下的 .json 文件", "")
		return
	}
	if st, err := os.Stat(filepath.Dir(path)); err != nil || !st.IsDir() {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "保存位置的文件夹不存在", "")
		return
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "这个位置是文件夹", "")
		return
	}
	v, err := s.agent.Export(r.PathValue("id"))
	if err != nil {
		agentFailure(w, err)
		return
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		agentFailure(w, err)
		return
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		log.Printf("agent: export session: %v", err)
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "没能写入文件", "请换一个保存位置")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": path, "bytes": len(raw) + 1})
}

func (s *Server) handleAgentSessionRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title *string `json:"title"`
	}
	if !readAgentBody(r, &body) || body.Title == nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请提供标题 title", "")
		return
	}
	id := r.PathValue("id")
	if err := s.agent.Rename(id, *body.Title); err != nil {
		agentFailure(w, err)
		return
	}
	v, err := s.agent.Session(id)
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionItem{ID: v.ID, Title: v.Title, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Running: v.Running})
}

func (s *Server) handleAgentSessionDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.Delete(r.PathValue("id")); err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- turns ----------

func (s *Server) handleAgentSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	t, queued, err := s.agent.Submit(r.PathValue("id"), body.Text)
	if err != nil {
		agentFailure(w, err)
		return
	}
	if t == nil {
		// The session's turn is running: the text waits for its next step (H1c). text is
		// everything waiting, earlier lines included.
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "queued": true, "text": queued})
		return
	}
	streamTurn(w, r, t)
}

// DELETE …/pending takes back the input queued during a turn. text is what was withdrawn: empty
// when the model already has it. 404 no_turn when no turn runs (nothing can be queued then).
func (s *Server) handleAgentWithdraw(w http.ResponseWriter, r *http.Request) {
	text, err := s.agent.Withdraw(r.PathValue("id"))
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "text": text})
}

// POST …/notes records something the user did in the interface (a click on a song card, an undo)
// as a hidden user message the model reads with the history (H1d). It never starts a turn and works
// while one runs. Not a tool call, so nothing here asks for approval.
func (s *Server) handleAgentNote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string          `json:"kind"`
		Text string          `json:"text"`
		Ref  string          `json:"ref"`
		Data json.RawMessage `json:"data"`
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	n, err := s.agent.Note(r.PathValue("id"), agent.NoteInput{Kind: body.Kind, Text: body.Text, Ref: body.Ref, Data: body.Data})
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": n})
}

// GET …/events replays the running turn from its first event and follows it.
func (s *Server) handleAgentReplay(w http.ResponseWriter, r *http.Request) {
	t := s.agent.Turn(r.PathValue("id"))
	if t == nil {
		agentFailure(w, agent.ErrNoTurn)
		return
	}
	streamTurn(w, r, t)
}

// streamTurn writes events as ndjson until the turn ends or the client leaves.
// Leaving does not cancel the turn.
func streamTurn(w http.ResponseWriter, r *http.Request, t *agent.Turn) {
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	i := 0
	for {
		evs, finished, wake := t.Since(i)
		for _, ev := range evs {
			if err := enc.Encode(ev); err != nil {
				return
			}
		}
		i += len(evs)
		if flusher != nil && len(evs) > 0 {
			flusher.Flush()
		}
		if finished {
			return
		}
		select {
		case <-wake:
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) handleAgentCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.agent.Cancel(r.PathValue("id")); err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAgentApproval(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Allow *bool `json:"allow"`
	}
	if !readAgentBody(r, &body) || body.Allow == nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请提供 allow：true 或 false", "")
		return
	}
	if err := s.agent.Approve(r.PathValue("id"), r.PathValue("callId"), *body.Allow); err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- songs for the interface ----------

// POST /api/tools/songs {song_refs} → {ok, songs}: full song objects in order,
// null for a ref that is unknown or expired. Lets tool cards play and add songs.
func (s *Server) handleToolSongs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Refs []string `json:"song_refs"`
	}
	if !readAgentBody(r, &body) {
		badBody(w)
		return
	}
	if len(body.Refs) > 500 {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeTooMany, "一次最多 500 个 song_ref", "")
		return
	}
	out := make([]any, len(body.Refs))
	for i, ref := range body.Refs {
		if s.songRefs == nil {
			continue
		}
		if song, ok := s.songRefs.Get(strings.TrimSpace(ref)); ok {
			out[i] = song
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "songs": out})
}
