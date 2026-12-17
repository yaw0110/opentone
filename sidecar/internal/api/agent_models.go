package api

import (
	"net/http"

	models "github.com/yaw0110/opentone/sidecar/internal/agent/catalog" // catalog.go's own `catalog` is the browse handler
	"github.com/yaw0110/opentone/sidecar/internal/agent/discover"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// The model form (docs/wiki/agent/model-services.md):
//
//	GET  /api/agent/presets          the services to offer, the pinned ones first (catalog snapshot)
//	GET  /api/agent/presets/{id}     one service's models
//	GET  /api/agent/detect           what runs on this machine (Ollama 11434, LM Studio 1234)
//
// POST /api/agent/models (the model names a service lists) lives in agent_http.go: the import
// confirmation needs it too. All four are app-only (s.auth) and none is an agent tool. The catalog is
// a read-only template: no key, no user data.

func (s *Server) agentModelRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent/presets", s.auth(s.handleAgentPresets))
	mux.HandleFunc("GET /api/agent/presets/{id}", s.auth(s.handleAgentPreset))
	mux.HandleFunc("GET /api/agent/detect", s.auth(s.handleAgentDetect))
}

// agentPresetsView: the pinned services in the order the form shows them, then every other service
// by id. Each is a template (address, environment variable names, document link) without its model
// list: that comes per service (GET /api/agent/presets/{id}), which is what picking one asks for.
type agentPresetsView struct {
	Pinned    []models.Provider `json:"pinned"`
	Providers []models.Provider `json:"providers"`
	Source    string            `json:"source"`
	Fetched   string            `json:"fetched"`
}

func (s *Server) handleAgentPresets(w http.ResponseWriter, r *http.Request) {
	all, err := models.All()
	if err != nil {
		writeAgentErr(w, http.StatusInternalServerError, tools.CodeInternal, "内置的服务商目录读不出来", "请重新安装")
		return
	}
	pinned := models.Presets()
	out := agentPresetsView{Pinned: []models.Provider{}, Providers: []models.Provider{}}
	pinnedIDs := make(map[string]bool, len(pinned))
	for _, p := range pinned {
		pinnedIDs[p.ID] = true
		p.Provider.Models = nil
		out.Pinned = append(out.Pinned, p.Provider)
	}
	for _, p := range models.AllSorted(all) {
		if pinnedIDs[p.ID] {
			continue
		}
		p.Models = nil
		out.Providers = append(out.Providers, p)
	}
	out.Source, out.Fetched, _ = models.Source()
	writeJSON(w, http.StatusOK, out)
}

// handleAgentPreset is one service with its models in id order (tool_call included: the form greys a
// model the catalog says cannot call tools).
func (s *Server) handleAgentPreset(w http.ResponseWriter, r *http.Request) {
	p, ok := models.Get(r.PathValue("id"))
	if !ok {
		writeAgentErr(w, http.StatusNotFound, tools.CodeNotFound, "没有这个服务商", "从列表里选一个")
		return
	}
	writeJSON(w, http.StatusOK, models.NewPreset(p))
}

// handleAgentDetect asks the two local services in parallel, each for 800 ms (discover.Timeout). A
// service that is not running is absent from the answer, not an error: this is a convenience.
func (s *Server) handleAgentDetect(w http.ResponseWriter, r *http.Request) {
	res, err := s.discover().Detect(r.Context())
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// discover is the detector the process started with (SetDiscover); the tests and the e2e replace or
// point it elsewhere through internal code, never through the API.
func (s *Server) discover() *discover.Detector {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detector == nil {
		s.detector = discover.New("")
	}
	return s.detector
}

// SetDiscover replaces the local-service detector (cmd/opentone-sidecar: the testing-only address
// override). Falls back to the two fixed local addresses when it is nil.
func (s *Server) SetDiscover(d *discover.Detector) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detector = d
}
