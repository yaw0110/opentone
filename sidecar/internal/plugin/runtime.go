package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/dop251/goja"
)

func init() {
	// goja hands every regex to regexp2, whose backtracking never looks at vm.Interrupt: without a
	// bound, /^(a+)+$/ on a long input runs for minutes. A timed-out match throws
	// a RangeError inside the script. Nothing else in the sidecar uses regexp2.
	regexp2.DefaultMatchTimeout = time.Second
}

// Limits (PLUGIN-SPEC §5). Variables so tests can shrink them.
var (
	LoadTimeout      = 2 * time.Second
	SearchTimeout    = 10 * time.Second
	ListTimeout      = 15 * time.Second
	URLTimeout       = 20 * time.Second
	LyricsTimeout    = 10 * time.Second
	MaxVMs           = 4
	MaxStuckVMs      = 4
	MaxHTTPInFlight  = 4
	maxCallStackSize = 1024
	maxResultBytes   = 8 << 20
)

// Functions a plugin may export, and the ones that make it usable at all.
var knownFuncs = []string{"search", "url", "lyrics", "toplists", "toplistSongs", "searchPlaylists",
	"recommendPlaylists", "playlistCategories", "categoryPlaylists", "playlistSongs", "searchAlbums", "albumSongs"}

// KV is the per-plugin store behind ot.store (the sqlite kv table in production). Keys arrive already
// prefixed with plugin:<id>:.
type KV interface {
	Get(key string) (value string, ok bool, err error)
	Set(key, value string, expiresAt time.Time) error // zero expiresAt = never
	Delete(key string) error
	PrefixBytes(prefix string) (int, error) // total len(key)+len(value) under prefix
}

// Env is what the host gives a plugin.
type Env struct {
	KV         KV                                  // nil: ot.store throws
	Setting    func(id, key string) (string, bool) // user-entered value of a declared setting
	Log        func(id, level, msg string)         // nil: dropped
	Platform   string                              // "desktop" | "android"
	AppVersion string
	// Client overrides the guarded HTTP client (tests only).
	Client *http.Client
}

// StreamDecl is module.exports.stream.
type StreamDecl struct {
	CacheFirst bool              `json:"cacheFirst"`
	Ext        string            `json:"ext,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
}

// SettingDecl is one entry of module.exports.settings.
type SettingDecl struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text | password | select | switch
	Options     []string `json:"options,omitempty"`
	Default     string   `json:"default,omitempty"`
	Help        string   `json:"help,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
}

// Plugin is one loaded plugin: its declarations and a pool of VMs that run it.
type Plugin struct {
	Header
	// PluginID is the plugin file this source belongs to: the unit that is installed, upgraded and
	// uninstalled. For an @api 1 plugin it is the same as ID.
	PluginID string
	// Origin is where the plugin came from (file, url, text, feed, builtin); the plugin manager
	// fills it in when the plugin is registered, so provider.Info can order builtin sources last.
	Origin   string
	SHA256   string
	Size     int
	Exports  map[string]bool
	Stream   StreamDecl
	Settings []SettingDecl

	prog *goja.Program
	env  Env

	slots   chan struct{} // one per VM that is idle or busy (not stuck)
	mu      sync.Mutex
	idle    []*vm
	gen     int // bumped by Reset: VMs of an older generation are not reused
	closed  bool
	stuck   atomic.Int32
	httpSem chan struct{}
	logMu   sync.Mutex
	logWin  time.Time
	logN    int
}

// Pack is one whole plugin file: its header and one unit per source, in file order. LoadPack returns
// it ready for calls; a unit that failed to load keeps its error and does not stop the others.
type Pack struct {
	Header  Header
	Sources []Source
	Units   []*Unit
	SHA256  string
	Size    int
}

// Unit is one runnable 音源 of a plugin: what its block declared, and its own VM pool. Plugin is nil
// when this source failed to load, and Err says why.
type Unit struct {
	Source
	Plugin *Plugin
	Err    string
}

// Close stops every unit of the plugin.
func (p *Pack) Close() {
	for _, u := range p.Units {
		if u.Plugin != nil {
			u.Plugin.Close()
		}
	}
}

// LoadPack parses a plugin file and loads each of its sources into its own sandbox. An error means the
// whole file is unusable (header or source blocks); a source that fails on its own is a Unit with Err.
func LoadPack(src string, env Env) (*Pack, error) {
	src = strings.TrimPrefix(src, "\uFEFF")
	f, err := ParseFile(src)
	if err != nil {
		return nil, err
	}
	pack := &Pack{Header: *f.Header, Sources: f.Sources, SHA256: sha([]byte(src)), Size: len(src)}
	for i, s := range f.Sources {
		u := &Unit{Source: s}
		if p, err := loadUnit(&pack.Header, s, f.Texts[i], pack.SHA256, pack.Size, env); err != nil {
			u.Err = err.Error()
		} else {
			u.Plugin = p
		}
		pack.Units = append(pack.Units, u)
	}
	return pack, nil
}

// loadUnit compiles one source (shared lead-in + its body) and runs it once to read its exports.
func loadUnit(ph *Header, s Source, text, sum string, size int, env Env) (*Plugin, error) {
	prog, err := goja.Compile(s.ID+".js", text, false)
	if err != nil {
		return nil, perr("语法错误：%v", err)
	}
	h := *ph
	h.ID, h.Name, h.Hosts = s.ID, s.Name, s.Hosts
	p := &Plugin{Header: h, PluginID: ph.ID, SHA256: sum, Size: size, prog: prog, env: env,
		slots: make(chan struct{}, MaxVMs), httpSem: make(chan struct{}, MaxHTTPInFlight)}
	v, err := p.newVM()
	if err != nil {
		return nil, err
	}
	// Reading exports runs plugin code too (getters, proxies, toJSON): same deadline, same recovery.
	if err := guarded(v, LoadTimeout, func() error { return p.readDecls(v) }); err != nil {
		return nil, err
	}
	p.idle = append(p.idle, v)
	return p, nil
}

// Load loads a file that holds exactly one source (an @api 1 plugin, or @api 2 with one block) and
// returns that source. The rest of the sidecar loads whole files through LoadPack.
func Load(src string, env Env) (*Plugin, error) {
	pack, err := LoadPack(src, env)
	if err != nil {
		return nil, err
	}
	if len(pack.Units) != 1 {
		pack.Close()
		return nil, perr("这个插件有 %d 个音源，要按插件载入（LoadPack）", len(pack.Units))
	}
	u := pack.Units[0]
	if u.Plugin == nil {
		return nil, &ParseError{Msg: u.Err}
	}
	return u.Plugin, nil
}

// guarded runs f (which touches v's script objects) with an interrupt after d and turns a panic or an
// interrupt into a readable *ParseError.
func guarded(v *vm, d time.Duration, f func() error) (err error) {
	t := time.AfterFunc(d, func() { v.rt.Interrupt(errInterrupted) })
	defer t.Stop()
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*goja.InterruptedError); ok {
				err = perr("读取插件的导出时超过 %v", d)
				return
			}
			err = perr("读取插件的导出时出错：%v", r)
		}
	}()
	err = f()
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return perr("读取插件的导出时超过 %v", d)
	}
	return err
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// readDecls fills Exports, Stream and Settings from a freshly loaded VM.
func (p *Plugin) readDecls(v *vm) error {
	p.Exports = map[string]bool{}
	for _, name := range knownFuncs {
		if _, ok := goja.AssertFunction(v.exports.Get(name)); ok {
			p.Exports[name] = true
		}
	}
	if !p.Exports["search"] && !p.Exports["url"] {
		return perr("插件至少要导出 search 或 url 之一")
	}
	if s := v.exports.Get("stream"); s != nil && !goja.IsUndefined(s) && !goja.IsNull(s) {
		b, err := v.stringify(s)
		if err != nil {
			return perr("stream 不是普通对象：%v", err)
		}
		if err := json.Unmarshal([]byte(b), &p.Stream); err != nil {
			return perr("stream 格式不对：%v", err)
		}
		if err := validateStream(&p.Stream); err != nil {
			return err
		}
	}
	if s := v.exports.Get("settings"); s != nil && !goja.IsUndefined(s) && !goja.IsNull(s) {
		b, err := v.stringify(s)
		if err != nil {
			return perr("settings 不是数组：%v", err)
		}
		if err := json.Unmarshal([]byte(b), &p.Settings); err != nil {
			return perr("settings 格式不对：%v", err)
		}
		if err := validateSettings(p.Settings); err != nil {
			return err
		}
	}
	if p.Settings == nil {
		p.Settings = []SettingDecl{}
	}
	return nil
}

var (
	extRe        = regexp.MustCompile(`^[a-z0-9]{1,5}$`)
	headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")
	settingKeyRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,31}$`)
)

func validateStream(s *StreamDecl) error {
	if s.Ext != "" && !extRe.MatchString(s.Ext) {
		return perr("stream.ext %q 不是文件扩展名", s.Ext)
	}
	if err := validateHeaders(s.Headers); err != nil {
		return perr("stream.headers：%v", err)
	}
	return nil
}

func validateHeaders(h map[string]string) error {
	if len(h) > 20 {
		return errors.New("最多 20 个请求头")
	}
	for k, v := range h {
		if !headerNameRe.MatchString(k) {
			return fmt.Errorf("请求头名 %q 不合格", k)
		}
		if len(v) > 8192 || containsAny(v, "\r\n\x00") {
			return fmt.Errorf("请求头 %s 的值不合格", k)
		}
	}
	return nil
}

func containsAny(s, chars string) bool {
	for _, c := range chars {
		for _, r := range s {
			if r == c {
				return true
			}
		}
	}
	return false
}

func validateSettings(ss []SettingDecl) error {
	if len(ss) > 20 {
		return perr("settings 最多 20 项")
	}
	seen := map[string]bool{}
	for _, s := range ss {
		if !settingKeyRe.MatchString(s.Key) {
			return perr("设置项 key %q 不合格", s.Key)
		}
		if seen[s.Key] {
			return perr("设置项 key %q 重复", s.Key)
		}
		seen[s.Key] = true
		if s.Label == "" || len([]rune(s.Label)) > 32 {
			return perr("设置项 %s 的 label 必须是 1～32 字", s.Key)
		}
		switch s.Type {
		case "text", "password", "switch":
		case "select":
			if len(s.Options) == 0 || len(s.Options) > 50 {
				return perr("设置项 %s 是 select，options 要有 1～50 项", s.Key)
			}
		default:
			return perr("设置项 %s 的 type %q 不认识（text / password / select / switch）", s.Key, s.Type)
		}
		if len([]rune(s.Help)) > 200 || len([]rune(s.Placeholder)) > 100 || len(s.Default) > 1024 {
			return perr("设置项 %s 的说明太长", s.Key)
		}
	}
	return nil
}

// Reset drops every idle VM; busy ones finish their call and are discarded. Used by "重新加载".
func (p *Plugin) Reset() {
	p.mu.Lock()
	p.gen++
	p.idle = nil
	p.mu.Unlock()
}

// Close stops handing out VMs. Calls in flight finish on their own.
func (p *Plugin) Close() {
	p.mu.Lock()
	p.closed = true
	p.gen++
	p.idle = nil
	p.mu.Unlock()
}

// Stuck is the number of VMs that timed out and are still running native code.
func (p *Plugin) Stuck() int { return int(p.stuck.Load()) }

type lease struct {
	v   *vm
	gen int
}

func (p *Plugin) acquire(ctx context.Context) (lease, error) {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return lease{}, ctx.Err()
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.slots
		return lease{}, newErr(p.ID, CodeUnsupported, "plugin closed")
	}
	gen := p.gen
	if n := len(p.idle); n > 0 {
		v := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return lease{v, gen}, nil
	}
	p.mu.Unlock()
	v, err := p.newVM()
	if err != nil {
		<-p.slots
		return lease{}, err
	}
	return lease{v, gen}, nil
}

func (p *Plugin) release(l lease, reuse bool) {
	if reuse {
		p.mu.Lock()
		if !p.closed && l.gen == p.gen {
			p.idle = append(p.idle, l.v)
		}
		p.mu.Unlock()
	}
	<-p.slots
}

// call runs exported function fn with JSON-able args and returns its (awaited) result as JSON.
func (p *Plugin) call(parent context.Context, fn string, timeout time.Duration, args ...any) (json.RawMessage, error) {
	if !p.Exports[fn] {
		return nil, newErr(p.ID, CodeUnsupported, "%s is not exported", fn)
	}
	if p.Stuck() >= MaxStuckVMs {
		return nil, newErr(p.ID, CodeBusy, "%d stuck VMs", p.Stuck())
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	l, err := p.acquire(ctx)
	if err != nil {
		return nil, p.ctxErr(parent, err, fn)
	}
	cs := newCallState(ctx)
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := l.v.run(cs, fn, args)
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		cs.finish()
		if r.err != nil {
			var ie *goja.InterruptedError
			interrupted := errors.As(r.err, &ie) || ctx.Err() != nil
			p.release(l, !interrupted)
			if interrupted {
				return nil, p.ctxErr(parent, ctx.Err(), fn)
			}
			return nil, p.scriptErr(r.err)
		}
		p.release(l, true)
		return json.RawMessage(r.out), nil
	case <-ctx.Done():
		l.v.rt.Interrupt(errInterrupted)
		p.stuck.Add(1)
		p.release(l, false) // the VM is abandoned; its slot can host a fresh one
		go func() {
			<-done
			cs.finish()
			p.stuck.Add(-1)
		}()
		return nil, p.ctxErr(parent, ctx.Err(), fn)
	}
}

var errInterrupted = errors.New("interrupted")

func (p *Plugin) ctxErr(parent context.Context, err error, fn string) error {
	var pe *Error
	if errors.As(err, &pe) {
		return pe
	}
	if parent.Err() != nil && errors.Is(parent.Err(), context.Canceled) {
		return newErr(p.ID, CodeCanceled, "%s canceled", fn)
	}
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return newErr(p.ID, CodeTimeout, "%s timed out", fn)
	}
	return newErr(p.ID, CodeScript, "%s: %v", fn, err)
}

// scriptErr turns a thrown value / rejection into an *Error. ot.error(code, msg) sets otCode.
func (p *Plugin) scriptErr(err error) error {
	var pe *Error
	if errors.As(err, &pe) {
		return pe
	}
	var je *jsError
	if errors.As(err, &je) {
		if pluginCodes[je.code] {
			return newErr(p.ID, je.code, "%s", je.msg)
		}
		return newErr(p.ID, CodeScript, "%s", je.msg)
	}
	return newErr(p.ID, CodeScript, "%v", err)
}

func (p *Plugin) log(level, msg string) {
	if p.env.Log == nil {
		return
	}
	p.logMu.Lock()
	now := time.Now()
	if now.Sub(p.logWin) > time.Minute {
		p.logWin, p.logN = now, 0
	}
	p.logN++
	n := p.logN
	p.logMu.Unlock()
	if n > 60 {
		if n == 61 {
			p.env.Log(p.ID, "warn", "ot.log: more than 60 lines this minute, dropping the rest")
		}
		return
	}
	if len(msg) > 2000 {
		msg = msg[:2000] + "…"
	}
	p.env.Log(p.ID, level, msg)
}

// callState is one call's context and the channel host goroutines use to get back onto the VM thread.
type callState struct {
	ctx  context.Context
	ch   chan func()
	done chan struct{}
	once sync.Once
}

func newCallState(ctx context.Context) *callState {
	return &callState{ctx: ctx, ch: make(chan func(), 32), done: make(chan struct{})}
}

func (c *callState) finish() { c.once.Do(func() { close(c.done) }) }

// post queues f to run on the VM thread; dropped once the call is over.
func (c *callState) post(f func()) {
	select {
	case c.ch <- f:
	case <-c.done:
	}
}

// remaining is the time left in the call.
func (c *callState) remaining() time.Duration {
	if d, ok := c.ctx.Deadline(); ok {
		return time.Until(d)
	}
	return time.Minute
}
