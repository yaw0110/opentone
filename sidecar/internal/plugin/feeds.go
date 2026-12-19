package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

// OriginFeed is the origin of a plugin that came from a subscription: it lives in memory only.
const OriginFeed = "feed"

// ErrFeedPlugin: the plugin comes from a subscription, so it is not installed, stopped or removed on its own.
var ErrFeedPlugin = &ParseError{Msg: "这个音源来自订阅，不能单独停用、卸载或安装同名音源；取消订阅才会移除"}

// LinkAllowed is true for an https address with a host and no user name in it. Only while the hidden test
// flag (--plugin-allow-loopback) is on is plain http to this machine accepted too, so the browser tests can
// serve a subscription without a certificate; nothing in a release build turns that on.
func LinkAllowed(u *url.URL) bool {
	if u == nil || u.Host == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" || !netguard.AllowLoopback() {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// FeedID names a subscription by its address without carrying the address: a short hash.
func FeedID(url string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(url)))
	return hex.EncodeToString(h[:6])
}

// FeedRecord is one subscription as kept on disk. The address is a secret (anyone who has it can fetch the
// plugins), so it lives only here, 0600, never in config.toml (which a settings export carries), the
// database, the logs or any API answer.
type FeedRecord struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	// Approved is what the user confirmed when subscribing: plugin id -> the sites it may reach. A plugin
	// that later turns up with a site outside this, or an id that is not in it, is not loaded until the
	// user confirms again (otherwise the feed's owner could point a plugin holding the user's cookie at a
	// new site without anyone being asked).
	Approved map[string][]string `json:"approved"`
}

// FeedFile is plugin-feeds.json next to config.toml.
type FeedFile struct {
	path string
	mu   sync.Mutex
	recs []FeedRecord
}

// OpenFeedFile reads path; a missing file starts empty, an unreadable one is kept aside and reported.
func OpenFeedFile(path string) (*FeedFile, error) {
	f := &FeedFile{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	var doc struct {
		Feeds []FeedRecord `json:"feeds"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		_ = os.Rename(path, path+".corrupt")
		return f, err
	}
	f.recs = doc.Feeds
	return f, nil
}

func cloneRecord(r FeedRecord) FeedRecord {
	ap := make(map[string][]string, len(r.Approved))
	for k, v := range r.Approved {
		ap[k] = slices.Clone(v)
	}
	r.Approved = ap
	return r
}

// List is every subscription, in the order they were added.
func (f *FeedFile) List() []FeedRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]FeedRecord, 0, len(f.recs))
	for _, r := range f.recs {
		out = append(out, cloneRecord(r))
	}
	return out
}

// Get is one subscription.
func (f *FeedFile) Get(id string) (FeedRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.recs {
		if r.ID == id {
			return cloneRecord(r), true
		}
	}
	return FeedRecord{}, false
}

// Put adds the subscription or replaces the one with the same id, and writes the file.
func (f *FeedFile) Put(r FeedRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := make([]FeedRecord, 0, len(f.recs)+1)
	replaced := false
	for _, old := range f.recs {
		if old.ID == r.ID {
			next = append(next, cloneRecord(r))
			replaced = true
			continue
		}
		next = append(next, old)
	}
	if !replaced {
		next = append(next, cloneRecord(r))
	}
	return f.save(next)
}

// Delete forgets the subscription.
func (f *FeedFile) Delete(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := make([]FeedRecord, 0, len(f.recs))
	for _, r := range f.recs {
		if r.ID != id {
			next = append(next, r)
		}
	}
	return f.save(next)
}

func (f *FeedFile) save(next []FeedRecord) error {
	b, err := json.MarshalIndent(map[string]any{"feeds": next}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.path); err != nil {
		return err
	}
	f.recs = next
	return nil
}

// FeedLoad is what became of one plugin of a subscription.
type FeedLoad struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name,omitempty"`
	Version string   `json:"version,omitempty"`
	Hosts   []string `json:"hosts"`
	Status  string   `json:"status"` // loaded | needs_approval | conflict | error
	Message string   `json:"message,omitempty"`
}

// Feed plugin statuses.
const (
	FeedLoaded        = "loaded"
	FeedNeedsApproval = "needs_approval"
	FeedConflict      = "conflict"
	FeedError         = "error"
)

// loadGuarded loads one plugin source in the sandbox, bounded by the same semaphore as an inspection.
func (m *Manager) loadGuarded(ctx context.Context, src string) (p *Plugin, err error) {
	select {
	case m.inspectSem <- struct{}{}:
	case <-ctx.Done():
		return nil, perr("载入音源的请求太多，稍后再试")
	}
	defer func() { <-m.inspectSem }()
	defer func() {
		if r := recover(); r != nil {
			p, err = nil, perr("加载时崩溃：%v", r)
		}
	}()
	return Load(strings.TrimPrefix(src, "\uFEFF"), m.env)
}

// extraHosts is what of have is not in allowed.
func extraHosts(have, allowed []string) []string {
	var out []string
	for _, h := range have {
		if !slices.Contains(allowed, h) {
			out = append(out, h)
		}
	}
	return out
}

// ReplaceFeed loads the plugins of one subscription into memory and makes them the whole of what that
// subscription provides: the ones it provided before and no longer does are dropped. Nothing is written
// to the plugins directory or the plugins table; the plugin lives until the sidecar stops.
//
// approved is what the user confirmed; approveAll (the moment of subscribing) skips the check and returns
// what was loaded as the new approved set. A plugin that is not approved, or whose id is already taken by
// an installed plugin or another subscription, is reported and not loaded. added is the ids that were not
// there before (they are put into the enabled platforms by the caller).
func (m *Manager) ReplaceFeed(ctx context.Context, feedID string, sources []string, approved map[string][]string, approveAll bool) (res []FeedLoad, newApproved map[string][]string, added []string) {
	type loaded struct {
		p  *Plugin
		fl FeedLoad
	}
	var ok []loaded
	newApproved = map[string][]string{}
	seen := map[string]bool{}
	for _, src := range sources {
		p, err := m.loadGuarded(ctx, src)
		if err != nil {
			fl := FeedLoad{Hosts: []string{}, Status: FeedError, Message: err.Error()}
			if h, herr := ParseHeader(src); herr == nil {
				fl.ID, fl.Name, fl.Version = h.ID, h.Name, h.Version
			}
			res = append(res, fl)
			continue
		}
		fl := FeedLoad{ID: p.ID, Name: p.Name, Version: p.Version, Hosts: slices.Clone(p.Hosts), Status: FeedLoaded}
		if fl.Hosts == nil {
			fl.Hosts = []string{}
		}
		switch {
		case seen[p.ID]:
			fl.Status, fl.Message = FeedConflict, "订阅里有两个同名音源，只载入了先出现的"
		case !approveAll && approved[p.ID] == nil:
			fl.Status, fl.Message = FeedNeedsApproval, "订阅里多了这个音源，需要你确认后才会载入"
		case !approveAll && len(extraHosts(p.Hosts, approved[p.ID])) > 0:
			fl.Status = FeedNeedsApproval
			fl.Message = "更新后要访问新的网站：" + strings.Join(extraHosts(p.Hosts, approved[p.ID]), "、") + "，需要你确认后才会载入"
		}
		if fl.Status != FeedLoaded {
			p.Close()
			res = append(res, fl)
			continue
		}
		seen[p.ID] = true
		ok = append(ok, loaded{p: p, fl: fl})
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	keep := map[string]bool{}
	for _, l := range ok {
		id := l.p.ID
		if e, taken := m.entries[id]; taken && e.feed != feedID {
			l.p.Close()
			l.fl.Status, l.fl.Message = FeedConflict, "已有同名音源（本地安装的或另一个订阅的），订阅里的这个没有载入"
			res = append(res, l.fl)
			continue
		}
		e := m.entries[id]
		if e == nil {
			e = &entry{}
			m.entries[id] = e
			added = append(added, id)
		}
		e.feed, e.err = feedID, ""
		h := l.p.Header
		e.header = &h
		if e.row.InstalledAt == 0 {
			e.row.InstalledAt = nowMillis()
		}
		e.row.PluginID, e.row.Name, e.row.Version, e.row.API = id, l.p.Name, l.p.Version, l.p.API
		e.row.Hosts, e.row.SHA256, e.row.Origin, e.row.Enabled = l.p.Hosts, l.p.SHA256, OriginFeed, true
		e.row.SourceURL, e.row.UpdateURL, e.row.DownloadURL = "", "", ""
		e.row.UpdatedAt = nowMillis()
		m.activate(e, l.p)
		m.registerSecrets(l.p)
		keep[id] = true
		newApproved[id] = slices.Clone(l.p.Hosts)
		res = append(res, l.fl)
	}
	// what this subscription provided before and does not now (or could not be loaded now) goes away
	for id, e := range m.entries {
		if e.feed == feedID && !keep[id] {
			m.dropFeedEntryLocked(id, e)
		}
	}
	return res, newApproved, added
}

// dropFeedEntryLocked stops a subscription plugin and clears its store; m.mu is held.
func (m *Manager) dropFeedEntryLocked(id string, e *entry) {
	m.deactivate(e)
	if e.decls != nil {
		e.decls.Close()
	}
	delete(m.entries, id)
	m.clearStore(id)
}

func (m *Manager) clearStore(id string) {
	if m.o.DB == nil {
		return
	}
	if err := m.o.DB.PluginKVDeletePrefix("plugin:" + id + ":"); err != nil {
		log.Printf("plugin %s: clear store: %v", id, err)
	}
}

// RemoveFeed unloads every plugin of a subscription and clears their store (the settings the user typed
// stay: they are the user's, not the feed's).
func (m *Manager) RemoveFeed(feedID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, e := range m.entries {
		if e.feed == feedID {
			ids = append(ids, id)
			m.dropFeedEntryLocked(id, e)
		}
	}
	return ids
}

// PurgeStore clears the store of plugins by id: what a subscription's plugins cached last run, in case
// that run did not end cleanly.
func (m *Manager) PurgeStore(ids []string) {
	for _, id := range ids {
		m.clearStore(id)
	}
}

// FeedIDs is the ids of the plugins a subscription provides now.
func (m *Manager) FeedIDs(feedID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, e := range m.entries {
		if e.feed == feedID {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// feedGuardLocked is the error for an operation that must not touch a subscription's plugin, else nil.
func (m *Manager) feedGuardLocked(id string) error {
	if e, ok := m.entries[id]; ok && e.feed != "" {
		return ErrFeedPlugin
	}
	return nil
}

func nowMillis() int64 { return time.Now().UnixMilli() }

// PreviewFeed checks every plugin of a subscription in the sandbox for the confirmation and loads none of
// them: what would be new (a plugin, or a site it was not approved for) is in NewHosts. A plugin that
// cannot be loaded, or whose id belongs to an installed plugin, is returned as a FeedLoad.
func (m *Manager) PreviewFeed(ctx context.Context, sources []string, approved map[string][]string) ([]*Preview, []FeedLoad) {
	previews, failed := []*Preview{}, []FeedLoad{}
	for _, src := range sources {
		p, err := m.loadGuarded(ctx, src)
		if err != nil {
			fl := FeedLoad{Hosts: []string{}, Status: FeedError, Message: err.Error()}
			if h, herr := ParseHeader(src); herr == nil {
				fl.ID, fl.Name, fl.Version = h.ID, h.Name, h.Version
			}
			failed = append(failed, fl)
			continue
		}
		m.mu.Lock()
		e, taken := m.entries[p.ID]
		m.mu.Unlock()
		if taken && e.feed == "" {
			failed = append(failed, FeedLoad{ID: p.ID, Name: p.Name, Version: p.Version, Hosts: slices.Clone(p.Hosts), Status: FeedConflict,
				Message: "已有同名的本地安装音源，订阅里的这个不会载入"})
			p.Close()
			continue
		}
		hosts := p.Hosts
		if hosts == nil {
			hosts = []string{}
		}
		newHosts := []string{}
		if known, ok := approved[p.ID]; ok {
			newHosts = extraHosts(hosts, known)
		} else {
			newHosts = slices.Clone(hosts)
		}
		previews = append(previews, &Preview{ID: p.ID, Name: p.Name, Version: p.Version, Author: p.Author, Homepage: p.Homepage,
			Description: p.Description, Hosts: hosts, Caps: CapsOf(p.Exports), Settings: p.Settings, SHA256: p.SHA256,
			Size: p.Size, Origin: OriginFeed, Kind: "install", NewHosts: newHosts})
		p.Close()
	}
	return previews, failed
}
