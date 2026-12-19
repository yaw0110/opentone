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
	OriginBuiltin = "builtin" // carried in the binary (Builtins), confirmed by the user like any import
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
	stages  map[string]*stage
	// inspectSem bounds concurrent inspections (each runs plugin code in a fresh VM).
	inspectSem chan struct{}
}

type entry struct {
	row    store.PluginRow
	header *Header   // static header read from the file (nil when unreadable)
	prov   *Provider // nil when disabled or failed to load
	decls  *Plugin   // last loaded plugin, kept for its declarations (settings, caps) after disabling
	err    string    // load error
	feed   string    // the subscription it came from ("" = installed); a feed plugin lives in memory only
}

type stage struct {
	id        string
	plugin    *Plugin
	src       string
	origin    string
	sourceURL string
	stagedAt  time.Time
	expires   time.Time
	batch     string // the batch that staged it ("" = staged on its own); see InspectBatch
}

// NewManager builds the manager; call LoadAll to load what is installed.
func NewManager(o ManagerOptions) *Manager {
	m := &Manager{o: o, entries: map[string]*entry{}, stages: map[string]*stage{}, inspectSem: make(chan struct{}, maxInspect)}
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
	for _, row := range rows {
		e := &entry{row: row}
		m.open(e)
		m.mu.Lock()
		m.entries[row.PluginID] = e
		m.mu.Unlock()
	}
	return nil
}

// open reads the header and, when enabled, loads and registers the plugin. Caller owns e and holds
// no lock (LoadAll, before e is shared).
func (m *Manager) open(e *entry) {
	h, p, err := m.loadRow(e.row)
	e.header, e.err = h, ""
	if err != nil {
		e.err = err.Error()
		return
	}
	if p != nil {
		m.activate(e, p)
	}
}

// loadRow reads the file of row and, when row is enabled, runs the plugin. It touches no manager state,
// so callers run it without m.mu: loading executes plugin code. A plugin that panics while loading is
// an error, never a crash of the sidecar.
func (m *Manager) loadRow(row store.PluginRow) (h *Header, p *Plugin, err error) {
	defer func() {
		if r := recover(); r != nil {
			h, p, err = nil, nil, fmt.Errorf("加载时崩溃：%v", r)
		}
		if err != nil {
			log.Printf("plugin %s: load: %v", row.PluginID, err)
		}
	}()
	src, err := m.readFile(row)
	if err != nil {
		return nil, nil, err
	}
	if hh, err := ParseHeader(src); err == nil {
		h = hh
	}
	if !row.Enabled {
		return h, nil, nil
	}
	p, err = Load(strings.TrimPrefix(src, "\uFEFF"), m.env)
	if err == nil && p.ID != row.PluginID {
		p.Close()
		return h, nil, fmt.Errorf("文件里的 @id 是 %s，与安装记录 %s 不一致", p.ID, row.PluginID)
	}
	return h, p, err
}

// loadInto loads id from its file without holding m.mu, then attaches the result if the entry is
// still the same install and still wants to run.
func (m *Manager) loadInto(row store.PluginRow) {
	h, p, err := m.loadRow(row)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[row.PluginID]
	if !ok || e.row.SHA256 != row.SHA256 || !e.row.Enabled || e.prov != nil {
		if p != nil {
			p.Close()
		}
		return
	}
	e.header, e.err = h, ""
	if err != nil {
		e.err = err.Error()
		return
	}
	if p != nil {
		m.activate(e, p)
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

func (m *Manager) activate(e *entry, p *Plugin) {
	if e.prov != nil {
		e.prov.Plugin().Close()
	}
	e.prov = NewProvider(p)
	e.decls = p
	m.o.Registry.Replace(e.prov)
	m.registerSecrets(p)
}

func (m *Manager) deactivate(e *entry) {
	if e.prov == nil {
		return
	}
	m.o.Registry.Remove(e.row.PluginID)
	e.prov.Plugin().Close()
	e.prov = nil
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

// Preview is what the install confirmation shows.
type Preview struct {
	StageID     string        `json:"stageId"`
	ExpiresAt   int64         `json:"expiresAt"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Author      string        `json:"author,omitempty"`
	Homepage    string        `json:"homepage,omitempty"`
	Description string        `json:"description,omitempty"`
	Hosts       []string      `json:"hosts"`
	Caps        provider.Caps `json:"caps"`
	Settings    []SettingDecl `json:"settings"`
	SHA256      string        `json:"sha256"`
	Size        int           `json:"size"`
	Origin      string        `json:"origin"`
	SourceURL   string        `json:"sourceUrl,omitempty"`
	UpdateURL   string        `json:"updateURL,omitempty"`   // @updateURL, or the link it was installed from
	DownloadURL string        `json:"downloadURL,omitempty"` // @downloadURL, or that link
	Kind        string        `json:"kind"`                  // install | upgrade | reinstall | downgrade
	OldVersion  string        `json:"oldVersion,omitempty"`
	NewHosts    []string      `json:"newHosts"`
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
	p, err := func() (p *Plugin, err error) {
		defer func() { <-m.inspectSem }()
		defer func() {
			if r := recover(); r != nil {
				p, err = nil, perr("加载时崩溃：%v", r)
			}
		}()
		return Load(src, m.env)
	}()
	if err != nil {
		return nil, err
	}
	pv := &Preview{ID: p.ID, Name: p.Name, Version: p.Version, Author: p.Author, Homepage: p.Homepage,
		Description: p.Description, Hosts: p.Hosts, Caps: CapsOf(p.Exports), Settings: p.Settings, SHA256: p.SHA256,
		Size: p.Size, Origin: origin, SourceURL: sourceURL, Kind: "install", NewHosts: []string{},
		UpdateURL: updateAddress(p.UpdateURL, sourceURL), DownloadURL: updateAddress(p.DownloadURL, sourceURL)}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[p.ID]; ok {
		if e.feed != "" {
			p.Close()
			return nil, ErrFeedPlugin
		}
		pv.OldVersion = e.row.Version
		switch c := CompareVersions(p.Version, e.row.Version); {
		case c > 0:
			pv.Kind = "upgrade"
		case c < 0:
			pv.Kind = "downgrade"
		default:
			pv.Kind = "reinstall"
		}
		old := map[string]bool{}
		for _, h := range e.row.Hosts {
			old[h] = true
		}
		for _, h := range p.Hosts {
			if !old[h] {
				pv.NewHosts = append(pv.NewHosts, h)
			}
		}
	} else {
		pv.NewHosts = append(pv.NewHosts, p.Hosts...)
	}
	now := time.Now()
	st := &stage{id: randomID(), plugin: p, src: src, origin: origin, sourceURL: sourceURL,
		stagedAt: now, expires: now.Add(StageTTL), batch: batch}
	if err := m.pruneStagesLocked(batch); err != nil {
		p.Close()
		return nil, err
	}
	m.stages[st.id] = st
	pv.StageID, pv.ExpiresAt = st.id, st.expires.UnixMilli()
	return pv, nil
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
			st.plugin.Close()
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
		oldest.plugin.Close()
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
	return st.plugin.ID, true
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
			st.plugin.Close()
		}
		return nil, ErrStageGone
	}
	id := st.plugin.ID
	if err := os.MkdirAll(m.o.Dir, 0o700); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	// tmp file, then the row, then the rename: a failed database write leaves the old file and row
	// matching each other.
	tmp := m.file(id) + ".tmp"
	if err := os.WriteFile(tmp, []byte(st.src), 0o600); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := m.feedGuardLocked(id); err != nil {
		m.mu.Unlock()
		st.plugin.Close()
		return nil, err
	}
	_, existed := m.entries[id]
	row, err := m.o.DB.SavePlugin(store.PluginRow{PluginID: id, Name: st.plugin.Name, Version: st.plugin.Version,
		API: st.plugin.API, Hosts: st.plugin.Hosts, SHA256: st.plugin.SHA256, Origin: st.origin, SourceURL: st.sourceURL,
		UpdateURL: updateAddress(st.plugin.UpdateURL, st.sourceURL), DownloadURL: updateAddress(st.plugin.DownloadURL, st.sourceURL)}, by)
	if err != nil {
		_ = os.Remove(tmp)
		m.mu.Unlock()
		return nil, err
	}
	if err := os.Rename(tmp, m.file(id)); err != nil {
		_ = os.Remove(tmp)
		m.mu.Unlock()
		return nil, err
	}
	e := m.entries[id]
	if e == nil {
		e = &entry{}
		m.entries[id] = e
	}
	e.row, e.err = row, ""
	h := st.plugin.Header
	e.header = &h
	if row.Enabled {
		m.activate(e, st.plugin)
	} else {
		if e.decls != nil && e.decls != st.plugin {
			e.decls.Close()
		}
		e.decls = st.plugin
	}
	info := m.infoLocked(e)
	m.mu.Unlock()
	log.Printf("plugin %s: installed %s (%s) by %s", id, row.Version, st.origin, by)
	if !existed && m.o.OnInstalled != nil {
		m.o.OnInstalled(id)
	}
	return info, nil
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
	needLoad, row := enabled && e.prov == nil, e.row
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
	if e.decls != nil {
		e.decls.Close()
	}
	delete(m.entries, id)
	if err := os.Remove(m.file(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("plugin %s: remove file: %v", id, err)
	}
	if err := m.o.DB.PluginKVDeletePrefix("plugin:" + id + ":"); err != nil {
		log.Printf("plugin %s: clear store: %v", id, err)
	}
	if m.o.Settings != nil {
		if err := m.o.Settings.Replace(id, nil); err != nil {
			log.Printf("plugin %s: clear settings: %v", id, err)
		}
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
	if e.prov != nil {
		e.prov.Plugin().Reset()
		e.prov.ResetBreaker()
	} else if e.row.Enabled {
		retry = true
	}
	m.mu.Unlock()
	if retry {
		m.loadInto(row)
	}
	return m.getOr(id)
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
}

func (m *Manager) infoLocked(e *entry) *Info {
	in := &Info{ID: e.row.PluginID, Name: e.row.Name, Version: e.row.Version, Hosts: e.row.Hosts,
		Enabled: e.row.Enabled, Running: e.prov != nil, Error: e.err, Origin: e.row.Origin, SourceURL: e.row.SourceURL,
		UpdateURL: e.row.UpdateURL, DownloadURL: e.row.DownloadURL,
		SHA256: e.row.SHA256, InstalledAt: e.row.InstalledAt, UpdatedAt: e.row.UpdatedAt, CreatedBy: e.row.CreatedBy,
		UpdatedBy: e.row.UpdatedBy, Settings: []SettingView{}}
	if e.header != nil {
		in.Author, in.Homepage, in.Description = e.header.Author, e.header.Homepage, e.header.Description
	}
	if e.decls != nil {
		c := CapsOf(e.decls.Exports)
		in.Caps = &c
		in.Settings = m.settingViews(e.decls, false)
	}
	if e.prov != nil {
		in.Stuck = e.prov.Plugin().Stuck()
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

// Settings returns the declared settings with values (password values are never returned).
func (m *Manager) Settings(id string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, ErrNotInstalled
	}
	if e.decls == nil {
		return nil, ErrNoDecls
	}
	return m.settingViews(e.decls, true), nil
}

// PutSettings changes values: a nil value keeps the current one, "" clears it.
func (m *Manager) PutSettings(id string, values map[string]*string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, ErrNotInstalled
	}
	if e.decls == nil {
		return nil, ErrNoDecls
	}
	if m.o.Settings == nil {
		return nil, errors.New("settings unavailable")
	}
	decl := map[string]SettingDecl{}
	for _, d := range e.decls.Settings {
		decl[d.Key] = d
	}
	next := m.o.Settings.Values(id)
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
	if err := m.o.Settings.Replace(id, next); err != nil {
		return nil, err
	}
	return m.settingViews(e.decls, true), nil
}

// Close stops every plugin (sidecar shutdown).
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, e := range m.entries {
		if e.prov != nil {
			e.prov.Plugin().Close()
		}
		if e.feed != "" {
			m.clearStore(id) // a subscription's plugin leaves nothing behind when the app closes
		}
	}
	for id, st := range m.stages {
		st.plugin.Close()
		delete(m.stages, id)
	}
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
