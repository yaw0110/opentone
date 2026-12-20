package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/clientsetup"
	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
	"github.com/yaw0110/opentone/sidecar/internal/version"
)

type mcpClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	At      string `json:"at"`
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32000, "message": "origin not allowed"},
		})
		return
	}
	// The bridge carries the external agent credential. The app token is a
	// superset and is accepted too; either way the caller is source mcp.
	if !s.isAgentToken(r) && !s.isMainToken(r.Header.Get("X-Token")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.mcpUsable() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mcp_disabled"})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeRPC(w, rpcErrRaw(nil, -32700, "parse error"))
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeRPC(w, rpcErrRaw(nil, -32600, "invalid request"))
		return
	}
	if trimmed[0] == '[' {
		writeRPC(w, rpcErrRaw(nil, -32600, "batch requests are not supported"))
		return
	}
	var head map[string]json.RawMessage
	if json.Unmarshal(trimmed, &head) != nil {
		writeRPC(w, rpcErrRaw(nil, -32700, "parse error"))
		return
	}
	if raw, ok := head["jsonrpc"]; ok {
		var v string
		if json.Unmarshal(raw, &v) != nil || v != "2.0" {
			id, _ := head["id"]
			writeRPC(w, rpcErrRaw(id, -32600, "invalid request"))
			return
		}
	} else {
		id, _ := head["id"]
		writeRPC(w, rpcErrRaw(id, -32600, "invalid request"))
		return
	}
	id, hasID := head["id"]
	var method string
	if raw, ok := head["method"]; ok {
		_ = json.Unmarshal(raw, &method)
	}
	if !hasID {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if method == "" {
		writeRPC(w, rpcErrRaw(id, -32600, "invalid request"))
		return
	}
	// The UI capability is per session and arrives with every request as a header from the
	// stdio bridge; no header means no UI (the window card).
	ctx := r.Context()
	if mcpUIRequest(r) {
		ctx = withUIRequest(ctx)
	}
	writeRPC(w, s.dispatchMCP(ctx, method, head["params"], id))
}

func (s *Server) dispatchMCP(ctx context.Context, method string, params, id json.RawMessage) []byte {
	switch method {
	case "initialize":
		return s.mcpInitialize(ctx, params, id)
	case "ping":
		b, _ := rpcResult(id, map[string]any{})
		return b
	case "tools/list":
		b, _ := rpcResult(id, map[string]any{"tools": s.mcpToolList(uiClientFrom(ctx))})
		return b
	case "tools/call":
		return s.mcpCall(ctx, params, id)
	case "resources/list":
		b, _ := rpcResult(id, map[string]any{"resources": uiResourceList()})
		return b
	case "resources/templates/list":
		b, _ := rpcResult(id, map[string]any{"resourceTemplates": []any{}})
		return b
	case "resources/read":
		return s.mcpResourceRead(params, id)
	default:
		return rpcErrRaw(id, -32601, "method not found")
	}
}

func (s *Server) mcpInitialize(ctx context.Context, params, id json.RawMessage) []byte {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	_ = json.Unmarshal(params, &p)
	s.rememberClient(p.ClientInfo.Name, p.ClientInfo.Version)
	// The MCP Apps UI capability is not recorded here: the stdio bridge parses this initialize
	// and marks the session's later requests with UIHeader, so the branch follows that request's
	// header (see withUIRequest) instead of server-wide state that another client could overwrite.
	b, _ := rpcResult(id, version.InitializeResult(p.ProtocolVersion, uiClientFrom(ctx)))
	return b
}

func (s *Server) mcpCall(ctx context.Context, params, id json.RawMessage) []byte {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return rpcErrRaw(id, -32602, "invalid params")
	}
	if p.Name == "" {
		return rpcErrRaw(id, -32602, "missing tool name")
	}
	// A missing tool stays a protocol error (-32602) with its name in the text;
	// error.data also carries the code (mcp_errors.go) so it need not be parsed.
	if _, ok := s.toolReg.LookupFor(tools.SourceMCP, p.Name); !ok {
		return rpcToolError(id, -32602, "unknown tool: "+p.Name, tools.New(tools.CodeUnknownTool, "没有这个工具："+p.Name, "").WithFix(&tools.Fix{Action: tools.FixList}))
	}
	result, terr := s.toolReg.Invoke(ctx, tools.Caller{Source: tools.SourceMCP}, p.Name, p.Arguments)
	if terr != nil {
		return mcpToolError(id, terr)
	}
	var payload map[string]any
	if card, ok := result.(uiCard); ok {
		payload = toolCardSuccess(card.Model, card.Data)
	} else {
		payload = toolSuccess(tools.ForModel(result))
	}
	b, err := rpcResult(id, payload)
	if err != nil {
		return mcpToolError(id, tools.New(tools.CodeInternal, "结果编码失败", ""))
	}
	return b
}

func toolSuccess(v any) map[string]any {
	text, err := json.Marshal(v)
	if err != nil {
		text = []byte(`{}`)
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": v,
	}
}

// toolCardSuccess is a UI resource's tool result: the model reads the receipt in content, the
// card paints structuredContent, and _meta names the resource in both spellings.
//
// structuredContent carries both faces in one object: the host validates it against this
// session's outputSchema (mcp_output.go:uiOutputSchema lists both), so the card's own data is
// merged into the model's receipt. The two key sets stay disjoint, or one would silently
// overwrite the other (TestUIOutputSchemasMatchResults).
func toolCardSuccess(model any, data map[string]any) map[string]any {
	text, err := json.Marshal(model)
	if err != nil {
		text = []byte(`{}`)
	}
	structured := make(map[string]any, len(data))
	if m, ok := model.(map[string]any); ok {
		for k, v := range m {
			structured[k] = v
		}
	}
	for k, v := range data {
		structured[k] = v
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": structured,
		"_meta":             uiResultMeta(),
	}
}

// rpcToolError is a JSON-RPC error that also carries the stable tool code in
// _meta (same key as mcpToolError), so "unknown tool" can be branched on too.
func rpcToolError(id json.RawMessage, code int, msg string, terr *tools.ToolError) []byte {
	errObj, _ := json.Marshal(map[string]any{
		"code": code, "message": msg,
		"data": map[string]any{mcpErrorMetaKey: map[string]any{"ok": false, "error": terr}},
	})
	return rpcWrap(id, "error", errObj)
}

func rpcResult(id json.RawMessage, result any) ([]byte, error) {
	res, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return rpcWrap(id, "result", res), nil
}

func rpcErrRaw(id json.RawMessage, code int, msg string) []byte {
	errObj, _ := json.Marshal(map[string]any{"code": code, "message": msg})
	return rpcWrap(id, "error", errObj)
}

func rpcWrap(id json.RawMessage, field string, payload []byte) []byte {
	if len(bytes.TrimSpace(id)) == 0 {
		id = []byte("null")
	}
	var buf bytes.Buffer
	buf.WriteString(`{"jsonrpc":"2.0","id":`)
	buf.Write(id)
	buf.WriteString(`,"`)
	buf.WriteString(field)
	buf.WriteString(`":`)
	buf.Write(payload)
	buf.WriteByte('}')
	return buf.Bytes()
}

func writeRPC(w http.ResponseWriter, payload []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

// clientInfoRunes caps clientInfo name and version (F6).
const clientInfoRunes = 64

// cleanClientField drops control and format characters (escape sequences,
// newlines, bidi overrides) and keeps at most clientInfoRunes runes: the value
// comes from any local process and is shown in settings.
func cleanClientField(v string) string {
	var b strings.Builder
	n := 0
	for _, r := range v {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			continue
		}
		b.WriteRune(r)
		n++
		if n >= clientInfoRunes+8 { // room for TrimSpace below
			break
		}
	}
	out := []rune(strings.TrimSpace(b.String()))
	if len(out) > clientInfoRunes {
		out = out[:clientInfoRunes]
	}
	return string(out)
}

func (s *Server) rememberClient(name, ver string) {
	name = cleanClientField(name)
	if name == "" {
		return
	}
	info := &mcpClientInfo{Name: name, Version: cleanClientField(ver), At: time.Now().UTC().Format(time.RFC3339)}
	s.mu.Lock()
	s.mcpLast = info
	s.mu.Unlock()
	raw, err := json.Marshal(info)
	if err != nil || s.db == nil {
		return
	}
	_ = s.db.SetState("mcp_last_client", raw)
}

func (s *Server) lastMCPClient() *mcpClientInfo {
	s.mu.Lock()
	c := s.mcpLast
	s.mu.Unlock()
	if c != nil {
		cp := *c
		return &cp
	}
	if s.db == nil {
		return nil
	}
	raw, err := s.db.GetState("mcp_last_client")
	if err != nil || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var info mcpClientInfo
	if json.Unmarshal(raw, &info) != nil || info.Name == "" {
		return nil
	}
	return &info
}

func (s *Server) handleMCPStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var last any
	if c := s.lastMCPClient(); c != nil {
		last = c
	}
	enabled := false
	if s.cfg != nil {
		enabled = s.cfg.Get().MCP.On()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":    enabled,
		"running":    !s.embedded,
		"command":    mcpCommand(),
		"args":       s.mcpArgs(),
		"lastClient": last,
	})
}

func mcpCommand() string { return clientsetup.SidecarCommand() }

func (s *Server) mcpArgs() []string {
	args := []string{"mcp"}
	if s.cfg == nil {
		return args
	}
	path := s.cfg.Path()
	if path != "" && filepath.Clean(path) != filepath.Clean(config.DefaultConfigPath()) {
		args = append(args, "--config", path)
	}
	return args
}

func (s *Server) bindSong(song util.Song) mcpSong {
	song.Normalize()
	ref := songRef(song)
	if s.songRefs != nil {
		s.songRefs.Set(ref, song)
	}
	plat := song.Platform
	if plat == "" {
		plat = song.Source
	}
	return mcpSong{
		Ref: ref, Name: song.Name, Artist: song.Artist, Album: song.Album,
		Duration: song.Duration, Platform: plat, Playable: song.Playable,
		Vip: song.Vip || song.IsVIP,
	}
}
