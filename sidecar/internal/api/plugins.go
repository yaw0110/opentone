package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// testFetchClient is set by tests that need the link fetcher before New returns (the subscriptions are
// loaded inside New); nil in production: the guarded, https-only client.
var testFetchClient *http.Client

// newPlugins opens plugin-settings.json next to config.toml and loads the installed 音源插件
// (<dbDir>/plugins/<id>.js) into the registry (docs/wiki/platform/plugins.md).
func (s *Server) newPlugins(cfgPath, dbDir string) {
	settings, err := plugin.OpenSettings(filepath.Join(filepath.Dir(cfgPath), "plugin-settings.json"))
	if err != nil {
		log.Printf("plugin settings: %v (starting empty)", err)
	}
	platform := "desktop"
	if runtime.GOOS == "android" {
		platform = "android"
	}
	s.plugins = plugin.NewManager(plugin.ManagerOptions{
		Dir: filepath.Join(dbDir, "plugins"), DB: s.db, Registry: s.providers, Settings: settings,
		Platform: platform, AppVersion: version.App,
		OnInstalled: s.enableNewPlatform, Fetch: testFetchClient,
	})
	if err := s.plugins.LoadAll(); err != nil {
		log.Printf("plugins: %v", err)
	}
	// subscriptions: the addresses are a secret, so they have their own 0600 file (not config.toml)
	s.feedFile, err = plugin.OpenFeedFile(filepath.Join(filepath.Dir(cfgPath), "plugin-feeds.json"))
	if err != nil {
		log.Printf("plugin feeds: %v (starting empty)", err)
	}
	if s.seed {
		s.seedDefaults()
	}
	s.startFeeds()
}

// enableNewPlatform puts a newly installed plugin into the enabled platforms (装好默认启用).
// An empty list already means "every default-enabled platform", plugins included.
//
// It is a callback of Manager.Install, and it is a read-modify-write of config.toml: every caller of
// Manager.Install (handlePluginInstall, handleSetupApply, the assistant's install_plugin tool) holds
// s.cfgMu for the install, so this must not take the lock again.
func (s *Server) enableNewPlatform(id string) {
	f := s.cfg.Get()
	if len(f.Platforms) == 0 || slices.Contains(f.Platforms, id) {
		return
	}
	f.Platforms = append(f.Platforms, id)
	if err := s.cfg.Put(f); err != nil {
		log.Printf("plugin %s: enable platform: %v", id, err)
	}
}

// pluginsChanged tells the window to reload the plugin list and the platforms.
func (s *Server) pluginsChanged(id, action string) {
	s.agentHub.Publish("plugins", map[string]string{"id": id, "action": action})
}

func (s *Server) pluginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins", s.auth(s.handlePluginsList))
	mux.HandleFunc("POST /api/plugins/inspect", s.auth(s.handlePluginInspect))
	mux.HandleFunc("POST /api/plugins", s.auth(s.handlePluginInstall))
	mux.HandleFunc("PUT /api/plugins/{id}", s.auth(s.handlePluginPut))
	mux.HandleFunc("DELETE /api/plugins/{id}", s.auth(s.handlePluginDelete))
	mux.HandleFunc("POST /api/plugins/{id}/reload", s.auth(s.handlePluginReload))
	mux.HandleFunc("GET /api/plugins/{id}/settings", s.auth(s.handlePluginSettingsGet))
	mux.HandleFunc("PUT /api/plugins/{id}/settings", s.auth(s.handlePluginSettingsPut))
	// a plugin with several 音源 keeps each source's settings separately (docs/PLUGIN-SPEC.md §7.3)
	mux.HandleFunc("GET /api/plugins/{id}/sources/{sid}/settings", s.auth(s.handlePluginSourceSettingsGet))
	mux.HandleFunc("PUT /api/plugins/{id}/sources/{sid}/settings", s.auth(s.handlePluginSourceSettingsPut))
}

// pluginError writes a plugin manager error: readable reasons are 400, unknown ids 404.
func pluginError(w http.ResponseWriter, err error) {
	var pe *plugin.ParseError
	switch {
	case errors.As(err, &pe):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_plugin", "message": pe.Msg})
	case errors.Is(err, plugin.ErrNotInstalled):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": err.Error()})
	default:
		log.Printf("plugins: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal", "message": "操作没有完成"})
	}
}

func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	// builtin: what this build carries (R10). The settings page and the guide read the versions here,
	// so no plugin id or version is written into the frontend.
	writeJSON(w, http.StatusOK, map[string]any{"plugins": s.plugins.List(), "builtin": plugin.Builtins()})
}

func (s *Server) handlePluginInspect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text   string `json:"text"`
		URL    string `json:"url"`
		Origin string `json:"origin"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, plugin.MaxSourceBytes+64<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_plugin", "message": "请求格式不对，或插件超过 1 MB"})
		return
	}
	if (body.Text == "") == (body.URL == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_plugin", "message": "text 与 url 必须给且只给一个"})
		return
	}
	pv, err := s.plugins.Inspect(r.Context(), plugin.InspectInput{Text: body.Text, URL: body.URL, Origin: body.Origin})
	if err != nil {
		pluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pv)
}

func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		StageID string `json:"stageId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.StageID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_plugin", "message": "缺少 stageId"})
		return
	}
	// the install appends the platform to config.toml (enableNewPlatform): read-modify-write
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	info, err := s.plugins.Install(body.StageID, actorOf(r))
	if err != nil {
		pluginError(w, err)
		return
	}
	s.pluginsChanged(info.ID, "installed")
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handlePluginPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "message": "缺少 enabled"})
		return
	}
	id := r.PathValue("id")
	info, err := s.plugins.SetEnabled(id, *body.Enabled, actorOf(r))
	if err != nil {
		pluginError(w, err)
		return
	}
	s.pluginsChanged(id, "updated")
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handlePluginDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.plugins.Uninstall(id, actorOf(r)); err != nil {
		pluginError(w, err)
		return
	}
	s.pluginsChanged(id, "uninstalled")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePluginReload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	info, err := s.plugins.Reload(id)
	if err != nil {
		pluginError(w, err)
		return
	}
	s.pluginsChanged(id, "updated")
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handlePluginSettingsGet(w http.ResponseWriter, r *http.Request) {
	views, err := s.plugins.Settings(r.PathValue("id"))
	writeSettings(w, views, err)
}

func (s *Server) handlePluginSourceSettingsGet(w http.ResponseWriter, r *http.Request) {
	views, err := s.plugins.SourceSettings(r.PathValue("id"), r.PathValue("sid"))
	writeSettings(w, views, err)
}

func (s *Server) handlePluginSettingsPut(w http.ResponseWriter, r *http.Request) {
	s.putSettings(w, r, func(values map[string]*string) ([]plugin.SettingView, error) {
		return s.plugins.PutSettings(r.PathValue("id"), values)
	})
}

func (s *Server) handlePluginSourceSettingsPut(w http.ResponseWriter, r *http.Request) {
	s.putSettings(w, r, func(values map[string]*string) ([]plugin.SettingView, error) {
		return s.plugins.PutSourceSettings(r.PathValue("id"), r.PathValue("sid"), values)
	})
}

// putSettings reads {values} and writes what the setter returns.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, set func(map[string]*string) ([]plugin.SettingView, error)) {
	var body struct {
		Values map[string]*string `json:"values"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "message": "请求格式不对"})
		return
	}
	views, err := set(body.Values)
	writeSettings(w, views, err)
}

func writeSettings(w http.ResponseWriter, views []plugin.SettingView, err error) {
	if err != nil {
		pluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": views})
}
