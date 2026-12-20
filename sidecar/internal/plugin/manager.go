package plugin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/logsink"
	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// StageTTL is how long an inspected plugin waits for「安装」(PLUGIN-SPEC §7.3).
var StageTTL = 10 * time.Minute

// MaxZipBytes is the largest file a link may lead to when it is not a single plugin: a zip of plugins
// and model services (the importer's input limit, setup.MaxInputBytes).
const MaxZipBytes = 16 << 20

const (
	maxStages     = 20 // single inspections kept at once (oldest dropped first)
	maxInspect    = 2  // plugin checks running at once
	fetchRedirect = 3
	// MaxBatches is how many setup-import batches are staged at once. Each holds at most
	// setup.MaxPlugins stages (32) and is never pruned while it is being checked, so a batch arrives
	// whole whatever its size. A new batch that does not fit is refused (ErrTooManyBatches): no
	// batch ever takes another batch's stages, and nothing happens behind the user's back.
	MaxBatches = 4
	// manifestDownloads is how many links of one manifest are downloaded at once, and manifestTimeout
	// is the deadline for all of them together (a manifest names at most 32 plugins).
	manifestDownloads = 4
)

// fetchTimeout bounds one download of a plugin or of a zip. A variable so the tests can shorten it.
var fetchTimeout = 10 * time.Second

// manifestTimeout bounds all the downloads of one manifest together.
var manifestTimeout = 60 * time.Second

// ManifestTimeoutForTest sets how long all the downloads of one manifest may take and returns a
// function that puts the old one back (api tests only: no test waits a minute).
func ManifestTimeoutForTest(d time.Duration) (restore func()) {
	old := manifestTimeout
	manifestTimeout = d
	return func() { manifestTimeout = old }
}

// Origins of an install.
const (
	OriginFile    = "file"
	OriginURL     = "url"
	OriginText    = "text"
	OriginBuiltin = provider.OriginBuiltin // carried in the binary (Builtins), confirmed by the user like any import
)

// ManagerOptions wires the manager into the sidecar.
type ManagerOptions struct {
	Dir         string // <data dir>/plugins
	DB          *store.DB
	Registry    *provider.Registry
	Settings    *SettingsFile
	Platform    string // ot.env.platform
	AppVersion  string
	OnInstalled func(id string) // a new install (not an upgrade): add it to the enabled platforms
	Fetch       *http.Client    // inspect-by-link client; nil = guarded, https only
	Client      *http.Client    // ot.http client override (tests)
}

// Manager installs, enables, disables and uninstalls plugins and keeps the registry in step.
type Manager struct {
	o       ManagerOptions
	env     Env
	mu      sync.Mutex
	entries map[string]*entry
	// bySource is 音源 id → plugin id, rebuilt from the live entries whenever it is needed (the ids of
	// one plugin are fixed by its row, so it never goes stale between two uses).
	bySource map[string]string
	stages   map[string]*stage
	// inspectSem bounds concurrent inspections (each runs plugin code in a fresh VM).
	inspectSem chan struct{}
}

// entry is one installed (or subscribed) plugin: its row, and the sources it provides.
type entry struct {
	row    store.PluginRow
	header *Header // static header read from the file (nil when unreadable)
	pack   *Pack   // last loaded file (nil when disabled or failed to load)
	units  []*unit // one per source of pack, in file order; nil until loaded
	err    string  // load error of the whole file
	feed   string  // the subscription it came from ("" = installed); a feed plugin lives in memory only
}

// unit is one 音源 of an entry: its provider (nil when the plugin is stopped, or this source failed to
// load) and the declarations of its last load, kept for the settings list after disabling.
type unit struct {
	src   Source
	prov  *Provider
	decls *Plugin
	err   string // why this source did not load ("" = fine)
}

type stage struct {
	id        string
	pack      *Pack
	src       string
	origin    string
	sourceURL string
	stagedAt  time.Time
	expires   time.Time
	batch     string // the batch that staged it ("" = staged on its own); see InspectBatch
}

// NewManager builds the manager; call LoadAll to load what is installed.
func NewManager(o ManagerOptions) *Manager {
	m := &Manager{o: o, entries: map[string]*entry{}, bySource: map[string]string{}, stages: map[string]*stage{},
		inspectSem: make(chan struct{}, maxInspect)}
	m.env = Env{
		KV: dbKV{o.DB},
		Setting: func(id, key string) (string, bool) {
			if o.Settings == nil {
				return "", false
			}
			return o.Settings.Get(id, key)
		},
		Log: func(id, level, msg string) {
			log.Printf("plugin %s [%s] %s", id, level, msg)
		},
		Platform:   o.Platform,
		AppVersion: o.AppVersion,
		Client:     o.Client,
	}
	return m
}

type dbKV struct{ db *store.DB }

func (k dbKV) Get(key string) (string, bool, error)       { return k.db.PluginKVGet(key) }
func (k dbKV) Set(key, value string, exp time.Time) error { return k.db.PluginKVSet(key, value, exp) }
func (k dbKV) Delete(key string) error                    { return k.db.PluginKVDelete(key) }
func (k dbKV) PrefixBytes(prefix string) (int, error)     { return k.db.PluginKVPrefixBytes(prefix) }

func (m *Manager) file(id string) string { return filepath.Join(m.o.Dir, id+".js") }

// LoadAll loads every installed plugin; one that fails is listed with its error.
func (m *Manager) LoadAll() error {
	rows, err := m.o.DB.LivePlugins()
	if err != nil {
		return err
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.PluginID] = row.Name
	}
	// Duplicate source ids across rows are a broken database (they should not happen once a takeover
	// is atomic): the first row owns the id, the later one keeps the source with an error instead of
	// silently replacing the provider.
	taken := map[string]string{} // 音源 id → plugin id loaded before this row
	for _, row := range rows {
		skip := map[string]string{}
		for _, s := range row.SourcesOf() {
			if owner, dup := taken[s.ID]; dup {
				skip[s.ID] = names[owner]
				continue
			}
			taken[s.ID] = row.PluginID
		}
		e := &entry{row: row}
		m.open(e, skip)
		m.mu.Lock()
		m.entries[row.PluginID] = e
		m.mu.Unlock()
	}
	return nil
}

// open reads the header and, when enabled, loads and registers the plugin. skip names the sources
// another row already provides (source id → its plugin's name): those are not registered. Caller
// owns e and holds no lock (LoadAll, before e is shared).
func (m *Manager) open(e *entry, skip map[string]string) {
	h, p, err := m.loadRow(e.row)
	e.header, e.err = h, ""
	if err != nil {
		e.err = err.Error()
		return
	}
	if p != nil {
		m.activateExcept(e, p, skip)
	}
}

// loadRow reads the file of row and, when row is enabled, runs the plugin. It touches no manager state,
// so callers run it without m.mu: loading executes plugin code. A plugin that panics while loading is
// an error, never a crash of the sidecar.
func (m *Manager) loadRow(row store.PluginRow) (h *Header, pack *Pack, err error) {
	defer func() {
		if r := recover(); r != nil {
			h, pack, err = nil, nil, fmt.Errorf("加载时崩溃：%v", r)
		}
		if err != nil {
			log.Printf("plugin %s: load: %v", row.PluginID, err)
		}
	}()
	src, err := m.readFile(row)
	if err != nil {
		return nil, nil, err
	}
	if f, ferr := ParseFile(src); ferr == nil {
		h = f.Header
	}
	if !row.Enabled {
		return h, nil, nil
	}
	pack, err = LoadPack(strings.TrimPrefix(src, "\uFEFF"), m.env)
	if err == nil && pack.Header.ID != row.PluginID {
		pack.Close()
		return h, nil, fmt.Errorf("文件里的 @id 是 %s，与安装记录 %s 不一致", pack.Header.ID, row.PluginID)
	}
	return h, pack, err
}

// loadInto loads id from its file without holding m.mu, then attaches the result if the entry is
// still the same install and still wants to run.
func (m *Manager) loadInto(row store.PluginRow) {
	h, pack, err := m.loadRow(row)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[row.PluginID]
	if !ok || e.row.SHA256 != row.SHA256 || !e.row.Enabled {
		if pack != nil {
			pack.Close()
		}
		return
	}
	// a pack already in use stays, unless one of its sources failed and a reload is retrying it
	if e.pack != nil && !e.hasFailedUnit() {
		pack.Close()
		return
	}
	e.header, e.err = h, ""
	if err != nil {
		e.err = err.Error()
		return
	}
	if pack != nil {
		m.activate(e, pack)
		m.rebuildIndexLocked()
	}
}

func (m *Manager) readFile(row store.PluginRow) (string, error) {
	b, err := os.ReadFile(m.file(row.PluginID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errors.New("插件文件不见了，请重新安装")
		}
		return "", fmt.Errorf("读不了插件文件：%v", err)
	}
	if len(b) > MaxSourceBytes {
		return "", errors.New("插件文件超过 1 MB")
	}
	if sha(b) != row.SHA256 {
		return "", errors.New("插件文件与安装时不一致（被改动过），请重新安装")
	}
	return string(b), nil
}

// holdPack makes pack the entry's file without running anything: the declarations are kept (the
// settings list needs them after a disable), no provider is registered.
func (m *Manager) holdPack(e *entry, pack *Pack) {
	if e.pack != nil && e.pack != pack {
		m.deactivate(e)
		e.pack.Close()
	}
	e.pack = pack
	e.units = make([]*unit, len(pack.Units))
	for i, u := range pack.Units {
		e.units[i] = &unit{src: u.Source, decls: u.Plugin, err: u.Err}
	}
	e.err = ""
}

// activate holds pack and registers one provider per source that loaded. A source that failed to load
// keeps its error and the rest of the plugin runs.
func (m *Manager) activate(e *entry, pack *Pack) { m.activateExcept(e, pack, nil) }

// activateExcept is activate, leaving out the sources in skip (source id → the plugin that already
// provides it, from LoadAll): each keeps a readable error and offers no settings.
func (m *Manager) activateExcept(e *entry, pack *Pack, skip map[string]string) {
	m.holdPack(e, pack)
	for _, un := range e.units {
		if owner, dup := skip[un.src.ID]; dup {
			un.decls = nil
			un.err = fmt.Sprintf("音源 %s 已由插件「%s」提供，这个没有载入", un.src.ID, owner)
			log.Printf("plugin %s: source %s: %s", e.row.PluginID, un.src.ID, un.err)
			continue
		}
		if un.decls == nil {
			if un.err != "" {
				log.Printf("plugin %s: source %s: %s", e.row.PluginID, un.src.ID, un.err)
			}
			continue
		}
		un.decls.Origin = e.row.Origin
		un.prov = NewProvider(un.decls)
		m.o.Registry.Replace(un.prov)
		m.registerSecrets(un.decls)
	}
}

// deactivate unregisters every source of e and stops handing out its VMs. The declarations and the
// compiled script stay, so enabling the plugin again needs no reload; Close is for when it leaves.
func (m *Manager) deactivate(e *entry) {
	for _, un := range e.units {
		if un.prov == nil {
			continue
		}
		m.o.Registry.Remove(un.src.ID)
		un.prov.Plugin().Reset()
		un.prov = nil
	}
}

// rebuildIndexLocked updates 音源 id → plugin id from the live entries. m.mu is held.
func (m *Manager) rebuildIndexLocked() {
	idx := make(map[string]string, len(m.entries))
	for id, e := range m.entries {
		for _, s := range e.row.SourcesOf() {
			if _, taken := idx[s.ID]; !taken {
				idx[s.ID] = id
			}
		}
	}
	m.bySource = idx
}

// registerSecrets hides the plugin's password settings in the log.
func (m *Manager) registerSecrets(p *Plugin) {
	if m.o.Settings == nil {
		return
	}
	vals := m.o.Settings.Values(p.ID)
	for _, s := range p.Settings {
		if s.Type == "password" {
			logsink.AddSecret(vals[s.Key])
		}
	}
}

// ---- inspect / install ----

// InspectInput is either the plugin text or an https link to it.
type InspectInput struct {
	Text   string
	URL    string
	Origin string // file | text (ignored for URL)
}

// Preview is what the install confirmation shows. The top-level fields describe the plugin; Hosts is
// the union of its sources' hosts, Caps the union of their capabilities, and Settings its sources'
// settings when it has only one (a plugin with several keeps them per source, see Sources).
type Preview struct {
	StageID        string          `json:"stageId"`
	ExpiresAt      int64           `json:"expiresAt"`
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Version        string          `json:"version"`
	Author         string          `json:"author,omitempty"`
	Homepage       string          `json:"homepage,omitempty"`
	Description    string          `json:"description,omitempty"`
	Hosts          []string        `json:"hosts"`
	Caps           provider.Caps   `json:"caps"`
	Settings       []SettingDecl   `json:"settings"`
	SHA256         string          `json:"sha256"`
	Size           int             `json:"size"`
	Origin         string          `json:"origin"`
	SourceURL      string          `json:"sourceUrl,omitempty"`
	UpdateURL      string          `json:"updateURL,omitempty"`   // @updateURL, or the link it was installed from
	DownloadURL    string          `json:"downloadURL,omitempty"` // @downloadURL, or that link
	Kind           string          `json:"kind"`                  // install | upgrade | reinstall | downgrade
	OldVersion     string          `json:"oldVersion,omitempty"`
	NewHosts       []string        `json:"newHosts"`
	Sources        []SourcePreview `json:"sources"`
	AddedSources   []SourceRef     `json:"addedSources"`
	RemovedSources []SourceRef     `json:"removedSources"`
	Takeover       []SourceRef     `json:"takeover"` // single-source plugins this install replaces
}

// SourcePreview is one 音源 of a plugin as the install confirmation shows it.
type SourcePreview struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Hosts       []string      `json:"hosts"`
	Caps        provider.Caps `json:"caps"`
	Settings    []SettingDecl `json:"settings"`
	NewHosts    []string      `json:"newHosts"`
}

// SourceRef names a 音源 (or the plugin that provides it) by id and name.
type SourceRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Inspect checks a plugin without installing it. A *ParseError is the user-facing reason.
func (m *Manager) Inspect(ctx context.Context, in InspectInput) (*Preview, error) {
	src, origin, sourceURL := in.Text, in.Origin, ""
	if strings.TrimSpace(in.URL) != "" {
		var err error
		src, err = m.fetch(ctx, strings.TrimSpace(in.URL))
		if err != nil {
			return nil, err
		}
		origin, sourceURL = OriginURL, strings.TrimSpace(in.URL)
	} else {
		origin = stagedOrigin(origin)
	}
	return m.inspect(ctx, InspectInput{Text: src, Origin: origin}, sourceURL, "")
}

// stagedOrigin keeps where a staged plugin came from: a file, the binary (builtin), or a link (set by
// the source URL); anything else was pasted text.
func stagedOrigin(origin string) string {
	if origin == OriginFile || origin == OriginBuiltin {
		return origin
	}
	return OriginText
}

// inspect is Inspect for text that is already in hand: sourceURL is kept for a plugin installed from a
// link, batch is the batch the stage belongs to ("" for a single inspection).
func (m *Manager) inspect(ctx context.Context, in InspectInput, sourceURL, batch string) (*Preview, error) {
	src, origin := in.Text, in.Origin
	switch {
	case strings.TrimSpace(sourceURL) != "":
		origin = OriginURL
	default:
		origin = stagedOrigin(origin)
	}
	src = strings.TrimPrefix(src, "\uFEFF") // the staged bytes are what gets hashed and written
	if strings.TrimSpace(src) == "" {
		return nil, perr("插件内容是空的")
	}
	select {
	case m.inspectSem <- struct{}{}:
	case <-ctx.Done():
		return nil, perr("检查插件的请求太多，稍后再试")
	}
	pack, err := func() (p *Pack, err error) {
		defer func() { <-m.inspectSem }()
		defer func() {
			if r := recover(); r != nil {
				p, err = nil, perr("加载时崩溃：%v", r)
			}
		}()
		return LoadPack(src, m.env)
	}()
	if err != nil {
		return nil, err
	}
	if err := packError(pack); err != nil {
		pack.Close()
		return nil, err
	}
	h := pack.Header
	pv := &Preview{ID: h.ID, Name: h.Name, Version: h.Version, Author: h.Author, Homepage: h.Homepage,
		Description: h.Description, Hosts: SourceHosts(pack.Sources), Caps: previewCaps(pack), Settings: previewSettings(pack),
		SHA256: pack.SHA256, Size: pack.Size, Origin: origin, SourceURL: sourceURL, Kind: "install",
		NewHosts: []string{}, Sources: []SourcePreview{}, AddedSources: []SourceRef{}, RemovedSources: []SourceRef{},
		Takeover: []SourceRef{}, UpdateURL: updateAddress(h.UpdateURL, sourceURL), DownloadURL: updateAddress(h.DownloadURL, sourceURL)}
	for _, u := range pack.Units {
		sp := SourcePreview{ID: u.ID, Name: u.Name, Description: u.Description, Hosts: u.Hosts, NewHosts: []string{}, Settings: []SettingDecl{}}
		if u.Plugin != nil {
			sp.Caps, sp.Settings = CapsOf(u.Plugin.Exports), u.Plugin.Settings
		}
		pv.Sources = append(pv.Sources, sp)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	takeover, err := m.conflictLocked(pack)
	if err != nil {
		pack.Close()
		return nil, err
	}
	for _, t := range takeover {
		pv.Takeover = append(pv.Takeover, SourceRef{ID: t.row.PluginID, Name: t.row.Name})
	}
	if e, ok := m.entries[h.ID]; ok {
		if e.feed != "" {
			pack.Close()
			return nil, ErrFeedPlugin
		}
		pv.OldVersion = e.row.Version
		switch c := CompareVersions(h.Version, e.row.Version); {
		case c > 0:
			pv.Kind = "upgrade"
		case c < 0:
			pv.Kind = "downgrade"
		default:
			pv.Kind = "reinstall"
		}
		old := map[string]store.PluginSource{}
		for _, s := range e.row.SourcesOf() {
			old[s.ID] = s
		}
		kept := map[string]bool{}
		for i := range pv.Sources {
			sp := &pv.Sources[i]
			kept[sp.ID] = true
			if o, ok := old[sp.ID]; ok {
				sp.NewHosts = missingHosts(sp.Hosts, o.Hosts)
			} else {
				sp.NewHosts = append([]string{}, sp.Hosts...)
				pv.AddedSources = append(pv.AddedSources, SourceRef{ID: sp.ID, Name: sp.Name})
			}
			pv.NewHosts = append(pv.NewHosts, sp.NewHosts...)
		}
		for _, s := range old {
			if !kept[s.ID] {
				pv.RemovedSources = append(pv.RemovedSources, SourceRef{ID: s.ID, Name: s.Name})
			}
		}
	} else {
		for i := range pv.Sources {
			pv.Sources[i].NewHosts = append([]string{}, pv.Sources[i].Hosts...)
			pv.AddedSources = append(pv.AddedSources, SourceRef{ID: pv.Sources[i].ID, Name: pv.Sources[i].Name})
			pv.NewHosts = append(pv.NewHosts, pv.Sources[i].NewHosts...)
		}
	}
	now := time.Now()
	st := &stage{id: randomID(), pack: pack, src: src, origin: origin, sourceURL: sourceURL,
		stagedAt: now, expires: now.Add(StageTTL), batch: batch}
	if err := m.pruneStagesLocked(batch); err != nil {
		pack.Close()
		return nil, err
	}
	m.stages[st.id] = st
	pv.StageID, pv.ExpiresAt = st.id, st.expires.UnixMilli()
	return pv, nil
}

// packError is why a pack with no working source cannot be installed, else nil: a plugin that cannot
// run any of its sources is refused as a whole (as a single-source plugin always was).
func packError(pack *Pack) error {
	for _, u := range pack.Units {
		if u.Plugin != nil {
			return nil
		}
	}
	if len(pack.Units) == 0 {
		return perr("插件没有任何音源")
	}
	return &ParseError{Msg: pack.Units[0].Err}
}

// previewCaps is the union of what the plugin's sources can do.
func previewCaps(pack *Pack) provider.Caps {
	var out provider.Caps
	for _, u := range pack.Units {
		if u.Plugin == nil {
			continue
		}
		out = mergeCaps(out, CapsOf(u.Plugin.Exports))
	}
	return out
}

// previewSettings is a single-source plugin's settings; a plugin with several keeps them per source.
func previewSettings(pack *Pack) []SettingDecl {
	if len(pack.Units) == 1 && pack.Units[0].Plugin != nil {
		return pack.Units[0].Plugin.Settings
	}
	return []SettingDecl{}
}

// conflictLocked is the sources a plugin about to be installed may not take, plus the single-source
// plugins it takes over. m.mu is held.
func (m *Manager) conflictLocked(pack *Pack) (takeover []*entry, err error) {
	m.rebuildIndexLocked()
	for _, u := range pack.Units {
		owner, taken := m.bySource[u.ID]
		if !taken || owner == pack.Header.ID {
			continue
		}
		e := m.entries[owner]
		// 接管: an @api 1 plugin installed on its own. The new plugin provides its source id, so its
		// settings and ot.store stay in use.
		if e != nil && e.feed == "" && e.row.API == APIVersion && owner == u.ID {
			takeover = append(takeover, e)
			continue
		}
		name := owner
		if e != nil {
			name = e.row.Name
		}
		return nil, perr("音源 %s 已由插件「%s」提供", u.ID, name)
	}
	return takeover, nil
}

// missingHosts is what of have is not in old, in order.
func missingHosts(have, old []string) []string {
	out := []string{}
	for _, h := range have {
		if !slices.Contains(old, h) {
			out = append(out, h)
		}
	}
	return out
}

// pruneStagesLocked drops expired stages and keeps the caps. Single inspections (install by hand, an
// AI tool, an upgrade check) are capped at maxStages, oldest first: they are disposable, nobody is
// looking at them. A batch (the setup importer) is never dropped to make room for anything: it is
// waiting for the user to confirm it. starting (non-empty) is the batch about to be staged: it is
// refused with ErrTooManyBatches when MaxBatches are already waiting.
func (m *Manager) pruneStagesLocked(starting string) error {
	now := time.Now()
	singles := 0
	batches := map[string]bool{}
	for id, st := range m.stages {
		if now.After(st.expires) {
			st.pack.Close()
			delete(m.stages, id)
			continue
		}
		if st.batch != "" {
			batches[st.batch] = true
			continue
		}
		singles++
	}
	for singles >= maxStages {
		oldest := m.oldestSingleLocked()
		if oldest == nil {
			break
		}
		oldest.pack.Close()
		delete(m.stages, oldest.id)
		singles--
	}
	if starting == "" || len(batches) < MaxBatches {
		return nil
	}
	return ErrTooManyBatches
}

// oldestSingleLocked is the oldest single-inspection stage, or nil.
func (m *Manager) oldestSingleLocked() *stage {
	var oldest *stage
	for _, st := range m.stages {
		if st.batch != "" {
			continue
		}
		if oldest == nil || st.stagedAt.Before(oldest.stagedAt) {
			oldest = st
		}
	}
	return oldest
}

// batchesLocked counts the batches that have a stage waiting.
func (m *Manager) batchesLocked() int {
	seen := map[string]bool{}
	for _, st := range m.stages {
		if st.batch != "" {
			seen[st.batch] = true
		}
	}
	return len(seen)
}

// ErrTooManyBatches: as many imports as the sidecar keeps are already waiting to be confirmed.
var ErrTooManyBatches = &ParseError{Msg: "还有几次导入没有确认，先确认或等它们过期（10 分钟）再来"}

// Sweep drops the stages that expired (with their loaded plugins), and returns how many went.
func (m *Manager) Sweep() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.stages)
	m.pruneStagesLocked("")
	return before - len(m.stages)
}

// BatchInspectInput is one plugin of a batch: its text and where it came from. SourceURL, when set, is
// the link it was downloaded from (it becomes the plugin's update address when the header has none).
type BatchInspectInput struct {
	Text      string
	Origin    string
	SourceURL string
}

// StagedPluginID is the plugin id a pending stage would install.
func (m *Manager) StagedPluginID(stageID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.stages[stageID]
	if !ok || time.Now().After(st.expires) {
		return "", false
	}
	return st.pack.Header.ID, true
}

// InspectBatch checks several plugins as one batch (the setup importer) and returns the batch's id.
// Every plugin is checked even when another one fails, and each result is either a preview or the
// reason it was refused, in input order. The stages belong to one batch: they are kept apart from
// single inspections and never crowd each other out, and a stage of the batch stays installable until
// it is used or expires. When MaxBatches are already waiting for confirmation, nothing is checked and
// every result carries ErrTooManyBatches (the caller shows one readable reason; the id is "").
func (m *Manager) InspectBatch(ctx context.Context, in []BatchInspectInput) (string, []*Preview, []error) {
	pvs, errs := make([]*Preview, len(in)), make([]error, len(in))
	if len(in) == 0 {
		return "", pvs, errs
	}
	m.mu.Lock()
	err := m.pruneStagesLocked("") // expired stages first: they may free a batch slot
	if err == nil && m.batchesLocked() >= MaxBatches {
		err = ErrTooManyBatches
	}
	m.mu.Unlock()
	if err != nil {
		for i := range errs {
			errs[i] = err
		}
		return "", pvs, errs
	}
	batch := randomID()
	var wg sync.WaitGroup
	for i := range in {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pvs[i], errs[i] = m.inspect(ctx, InspectInput{Text: in[i].Text, Origin: in[i].Origin}, in[i].SourceURL, batch)
		}(i)
	}
	wg.Wait()
	return batch, pvs, errs
}

// InBatch is true when stageID is a stage of the given batch (the setup import may only install its
// own stages: a stage of another check is not something the confirmation showed).
func (m *Manager) InBatch(stageID, batch string) bool {
	if stageID == "" || batch == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.stages[stageID]
	return ok && st.batch == batch && !time.Now().After(st.expires)
}

// ErrStageGone: the stage expired or was already used.
var ErrStageGone = &ParseError{Msg: "检查结果已过期或已经用过，请重新检查后再安装"}

// Install installs exactly the bytes a stage checked. by is who confirmed (see store actors).
func (m *Manager) Install(stageID, by string) (*Info, error) {
	m.mu.Lock()
	st, ok := m.stages[stageID]
	if ok {
		delete(m.stages, stageID)
	}
	if !ok || time.Now().After(st.expires) {
		m.mu.Unlock()
		if ok {
			st.pack.Close()
		}
		return nil, ErrStageGone
	}
	pack := st.pack
	id := pack.Header.ID
	tmp := m.file(id) + ".tmp"
	// Every early return before the new pack is attached to the entry leaves the file and the
	// registry as they were: the tmp goes, the staged VM is closed.
	installed := false
	defer func() {
		if !installed {
			_ = os.Remove(tmp)
			pack.Close()
		}
	}()
	if err := os.MkdirAll(m.o.Dir, 0o700); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	// tmp file, then the row, then the rename: a failed database write leaves the old file and row
	// matching each other.
	if err := os.WriteFile(tmp, []byte(st.src), 0o600); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := m.feedGuardLocked(id); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	// the state may have changed since the check: another install, a subscription reload
	takeover, err := m.conflictLocked(pack)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	// A source is new only when this machine had no such id before: one that a taken-over plugin
	// already provided keeps the user's switch and order.
	known := make(map[string]bool, len(m.bySource))
	// Installed rows count even while their plugin is disabled (such a source is not in bySource):
	// an upgrade of a disabled plugin must not treat its sources as new and switch them back on.
	for _, e := range m.entries {
		for _, s := range e.row.SourcesOf() {
			known[s.ID] = true
		}
	}
	for sid := range m.bySource {
		known[sid] = true
	}
	prev, existed := m.entries[id], false
	var before []store.PluginSource
	if prev != nil {
		existed = true
		before = prev.row.SourcesOf()
	}
	sources := make([]store.PluginSource, len(pack.Sources))
	for i, s := range pack.Sources {
		sources[i] = store.PluginSource{ID: s.ID, Name: s.Name, Hosts: s.Hosts}
	}
	gone := make([]string, 0, len(takeover))
	for _, old := range takeover {
		gone = append(gone, old.row.PluginID)
	}
	// The new row and the removal of the plugins it takes over are one transaction: a failure here
	// leaves both the table and the registry as they were.
	row, err := m.o.DB.SavePluginTakingOver(store.PluginRow{PluginID: id, Name: pack.Header.Name, Version: pack.Header.Version,
		API: pack.Header.API, Hosts: SourceHosts(pack.Sources), Sources: sources, SHA256: pack.SHA256,
		Origin: st.origin, SourceURL: st.sourceURL,
		UpdateURL: updateAddress(pack.Header.UpdateURL, st.sourceURL), DownloadURL: updateAddress(pack.Header.DownloadURL, st.sourceURL)}, by, gone)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := os.Rename(tmp, m.file(id)); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	// 接管: these single-source plugins are now provided by this one. Their settings and ot.store stay
	// (the source ids do not change); the rows are already gone, the files go now.
	for _, old := range takeover {
		m.takeOverLocked(old, by)
	}
	e := m.entries[id]
	if e == nil {
		e = &entry{}
		m.entries[id] = e
	}
	e.row = row
	h := pack.Header
	e.header = &h
	if row.Enabled {
		m.activate(e, pack)
	} else {
		m.holdPack(e, pack)
	}
	m.rebuildIndexLocked()
	info := m.infoLocked(e)
	// an upgrade may drop a source: its provider is gone now, and so are its store and settings
	if existed {
		now := map[string]bool{}
		for _, s := range sources {
			now[s.ID] = true
		}
		for _, s := range before {
			if !now[s.ID] {
				m.clearSourceLocked(s.ID)
			}
		}
	}
	installed = true
	m.mu.Unlock()
	log.Printf("plugin %s: installed %s (%s) by %s", id, row.Version, st.origin, by)
	added := make([]string, 0, len(sources))
	for _, s := range sources {
		if !known[s.ID] {
			added = append(added, s.ID)
		}
	}
	for _, sid := range added { // 装好默认启用, per 音源
		if m.o.OnInstalled != nil {
			m.o.OnInstalled(sid)
		}
	}
	return info, nil
}

// takeOverLocked removes an @api 1 plugin whose id the new plugin now provides as a source: its row
// was already soft-deleted by SavePluginTakingOver; the file and the running provider go now. Its
// settings and ot.store stay in use under the same source id.
func (m *Manager) takeOverLocked(old *entry, by string) {
	id := old.row.PluginID
	m.deactivate(old)
	if old.pack != nil {
		old.pack.Close()
	}
	delete(m.entries, id)
	if err := os.Remove(m.file(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("plugin %s: remove file: %v", id, err)
	}
	log.Printf("plugin %s: taken over by another plugin, by %s", id, by)
}

// clearSourceLocked removes what belonged to a source nothing provides any more: its ot.store and its
// settings. The user's platform order and playlists keep the id (it may come back).
func (m *Manager) clearSourceLocked(id string) {
	if err := m.o.DB.PluginKVDeletePrefix("plugin:" + id + ":"); err != nil {
		log.Printf("source %s: clear store: %v", id, err)
	}
	if m.o.Settings != nil {
		if err := m.o.Settings.Replace(id, nil); err != nil {
			log.Printf("source %s: clear settings: %v", id, err)
		}
	}
}

// mergeCaps is the union of a plugin's sources' capabilities.
func mergeCaps(a, b provider.Caps) provider.Caps {
	return provider.Caps{
		Search: a.Search || b.Search, Toplist: a.Toplist || b.Toplist, Lyrics: a.Lyrics || b.Lyrics,
		URL: a.URL || b.URL, Download: a.Download || b.Download, Playlist: a.Playlist || b.Playlist,
		PlaylistSearch: a.PlaylistSearch || b.PlaylistSearch, PlaylistCategory: a.PlaylistCategory || b.PlaylistCategory,
		Album: a.Album || b.Album,
	}
}

// updateAddress is where a plugin's new versions are published: what its header says (@updateURL /
// @downloadURL), else the link it was installed from (a file or pasted code has neither). Only
// stored for now; nothing fetches it yet (PLUGIN-SPEC §2, @updateURL).
func updateAddress(header, sourceURL string) string {
	if header != "" {
		return header
	}
	return sourceURL
}

// FetchPlugin downloads a plugin file (or a plugin manifest) from an https link with the rules of
// Inspect's URL form: ≤ 1 MB, 10 s, ≤ 3 redirects, never this machine or the LAN. The settings importer
// uses it for the links a manifest names and for an input that is a link itself.
func (m *Manager) FetchPlugin(ctx context.Context, raw string) (string, error) {
	return m.fetch(ctx, raw)
}

// SetFetchClient replaces the client the fetches use (nil = the guarded default). For tests and the
// hidden loopback flag; it does not change the rules around the client (https, limit, redirects).
func (m *Manager) SetFetchClient(c *http.Client) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.o.Fetch = c
}

// FetchFile downloads whatever an https link leads to, up to limit bytes: a plugin (MaxSourceBytes) or,
// with MaxZipBytes, a zip of the whole import. what names the thing in the message ("插件", "压缩包").
// The other rules are FetchPlugin's (10 s, ≤ 3 redirects, never this machine or the LAN).
func (m *Manager) FetchFile(ctx context.Context, raw string, limit int, what string) (string, error) {
	return m.fetchLimit(ctx, raw, limit, what)
}

// Fetched is one link of a manifest, downloaded or not.
type Fetched struct {
	Text string
	Err  error
}

// FetchMany downloads the links of one manifest: at most manifestDownloads at once, all of them within
// manifestTimeout. The result is in input order, one per link: an error is that link's own (it is
// reported as a skipped item), the others are not affected. The returned slice is never shorter than
// links, and each entry is filled in whatever happens.
func (m *Manager) FetchMany(ctx context.Context, links []string, limit int, what string) []Fetched {
	out := make([]Fetched, len(links))
	if len(links) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, manifestTimeout)
	defer cancel()
	sem := make(chan struct{}, manifestDownloads)
	var wg sync.WaitGroup
	for i, link := range links {
		wg.Add(1)
		go func(i int, link string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				out[i].Err = perr("下载太慢，这次导入超时了（%d 秒），稍后再试", int(manifestTimeout/time.Second))
				return
			}
			text, err := m.fetchLimit(ctx, link, limit, what)
			if err != nil && ctx.Err() != nil {
				err = perr("下载太慢，这次导入超时了（%d 秒），稍后再试", int(manifestTimeout/time.Second))
			}
			out[i] = Fetched{Text: text, Err: err}
		}(i, link)
	}
	wg.Wait()
	return out
}

// fetch downloads a plugin (≤ 1 MB) from an https link.
func (m *Manager) fetch(ctx context.Context, raw string) (string, error) {
	return m.fetchLimit(ctx, raw, MaxSourceBytes, "插件文件")
}

// fetchLimit downloads from an https link (≤ limit bytes, 10 s, ≤ 3 redirects, never this machine or
// the LAN).
func (m *Manager) fetchLimit(ctx context.Context, raw string, limit int, what string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || !LinkAllowed(u) {
		return "", perr("链接必须是 https 地址")
	}
	client := m.o.Fetch
	if client == nil {
		client = netguard.Client(fetchTimeout)
	}
	c := *client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= fetchRedirect {
			return errors.New("跳转太多次")
		}
		if !LinkAllowed(req.URL) {
			return errors.New("跳转到了非 https 地址")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", perr("链接不合格")
	}
	req.Header.Set("User-Agent", "OpenTone/"+m.o.AppVersion)
	resp, err := c.Do(req)
	if err != nil {
		if netguard.IsBlocked(err) {
			return "", perr("链接指向本机或内网地址，不允许")
		}
		return "", perr("下载%s失败：%v", what, errors.Unwrap(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", perr("下载%s失败：HTTP %d", what, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return "", perr("下载%s失败：%v", what, err)
	}
	if len(b) > limit {
		return "", perr("%s超过 %d MB", what, max(1, limit>>20))
	}
	return string(b), nil
}

// ---- enable / uninstall / reload ----

// ErrNotInstalled: no plugin with that id.
var ErrNotInstalled = errors.New("没有安装这个音源插件")

// SetEnabled turns a plugin on (load and register) or off (unregister, stop running it).
func (m *Manager) SetEnabled(id string, enabled bool, by string) (*Info, error) {
	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return nil, ErrNotInstalled
	}
	if e.feed != "" {
		m.mu.Unlock()
		return nil, ErrFeedPlugin
	}
	if _, err := m.o.DB.SetPluginEnabled(id, enabled, by); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	e.row.Enabled = enabled
	if !enabled {
		m.deactivate(e)
	}
	needLoad, row := false, e.row
	if enabled {
		if e.pack != nil {
			m.activate(e, e.pack) // what this run already loaded: no need to read the file again
		} else {
			needLoad = true
		}
	}
	m.mu.Unlock()
	log.Printf("plugin %s: enabled=%v by %s", id, enabled, by)
	if needLoad {
		m.loadInto(row)
	}
	return m.getOr(id)
}

func (m *Manager) getOr(id string) (*Info, error) {
	if in, ok := m.Get(id); ok {
		return in, nil
	}
	return nil, ErrNotInstalled
}

// Uninstall soft-deletes the row, removes the file and clears the plugin's store and settings.
func (m *Manager) Uninstall(id, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return ErrNotInstalled
	}
	if e.feed != "" {
		return ErrFeedPlugin
	}
	if _, err := m.o.DB.SoftDeletePlugin(id, by); err != nil {
		return err
	}
	m.deactivate(e)
	if e.pack != nil {
		e.pack.Close()
	}
	sources := e.row.SourcesOf()
	delete(m.entries, id)
	m.rebuildIndexLocked()
	if err := os.Remove(m.file(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("plugin %s: remove file: %v", id, err)
	}
	for _, s := range sources {
		m.clearSourceLocked(s.ID) // every 音源 it provided goes with it
	}
	log.Printf("plugin %s: uninstalled by %s", id, by)
	return nil
}

// Reload drops the VM pool and the breaker, or retries loading a plugin that failed.
func (m *Manager) Reload(id string) (*Info, error) {
	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return nil, ErrNotInstalled
	}
	retry, row := false, e.row
	for _, un := range e.units {
		if un.prov == nil {
			continue
		}
		un.prov.Plugin().Reset()
		un.prov.ResetBreaker()
	}
	// a source that failed to load gets another try too (its VM pool is rebuilt with the whole file)
	if e.row.Enabled && (e.pack == nil || e.hasFailedUnit()) {
		retry = true
	}
	m.mu.Unlock()
	if retry {
		m.loadInto(row)
	}
	return m.getOr(id)
}

// hasFailedUnit is true when some source of e did not load.
func (e *entry) hasFailedUnit() bool {
	for _, un := range e.units {
		if un.decls == nil {
			return true
		}
	}
	return false
}

// unitOf is the source sid of e, or nil when e does not provide it (or is not loaded).
func (e *entry) unitOf(sid string) *unit {
	for _, un := range e.units {
		if un.src.ID == sid {
			return un
		}
	}
	return nil
}

// ---- listing ----

// SettingView is one declared setting and whether it has a value (never the value of a password).
type SettingView struct {
	SettingDecl
	Set   bool    `json:"set"`
	Value *string `json:"value,omitempty"`
}

// Info is one installed plugin as the UI and the tools see it.
type Info struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Author      string         `json:"author,omitempty"`
	Homepage    string         `json:"homepage,omitempty"`
	Description string         `json:"description,omitempty"`
	Hosts       []string       `json:"hosts"`
	Caps        *provider.Caps `json:"caps,omitempty"`
	Enabled     bool           `json:"enabled"`
	Running     bool           `json:"running"`
	Error       string         `json:"error,omitempty"`
	Origin      string         `json:"origin"`
	SourceURL   string         `json:"sourceUrl,omitempty"`
	UpdateURL   string         `json:"updateURL,omitempty"`
	DownloadURL string         `json:"downloadURL,omitempty"`
	SHA256      string         `json:"sha256"`
	InstalledAt int64          `json:"installedAt"`
	UpdatedAt   int64          `json:"updatedAt"`
	CreatedBy   string         `json:"createdBy"`
	UpdatedBy   string         `json:"updatedBy"`
	Settings    []SettingView  `json:"settings"`
	Stuck       int            `json:"stuck,omitempty"`
	Feed        string         `json:"feed,omitempty"` // the subscription it came from (an id, not the address)
	Sources     []SourceInfo   `json:"sources"`        // what it provides; one entry for an @api 1 plugin
}

// SourceInfo is one 音源 of an installed plugin.
type SourceInfo struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Hosts       []string       `json:"hosts"`
	Caps        *provider.Caps `json:"caps,omitempty"`
	Running     bool           `json:"running"`
	Error       string         `json:"error,omitempty"`
	Settings    []SettingView  `json:"settings"`
	Stuck       int            `json:"stuck,omitempty"`
}

func (m *Manager) infoLocked(e *entry) *Info {
	in := &Info{ID: e.row.PluginID, Name: e.row.Name, Version: e.row.Version, Hosts: e.row.Hosts,
		Enabled: e.row.Enabled, Error: e.err, Origin: e.row.Origin, SourceURL: e.row.SourceURL,
		UpdateURL: e.row.UpdateURL, DownloadURL: e.row.DownloadURL,
		SHA256: e.row.SHA256, InstalledAt: e.row.InstalledAt, UpdatedAt: e.row.UpdatedAt, CreatedBy: e.row.CreatedBy,
		UpdatedBy: e.row.UpdatedBy, Settings: []SettingView{}, Sources: []SourceInfo{}}
	if e.header != nil {
		in.Author, in.Homepage, in.Description = e.header.Author, e.header.Homepage, e.header.Description
	}
	if len(e.units) == 0 {
		// not loaded in this run: what the row says it provides, without capabilities or settings
		for _, s := range e.row.SourcesOf() {
			in.Sources = append(in.Sources, SourceInfo{ID: s.ID, Name: s.Name, Hosts: s.Hosts, Settings: []SettingView{}})
		}
		in.Feed = e.feed
		return in
	}
	var caps provider.Caps
	haveCaps := false
	for _, un := range e.units {
		si := SourceInfo{ID: un.src.ID, Name: un.src.Name, Description: un.src.Description, Hosts: un.src.Hosts,
			Error: un.err, Settings: []SettingView{}}
		if un.decls != nil {
			c := CapsOf(un.decls.Exports)
			si.Caps = &c
			si.Settings = m.settingViews(un.decls, false)
			caps = mergeCaps(caps, c)
			haveCaps = true
		}
		if un.prov != nil {
			si.Running = true
			si.Stuck = un.prov.Plugin().Stuck()
			in.Running = true
			in.Stuck += si.Stuck
		}
		in.Sources = append(in.Sources, si)
	}
	if haveCaps {
		in.Caps = &caps
	}
	if len(e.units) == 1 {
		in.Settings = in.Sources[0].Settings
	}
	in.Feed = e.feed
	return in
}

func (m *Manager) settingViews(p *Plugin, withValues bool) []SettingView {
	vals := map[string]string{}
	if m.o.Settings != nil {
		vals = m.o.Settings.Values(p.ID)
	}
	out := make([]SettingView, 0, len(p.Settings))
	for _, d := range p.Settings {
		v, set := vals[d.Key]
		sv := SettingView{SettingDecl: d, Set: set}
		if withValues && set && d.Type != "password" {
			vv := v
			sv.Value = &vv
		}
		out = append(out, sv)
	}
	return out
}

// List is every installed plugin, in install order.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, *m.infoLocked(e))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InstalledAt != out[j].InstalledAt {
			return out[i].InstalledAt < out[j].InstalledAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get is one installed plugin.
func (m *Manager) Get(id string) (*Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, false
	}
	return m.infoLocked(e), true
}

// ---- settings ----

// ErrNoDecls: the plugin has not been loaded in this run (disabled at start-up), so its settings are unknown.
var ErrNoDecls = &ParseError{Msg: "这个插件没有在运行，启用后才能设置"}

// ErrMultiSourceSettings: a plugin with several sources keeps every source's settings separately.
var ErrMultiSourceSettings = &ParseError{Msg: "这个插件有多个音源，请按音源设置（/api/plugins/{id}/sources/{sid}/settings）"}

// Settings returns the declared settings with values (password values are never returned). A plugin
// with several sources has no settings of its own: use SourceSettings.
func (m *Manager) Settings(id string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, ErrNotInstalled
	}
	srcs := e.row.SourcesOf()
	if len(srcs) > 1 {
		return nil, ErrMultiSourceSettings
	}
	return m.sourceSettingsLocked(e, srcs[0].ID)
}

// SourceSettings is the settings of one source of a plugin.
func (m *Manager) SourceSettings(id, sid string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, ErrNotInstalled
	}
	if !slices.ContainsFunc(e.row.SourcesOf(), func(s store.PluginSource) bool { return s.ID == sid }) {
		return nil, perr("这个插件没有音源 %q", sid)
	}
	return m.sourceSettingsLocked(e, sid)
}

func (m *Manager) sourceSettingsLocked(e *entry, sid string) ([]SettingView, error) {
	un := e.unitOf(sid)
	if un == nil || un.decls == nil {
		return nil, ErrNoDecls
	}
	return m.settingViews(un.decls, true), nil
}

// PutSettings changes values: a nil value keeps the current one, "" clears it.
func (m *Manager) PutSettings(id string, values map[string]*string) ([]SettingView, error) {
	return m.putSourceSettings(id, "", values)
}

// PutSourceSettings is PutSettings for one source of a plugin with several.
func (m *Manager) PutSourceSettings(id, sid string, values map[string]*string) ([]SettingView, error) {
	return m.putSourceSettings(id, sid, values)
}

func (m *Manager) putSourceSettings(id, sid string, values map[string]*string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, ErrNotInstalled
	}
	srcs := e.row.SourcesOf()
	if sid == "" {
		if len(srcs) > 1 {
			return nil, ErrMultiSourceSettings
		}
		sid = srcs[0].ID
	} else if !slices.ContainsFunc(srcs, func(s store.PluginSource) bool { return s.ID == sid }) {
		return nil, perr("这个插件没有音源 %q", sid)
	}
	un := e.unitOf(sid)
	if un == nil || un.decls == nil {
		return nil, ErrNoDecls
	}
	if m.o.Settings == nil {
		return nil, errors.New("settings unavailable")
	}
	decl := map[string]SettingDecl{}
	for _, d := range un.decls.Settings {
		decl[d.Key] = d
	}
	next := m.o.Settings.Values(sid)
	for k, v := range values {
		d, ok := decl[k]
		if !ok {
			return nil, perr("没有设置项 %q", k)
		}
		if v == nil {
			continue
		}
		if *v == "" {
			delete(next, k)
			continue
		}
		if len(*v) > 8192 || containsAny(*v, "\x00") {
			return nil, perr("设置项 %s 的值太长或不合格", d.Label)
		}
		switch d.Type {
		case "switch":
			if *v != "true" && *v != "false" {
				return nil, perr("设置项 %s 只能是 true 或 false", d.Label)
			}
		case "select":
			okv := false
			for _, o := range d.Options {
				okv = okv || o == *v
			}
			if !okv {
				return nil, perr("设置项 %s 的值不在选项里", d.Label)
			}
		case "password":
			logsink.AddSecret(*v)
		}
		next[k] = *v
	}
	if err := m.o.Settings.Replace(sid, next); err != nil {
		return nil, err
	}
	return m.settingViews(un.decls, true), nil
}

// Close stops every plugin (sidecar shutdown).
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.pack != nil {
			e.pack.Close()
		}
		if e.feed != "" {
			// a subscription's plugin leaves no store behind when the app closes (the user's settings stay)
			for _, s := range e.row.SourcesOf() {
				m.clearStore(s.ID)
			}
		}
	}
	for id, st := range m.stages {
		st.pack.Close()
		delete(m.stages, id)
	}
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
