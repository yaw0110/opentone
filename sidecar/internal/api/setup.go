package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// One import, in two steps (docs/wiki/platform/setup-import.md, docs/PLUGIN-SPEC.md §7.6):
//
//	POST /api/setup/inspect   recognises the text / file / link, checks every plugin, and stages both
//	                          the plugin checks and the model services (keys included, in memory only)
//	POST /api/setup/apply     installs and saves exactly what was ticked; each item on its own
//	POST /api/setup/code      what a setup code asks for, without what it carries (nothing is fetched)
//
// All are app-only: s.auth accepts the main token and nothing else, and no agent tool reaches them
// (the assistant and external agents must not be able to change the model service or read a key).
// Keys never appear in a response or in the log; the request body is never logged at all.

func (s *Server) setupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/setup/inspect", s.auth(s.handleSetupInspect))
	mux.HandleFunc("POST /api/setup/apply", s.auth(s.handleSetupApply))
	mux.HandleFunc("POST /api/setup/code", s.auth(s.handleSetupCode))
}

// setupCodeView is what the window needs of a code to open the right confirmations: the two addresses,
// and whether there is a setup text. The text (it may hold keys) stays here: the window hands the code
// itself to inspect.
type setupCodeView struct {
	Subscribe string `json:"subscribe,omitempty"`
	Import    string `json:"import,omitempty"`
	HasText   bool   `json:"hasText"`
}

func (s *Server) handleSetupCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请求格式不对", "")
		return
	}
	b, err := setup.OpenCode(req.Code)
	if err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, errMessage(err), "")
		return
	}
	writeJSON(w, http.StatusOK, setupCodeView{Subscribe: b.Subscribe, Import: b.Import, HasText: strings.TrimSpace(b.Text) != ""})
}

// setupPlugin is one checked plugin as the confirmation shows it: the plugin check's preview plus
// where it came from in the input.
type setupPlugin struct {
	plugin.Preview
	Source       string   `json:"source"`
	Integrity    string   `json:"integrity,omitempty"`    // the manifest entry's value, when it had one
	IntegrityOK  bool     `json:"integrityOk,omitempty"`  // ...and whether it matched
	DeclaredName string   `json:"declaredName,omitempty"` // what the manifest said (display only)
	Hosts        []string `json:"hosts"`                  // what the plugin declares it visits
}

// setupModel is one model service as the confirmation shows it: never the key.
type setupModel struct {
	Index         int    `json:"index"`
	Name          string `json:"name"`
	BaseURL       string `json:"baseURL"`
	Host          string `json:"host"`
	Model         string `json:"model"`
	HasKey        bool   `json:"hasKey"`
	ContextWindow int    `json:"contextWindow"`
	NeedsModel    bool   `json:"needsModel"`            // no model in the input: pick one before importing
	DuplicateOf   string `json:"duplicateOf,omitempty"` // a saved service with the same address and model: the import updates it
	Local         bool   `json:"local"`                 // a model on this machine (Ollama, LM Studio): no key needed
}

type setupInspectView struct {
	StageID   string          `json:"stageId"`
	ExpiresAt int64           `json:"expiresAt"`
	Name      string          `json:"name"`
	Plugins   []setupPlugin   `json:"plugins"`
	Models    []setupModel    `json:"models"`
	Skipped   []setup.Skipped `json:"skipped"`
}

type setupInspectRequest struct {
	Text     string `json:"text"`
	Data     string `json:"data"` // base64 of a file (a zip, or any text file)
	URL      string `json:"url"`
	Builtin  string `json:"builtin"` // a plugin carried in the binary: "jamendo-cc" (R10)
	Filename string `json:"filename"`
}

// handleSetupInspect recognises one input and checks its plugins. A plugin that the check refuses is
// reported in skipped, not as an error: the rest of the input still goes through.
func (s *Server) handleSetupInspect(w http.ResponseWriter, r *http.Request) {
	in, done := s.readSetupInput(w, r)
	if done {
		return
	}
	res, err := s.recognizeWithLinks(r.Context(), in)
	if err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, errMessage(err), "")
		return
	}
	items := res.Plugins
	if len(items) == 0 && len(res.Pending) == 0 && len(res.Models) == 0 {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, nothingUseful(res), "")
		return
	}
	if len(items) > setup.MaxPlugins {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs,
			fmt.Sprintf("音源插件超过 %d 个，一次最多导入 %d 个", setup.MaxPlugins, setup.MaxPlugins), "")
		return
	}

	// Every plugin is checked as one batch; one failing never stops the others.
	bin := make([]plugin.BatchInspectInput, len(items))
	for i, it := range items {
		bin[i] = plugin.BatchInspectInput{Text: it.Text, Origin: it.Origin, SourceURL: it.SourceURL}
	}
	batch, pvs, errs := s.plugins.InspectBatch(r.Context(), bin)
	for _, err := range errs {
		if err != nil && errors.Is(err, plugin.ErrTooManyBatches) {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, errMessage(err), "")
			return
		}
	}
	sameID := map[string]int{}
	highest := map[string]string{}
	for _, pv := range pvs {
		if pv == nil {
			continue
		}
		sameID[pv.ID]++
		if cur, ok := highest[pv.ID]; !ok || plugin.CompareVersions(pv.Version, cur) > 0 {
			highest[pv.ID] = pv.Version
		}
	}
	plugins := make([]setupPlugin, 0, len(items))
	kept := make([]setup.PluginItem, 0, len(items))
	for i, pv := range pvs {
		it := items[i]
		switch {
		case errs[i] != nil:
			res.Skipped = append(res.Skipped, setup.Skipped{Name: it.Source, Message: errMessage(errs[i])})
			continue
		case it.Integrity != "" && !it.IntegrityOK:
			res.Skipped = append(res.Skipped, setup.Skipped{Name: it.Source, Message: "与清单里的校验码（integrity）不符，可能被改过，没有导入"})
			continue
		}
		if sameID[pv.ID] > 1 && pv.Version != highest[pv.ID] {
			res.Skipped = append(res.Skipped, setup.Skipped{Name: it.Source, Message: fmt.Sprintf(
				"同一个插件 id（%s）在一次导入里出现了 %d 次，只保留版本更高的 %s", pv.ID, sameID[pv.ID], highest[pv.ID])})
			continue
		}
		plugins = append(plugins, setupPlugin{Preview: *pv, Source: it.Source, Integrity: it.Integrity,
			IntegrityOK: it.IntegrityOK, DeclaredName: it.DeclaredName})
		kept = append(kept, it)
	}
	models := s.setupModels(res.Models)
	st := &setup.Staged{Name: res.Name, Plugins: kept, Models: res.Models, Skipped: res.Skipped, Batch: batch,
		Stages: len(plugins)}
	stageID := s.setupStages.Put(st)
	log.Printf("setup: inspected %q: %d plugins, %d models, %d skipped", setuperName(res.Name, in.DisplayName),
		len(plugins), len(models), len(res.Skipped))
	writeJSON(w, http.StatusOK, setupInspectView{StageID: stageID, ExpiresAt: st.ExpiresAt.UnixMilli(), Name: res.Name,
		Plugins: plugins, Models: models, Skipped: res.Skipped})
}

// setupInput is what the request carried: the bytes, the name to show, and where they came from.
type setupInput struct {
	Raw         []byte
	DisplayName string // the file name, the link, or "" for pasted text: display only
	Origin      string
	SourceURL   string // only the link the bytes were fetched from, "" otherwise
}

// nothingUseful is the reason when a recognised input has nothing left to import (every link failed,
// every item was refused): the first reason, and what was recognised.
func nothingUseful(res *setup.Result) string {
	if len(res.Skipped) > 0 {
		return "没认出可导入的内容：" + res.Skipped[0].Name + " " + res.Skipped[0].Message
	}
	return "没认出可导入的内容。认得的格式：音源插件、插件清单、zip、.env / YAML / TOML / JSON 形式的模型服务"
}

// recognizeWithLinks recognises an input and adds what its links lead to: a zip is read again as one
// more input (its items keep the zip's link as their source and update address), and the links a
// manifest names are downloaded, all of them within one deadline, a few at a time.
func (s *Server) recognizeWithLinks(ctx context.Context, in setupInput) (*setup.Result, error) {
	res, err := setup.RecognizeWith(in.Raw, in.DisplayName, setup.Options{Origin: in.Origin, SourceURL: in.SourceURL})
	if err != nil {
		return nil, err
	}
	var links []string
	fetch := false
	for _, p := range res.Pending {
		if p.Kind == setup.LinkZip {
			more, err := s.readZipLink(ctx, in, p)
			if err != nil {
				res.Skipped = append(res.Skipped, setup.Skipped{Name: p.Source, Message: errMessage(err)})
				continue
			}
			if n := len(more.Plugins) + len(more.Pending); n > 0 {
				res.Plugins = append(res.Plugins, more.Plugins...)
				res.Pending = append(res.Pending, more.Pending...)
			}
			res.Models = append(res.Models, more.Models...)
			res.Skipped = append(res.Skipped, more.Skipped...)
			if more.Name != "" && (res.Name == "" || res.NameFromFile) && len(more.Plugins) > 0 {
				res.Name, res.NameFromFile = more.Name, more.NameFromFile
			}
			continue
		}
		links = append(links, p.URL)
		fetch = true
	}
	if !fetch {
		return res, nil
	}
	texts := s.plugins.FetchMany(ctx, links, plugin.MaxSourceBytes, "插件文件")
	at := 0
	for _, p := range res.Pending {
		if p.Kind == setup.LinkZip {
			continue // done above
		}
		f := texts[at]
		at++
		if f.Err != nil {
			res.Skipped = append(res.Skipped, setup.Skipped{Name: p.Source, Message: errMessage(f.Err)})
			continue
		}
		if p.Integrity != "" && !setup.IntegrityOK(p.Integrity, f.Text) {
			res.Skipped = append(res.Skipped, setup.Skipped{Name: p.Source, Message: "下载到的插件与清单里的校验码不符，可能被改过，没有导入"})
			continue
		}
		res.Plugins = append(res.Plugins, setup.PluginItem{Source: p.Source, Origin: setup.OriginURL, SourceURL: p.URL,
			Integrity: p.Integrity, IntegrityOK: true, DeclaredName: p.DeclaredName, DeclaredVersion: p.DeclaredVersion,
			Text: f.Text})
	}
	// what came from the links is here now; the links themselves are done
	kept := res.Pending[:0]
	for _, p := range res.Pending {
		if p.Kind == setup.LinkZip {
			kept = append(kept, p)
		}
	}
	res.Pending = kept
	return res, nil
}

// readZipLink downloads a zip a manifest names and reads it as one more input.
func (s *Server) readZipLink(ctx context.Context, in setupInput, p setup.Pending) (*setup.Result, error) {
	body, err := s.plugins.FetchFile(ctx, p.URL, plugin.MaxZipBytes, "压缩包")
	if err != nil {
		return nil, err
	}
	return setup.RecognizeWith([]byte(body), p.Source, setup.Options{Origin: setup.OriginURL, SourceURL: p.URL})
}

// readSetupInput reads the body and decides which of text / data / url it is. done is true when it
// has already written an error.
func (s *Server) readSetupInput(w http.ResponseWriter, r *http.Request) (in setupInput, done bool) {
	// text or a link: a little over 16 MB, refused below; data is base64 (4/3 of the file) in a JSON
	// envelope: 16 MB of data plus the quoting fits in twice that
	body := http.MaxBytesReader(w, r.Body, setup.MaxInputBytes*2+64<<10)
	var req setupInspectRequest
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "请求格式不对，或文件超过 16 MB", "")
		return in, true
	}
	given := 0
	for _, v := range []string{req.Text, req.Data, req.URL, req.Builtin} {
		if strings.TrimSpace(v) != "" {
			given++
		}
	}
	if given != 1 {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "text、data、url、builtin 必须给且只给一个", "")
		return in, true
	}
	filename := strings.TrimSpace(req.Filename)
	switch {
	case strings.TrimSpace(req.Builtin) != "":
		id := strings.TrimSpace(req.Builtin)
		src, ok := plugin.BuiltinSource(id)
		if !ok {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "没有这个随 OpenTone 附带的音源："+setupDisplayBase(id), "")
			return in, true
		}
		return setupInput{Raw: []byte(src), DisplayName: builtinName(id), Origin: setup.OriginBuiltin}, false
	case strings.TrimSpace(req.Text) != "":
		if setup.IsCode(req.Text) {
			b, err := setup.OpenCode(req.Text)
			if err == nil && strings.TrimSpace(b.Text) == "" {
				err = errors.New("这段配置码里没有可导入的配置")
			}
			if err != nil {
				writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, errMessage(err), "")
				return in, true
			}
			return setupInput{Raw: []byte(b.Text), DisplayName: "配置码", Origin: setup.OriginText}, false
		}
		// pasted text: the file name, when one came along, is only shown
		return setupInput{Raw: []byte(req.Text), DisplayName: filename, Origin: setup.OriginText}, false
	case strings.TrimSpace(req.URL) != "":
		u := strings.TrimSpace(req.URL)
		b, err := s.plugins.FetchFile(r.Context(), u, plugin.MaxZipBytes, "文件")
		if err != nil {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, errMessage(err), "")
			return in, true
		}
		// the link is where these bytes came from: the plugins' origin and update address. A zip keeps
		// its own name as the name to show; the link names everything else.
		return setupInput{Raw: []byte(b), DisplayName: firstNonEmpty(filename, u), Origin: setup.OriginURL,
			SourceURL: u}, false
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.Data))
	if err != nil {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "data 不是 base64", "")
		return in, true
	}
	if len(b) > setup.MaxInputBytes {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "文件超过 16 MB，一次最多 16 MB", "")
		return in, true
	}
	return setupInput{Raw: b, DisplayName: filename, Origin: setup.OriginFile}, false
}

// setupModels is what the confirmation shows of the model services: no key, and whether a saved
// service with the same address and model would be updated instead of a new one added.
func (s *Server) setupModels(list []setup.Model) []setupModel {
	cfg := s.agent.Config().Get()
	out := make([]setupModel, 0, len(list))
	for i, m := range list {
		// a service whose input had no model name is chosen in the confirmation: once one is picked there,
		// it is the saved service with that address AND that model that gets updated, and nothing here
		// can know the name yet. Any other service is its model itself.
		dup := ""
		if m.Model != "" {
			dup = savedService(cfg, m.BaseURL, m.Model).ID
		}
		out = append(out, setupModel{Index: i, Name: m.Name, BaseURL: m.BaseURL, Host: m.Host, Model: m.Model,
			HasKey: m.Key != "", ContextWindow: m.ContextWindow, NeedsModel: m.Model == "",
			DuplicateOf: dup, Local: isLocalURL(m.BaseURL)})
	}
	return out
}

// ModelDuplicate is the saved service the import of staged service index would update once its model is
// model (the name typed in the confirmation for one that came without), else "": the confirmation marks
// it 「将更新已有服务」 as soon as a name is chosen.
func (s *Server) ModelDuplicate(stageID string, index int, model string) (string, bool) {
	st, ok := s.setupStages.Peek(stageID)
	if !ok || index < 0 || index >= len(st.Models) {
		return "", false
	}
	name := strings.TrimSpace(model)
	if name == "" {
		name = st.Models[index].Model
	}
	if name == "" {
		return "", true
	}
	return savedService(s.agent.Config().Get(), st.Models[index].BaseURL, name).ID, true
}

// savedService finds a saved service with this address and model (the import updates it), else a zero
// Service. The address is compared without a trailing slash and with the scheme and host in lower case.
func savedService(cfg agent.Config, baseURL, model string) agent.Service {
	want := normalizeURL(baseURL)
	for _, v := range cfg.Services {
		if normalizeURL(v.BaseURL) == want && strings.EqualFold(strings.TrimSpace(v.Model), strings.TrimSpace(model)) {
			return v
		}
	}
	return agent.Service{}
}

func normalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return strings.ToLower(raw[:i+3]) + strings.ToLower(rest[:j]) + strings.TrimSuffix(rest[j:], "/")
		}
		return strings.ToLower(raw)
	}
	return strings.TrimSuffix(raw, "/")
}

// isLocalURL is an http address on this machine (the catalog's local services, Ollama and LM Studio).
func isLocalURL(raw string) bool {
	u := normalizeURL(raw)
	for _, host := range []string{"http://127.0.0.1", "http://localhost", "http://[::1]"} {
		if strings.HasPrefix(u, host+"/") || u == host || strings.HasPrefix(u, host+":") {
			return true
		}
	}
	return false
}

type setupApplyRequest struct {
	StageID string   `json:"stageId"`
	Plugins []string `json:"plugins"` // stage ids of the plugin checks to install
	Models  []struct {
		Index int    `json:"index"`
		Model string `json:"model"` // picked for a service whose input had none
	} `json:"models"`
	Activate *int `json:"activate"` // the index (in stage.Models) to put in use; nil = only if none is
}

type setupApplyView struct {
	Plugins []setupResultPlugin `json:"plugins"`
	Models  []setupResultModel  `json:"models"`
}

type setupResultPlugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Ok      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	// SettingsToFill lists the declared settings still empty (a cookie, a client id …): the user has
	// to fill them in 设置 → 音源 for the plugin to work fully.
	SettingsToFill []string `json:"settingsToFill,omitempty"`
	// Sources is what the plugin provides, each with its own settings and state (a plugin may bring
	// several 音源).
	Sources []plugin.SourceInfo `json:"sources,omitempty"`
}

type setupResultModel struct {
	Index   int    `json:"index"`
	ID      string `json:"id,omitempty"`
	Ok      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// handleSetupApply installs the chosen plugins and saves the chosen services, each on its own: one
// failure never stops the rest. The staged import is used up first, so a second confirmation of the
// same one is refused.
//
// It holds s.cfgMu for the whole application: installing a plugin reads and writes config.toml (the
// enabled platforms) and every model saved is an agent.toml write, and all of those are
// read-modify-write.
func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	var req setupApplyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.StageID) == "" {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "缺少 stageId", "")
		return
	}
	for _, m := range req.Models {
		if m.Index < 0 {
			writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "models 里的 index 不对", "")
			return
		}
	}
	if req.Activate != nil && *req.Activate < 0 {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "activate 指的是 models 里的 index", "")
		return
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	st, ok := s.setupStages.Take(req.StageID)
	if !ok {
		writeAgentErr(w, http.StatusBadRequest, tools.CodeInvalidArgs, "这次导入的检查结果已过期或已经用过，请重新检查后再导入", "")
		return
	}
	view := setupApplyView{Plugins: []setupResultPlugin{}, Models: []setupResultModel{}}

	// plugins: exactly the checks that were ticked, each on its own. Only this import's own stages: a
	// stage of another check (a single inspection, an earlier import) is not what the user saw.
	for _, stageID := range dedupe(req.Plugins) {
		if !s.plugins.InBatch(stageID, st.Batch) {
			view.Plugins = append(view.Plugins, setupResultPlugin{Ok: false,
				Message: "不是这一次导入检查的插件（可能已过期或已装过），请重新导入"})
			continue
		}
		info, err := s.plugins.Install(stageID, actorOf(r))
		if err != nil {
			view.Plugins = append(view.Plugins, setupResultPlugin{Ok: false, Message: errMessage(err)})
			continue
		}
		res := setupResultPlugin{ID: info.ID, Name: info.Name, Ok: true, Sources: info.Sources}
		// Every source's still-empty settings; with several sources, the label says which one.
		for _, src := range info.Sources {
			for _, sv := range src.Settings {
				if sv.Set || sv.Default != "" {
					continue
				}
				label := sv.Label
				if len(info.Sources) > 1 {
					label = src.Name + "：" + label
				}
				res.SettingsToFill = append(res.SettingsToFill, label)
			}
		}
		view.Plugins = append(view.Plugins, res)
	}

	// models: the chosen services of the staged import
	chosen := map[int]string{}
	for _, m := range req.Models {
		chosen[m.Index] = strings.TrimSpace(m.Model)
	}
	idxs := make([]int, 0, len(chosen))
	for i := range chosen {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	activate := -1
	if req.Activate != nil {
		activate = *req.Activate
	}
	// the service to put in use must be one that was ticked: activate names a model of the
	// confirmation, and a model the user left unticked is not imported at all
	if activate >= 0 {
		if _, ticked := chosen[activate]; !ticked {
			view.Models = append(view.Models, setupResultModel{Index: activate,
				Message: "这一项没有勾选，不能设为当前使用的模型"})
		}
	}
	cfg := s.agent.Config().Get()
	for _, i := range idxs {
		res := setupResultModel{Index: i}
		if i >= len(st.Models) {
			res.Message = "没有这一项模型服务"
			view.Models = append(view.Models, res)
			continue
		}
		m := st.Models[i]
		if picked := chosen[i]; picked != "" {
			m.Model = picked
		}
		old := savedService(cfg, m.BaseURL, m.Model)
		exists := old.ID != ""
		svc := agent.Service{BaseURL: m.BaseURL, Model: m.Model, APIKey: m.Key, ContextWindow: m.ContextWindow}
		if exists {
			// update in place, with its key unless the import brought one
			svc.ID, svc.APIKey, svc.ContextWindow = old.ID, old.APIKey, old.ContextWindow
			if m.Key != "" {
				svc.APIKey = m.Key
			}
			if m.ContextWindow > 0 {
				svc.ContextWindow = m.ContextWindow
			}
		}
		if msg, hint := checkService(svc); msg != "" {
			res.Message = msg + hint
			view.Models = append(view.Models, res)
			continue
		}
		// a new service is only put in use when the caller says so, or when nothing is in use at all
		putInUse := activate == i || (!exists && (activate < 0 && cfg.Active == ""))
		next, id := cfg.SaveService(svc, putInUse)
		if err := s.agent.Config().Put(next); err != nil {
			log.Printf("setup: save model service: %v", err)
			res.Message = "保存模型设置失败，请稍后重试"
			view.Models = append(view.Models, res)
			continue
		}
		cfg = next
		res.Ok, res.ID = true, id
		view.Models = append(view.Models, res)
	}
	// activate: the service named by the index is put in use even when it was already saved (the user
	// chose it, not its duplicate)
	if activate >= 0 && activate < len(st.Models) {
		if _, ticked := chosen[activate]; ticked {
			m := st.Models[activate]
			if want := savedService(s.agent.Config().Get(), m.BaseURL, firstNonEmpty(chosen[activate], m.Model)); want.ID != "" {
				if next, ok := s.agent.Config().Get().Activate(want.ID); ok {
					if err := s.agent.Config().Put(next); err != nil {
						log.Printf("setup: activate model service: %v", err)
					}
				}
			}
		}
	}

	if len(view.Plugins) > 0 {
		s.pluginsChanged("", "imported") // one event for the whole batch: the window reloads once
	}
	okPlugins, okModels := 0, 0
	for _, p := range view.Plugins {
		if p.Ok {
			okPlugins++
		}
	}
	for _, m := range view.Models {
		if m.Ok {
			okModels++
		}
	}
	// every failure's reason, so a report of "one item failed" can be followed up from the log; the
	// messages are the interface's own words (no addresses with credentials, never a key)
	log.Printf("setup: imported %d/%d plugins, %d/%d models by %s%s", okPlugins, len(view.Plugins), okModels,
		len(view.Models), actorOf(r), failureReasons(view))
	writeJSON(w, http.StatusOK, view)
}

// failureReasons is the "; name: reason" tail of the import log line, empty when nothing failed.
func failureReasons(view setupApplyView) string {
	var parts []string
	for i, p := range view.Plugins {
		if !p.Ok {
			parts = append(parts, fmt.Sprintf("plugin #%d: %s", i+1, p.Message))
		}
	}
	for _, m := range view.Models {
		if !m.Ok {
			parts = append(parts, fmt.Sprintf("model #%d: %s", m.Index+1, m.Message))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, "; ")
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// highestVersion is the highest version among the checked plugins with this id.
func highestVersion(pvs []*plugin.Preview, id string) string {
	best := ""
	for _, pv := range pvs {
		if pv == nil || pv.ID != id {
			continue
		}
		if best == "" || plugin.CompareVersions(pv.Version, best) > 0 {
			best = pv.Version
		}
	}
	return best
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// errMessage is the readable reason of a plugin or setup error.
func errMessage(err error) string {
	var pe *plugin.ParseError
	if e, ok := err.(*setup.Error); ok {
		return e.Message
	}
	if ok := asParseError(err, &pe); ok {
		return pe.Msg
	}
	return err.Error()
}

func asParseError(err error, target **plugin.ParseError) bool { return errors.As(err, target) }

// builtinName is a bundled plugin's name from its own header (the confirmation's title).
func builtinName(id string) string {
	for _, b := range plugin.Builtins() {
		if b.ID == id {
			return b.Name
		}
	}
	return id
}

// setuperName is the name an import is logged under: the manifest's or the file's, never its content.
func setuperName(name, filename string) string {
	if name != "" {
		return setupDisplayBase(name)
	}
	return setupDisplayBase(filename)
}

func setupDisplayBase(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if len([]rune(name)) > 60 {
		return string([]rune(name)[:60]) + "…"
	}
	return name
}
