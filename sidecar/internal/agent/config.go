package agent

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
)

// Approval modes, after Codex.
const (
	ApprovalReadonly = "readonly" // only read tools are offered
	ApprovalAsk      = "ask"      // every change is approved in the conversation
	ApprovalAuto     = "auto"     // write runs (default); destructive and big downloads still ask
)

func validApproval(v string) bool {
	return v == ApprovalReadonly || v == ApprovalAsk || v == ApprovalAuto
}

// Service is one model endpoint the user saved. The key never leaves the sidecar.
type Service struct {
	ID            string `toml:"id"`
	BaseURL       string `toml:"baseURL"`
	APIKey        string `toml:"apiKey,omitempty"`
	Model         string `toml:"model"`
	ContextWindow int    `toml:"contextWindow,omitempty"`
}

// Config is agent.toml, next to config.toml. The key never leaves the sidecar.
//
// The user may save several services; Active is the one in use. BaseURL, APIKey, Model and
// ContextWindow mirror the active service so the runtime reads them as before. They are
// authoritative for the active service: a Put writes them back into it (so a patch of those
// fields edits the active service). Switching services goes through Activate, SaveService and
// DeleteService, which keep the mirror right. On disk only [[services]] carries them; an old
// agent.toml with just the top-level fields becomes one service on load.
type Config struct {
	BaseURL  string `toml:"baseURL,omitempty"`
	APIKey   string `toml:"apiKey,omitempty"`
	Model    string `toml:"model,omitempty"`
	Approval string `toml:"approval"`
	// ContextWindow is the model context size in tokens; 0 = auto from model name.
	ContextWindow int `toml:"contextWindow,omitempty"`
	// Step limits of one turn; 0 means the runtime's default (DefaultMaxRounds,
	// DefaultMaxCallsPerRound, DefaultMaxCalls). Only set by editing agent.toml;
	// clamped to [1, the Max* bounds].
	MaxRounds        int `toml:"maxRounds,omitempty"`
	MaxCallsPerRound int `toml:"maxCallsPerRound,omitempty"`
	MaxCalls         int `toml:"maxCalls,omitempty"`
	// MaxTurns caps turns running at once across sessions; 0 means the
	// runtime's default (DefaultMaxTurns). Only set by editing agent.toml.
	MaxTurns int `toml:"maxTurns,omitempty"`
	// CacheKey sends prompt_cache_key on model requests: auto (default) or off.
	CacheKey string `toml:"cacheKey,omitempty"`
	// Active is the id of the service in use; Services are all the saved ones.
	Active   string    `toml:"active,omitempty"`
	Services []Service `toml:"services,omitempty"`
}

func newServiceID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "s" + hex.EncodeToString(b)
}

// stableServiceID names a service migrated from the top-level fields the same way on every
// start, so its id holds until agent.toml is next written.
func stableServiceID(baseURL, model string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(baseURL + "\x00" + model))
	return fmt.Sprintf("s%08x", h.Sum32())
}

func clampWindow(w int) int {
	switch {
	case w <= 0:
		return 0
	case w < MinContextWindow:
		return MinContextWindow
	}
	return w
}

func (c Config) serviceIndex(id string) int {
	for i, s := range c.Services {
		if s.ID == id {
			return i
		}
	}
	return -1
}

// Service returns the saved service with this id.
func (c Config) Service(id string) (Service, bool) {
	if i := c.serviceIndex(id); i >= 0 {
		return c.Services[i], true
	}
	return Service{}, false
}

func (c *Config) mirror(s Service) {
	c.Active, c.BaseURL, c.APIKey, c.Model, c.ContextWindow = s.ID, s.BaseURL, s.APIKey, s.Model, s.ContextWindow
}

// Activate makes the saved service id the one in use.
func (c Config) Activate(id string) (Config, bool) {
	s, ok := c.Service(id)
	if !ok {
		return c, false
	}
	c.Services = append([]Service(nil), c.Services...)
	c.mirror(s)
	return c, true
}

// SaveService adds s (empty ID: a new one) or replaces the saved one with its ID, and returns
// the id. The service becomes the active one when activate is set, when it already was, or
// when nothing was active.
func (c Config) SaveService(s Service, activate bool) (Config, string) {
	c.Services = append([]Service(nil), c.Services...)
	if s.ID == "" {
		s.ID = newServiceID()
	}
	if i := c.serviceIndex(s.ID); i >= 0 {
		c.Services[i] = s
	} else {
		c.Services = append(c.Services, s)
	}
	if activate || c.Active == s.ID || c.Active == "" {
		c.mirror(s)
	}
	return c, s.ID
}

// DeleteService removes a saved service. Removing the active one makes the first remaining
// service active, or leaves nothing configured.
func (c Config) DeleteService(id string) (Config, bool) {
	i := c.serviceIndex(id)
	if i < 0 {
		return c, false
	}
	c.Services = append(append([]Service(nil), c.Services[:i]...), c.Services[i+1:]...)
	if c.Active == id {
		if len(c.Services) > 0 {
			c.mirror(c.Services[0])
		} else {
			c.mirror(Service{})
		}
	}
	return c, true
}

// fromDisk fills the top-level mirror from the active service of a freshly read agent.toml.
func (c *Config) fromDisk() {
	if len(c.Services) == 0 {
		return
	}
	i := c.serviceIndex(c.Active)
	if i < 0 {
		i = 0
	}
	c.mirror(c.Services[i])
}

// syncServices keeps Services and the top-level mirror consistent (see Config).
func (c *Config) syncServices() {
	seen := map[string]bool{}
	list := make([]Service, 0, len(c.Services))
	for _, s := range c.Services {
		s.BaseURL, s.APIKey, s.Model = strings.TrimSpace(s.BaseURL), strings.TrimSpace(s.APIKey), strings.TrimSpace(s.Model)
		s.ContextWindow = clampWindow(s.ContextWindow)
		if s.ID == "" || seen[s.ID] {
			s.ID = newServiceID()
		}
		seen[s.ID] = true
		list = append(list, s)
	}
	c.Services = list
	cur := Service{ID: c.Active, BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, ContextWindow: c.ContextWindow}
	if len(c.Services) == 0 {
		c.Active = ""
		if c.BaseURL != "" || c.Model != "" { // an old single-service agent.toml, or a direct Put
			cur.ID = stableServiceID(c.BaseURL, c.Model)
			c.Services = []Service{cur}
			c.Active = cur.ID
		}
		return
	}
	i := c.serviceIndex(c.Active)
	if i < 0 {
		// Nothing (valid) active: the top-level fields, when set, are a service of their own.
		if c.BaseURL == "" && c.Model == "" {
			c.mirror(c.Services[0])
			return
		}
		cur.ID = newServiceID()
		c.Services = append(c.Services, cur)
		c.Active = cur.ID
		return
	}
	c.Services[i] = cur
}

// MaxTurnsBound bounds maxTurns.
const MaxTurnsBound = 20

// TurnLimit is maxTurns when set, else fallback.
func (c Config) TurnLimit(fallback int) int {
	if c.MaxTurns > 0 {
		return c.MaxTurns
	}
	if fallback <= 0 {
		return DefaultMaxTurns
	}
	return fallback
}

// Bounds of the step limits agent.toml may set.
const (
	MaxRoundsBound        = 30
	MaxCallsPerRoundBound = 40
	MaxCallsBound         = 300
)

// clampLimit keeps 0 (use the default) and clamps the rest to [1, hi].
func clampLimit(v, hi int) int {
	switch {
	case v <= 0:
		return 0
	case v > hi:
		return hi
	}
	return v
}

// Limits are one turn's step limits: cfg's overrides, else the fallbacks.
type Limits struct {
	Rounds, PerRound, Calls int
}

// Limits resolves the step limits: agent.toml when set, else fallback.
func (c Config) Limits(fallback Limits) Limits {
	pick := func(v, f int) int {
		if v > 0 {
			return v
		}
		return f
	}
	return Limits{Rounds: pick(c.MaxRounds, fallback.Rounds), PerRound: pick(c.MaxCallsPerRound, fallback.PerRound), Calls: pick(c.MaxCalls, fallback.Calls)}
}

func (c Config) normalized() Config {
	c.BaseURL = strings.TrimSpace(c.BaseURL)
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Model = strings.TrimSpace(c.Model)
	switch {
	case strings.TrimSpace(c.Approval) == "":
		c.Approval = ApprovalAuto // not written: the default (R9)
	case !validApproval(c.Approval):
		c.Approval = ApprovalAsk // written but not understood (a hand edit): the careful choice
	}
	c.ContextWindow = clampWindow(c.ContextWindow)
	c.syncServices()
	c.MaxRounds = clampLimit(c.MaxRounds, MaxRoundsBound)
	c.MaxCallsPerRound = clampLimit(c.MaxCallsPerRound, MaxCallsPerRoundBound)
	c.MaxCalls = clampLimit(c.MaxCalls, MaxCallsBound)
	c.MaxTurns = clampLimit(c.MaxTurns, MaxTurnsBound)
	switch strings.ToLower(strings.TrimSpace(c.CacheKey)) {
	case "off":
		c.CacheKey = "off"
	default:
		c.CacheKey = "auto"
	}
	return c
}

// SendCacheKey is true when the session id should be sent as prompt_cache_key.
func (c Config) SendCacheKey() bool { return c.CacheKey != "off" }

// SecureBaseURL reports whether baseURL may carry the key: https anywhere, or
// plain http to this machine only (127.0.0.1, localhost, ::1: Ollama and other
// local models). An empty or unparsable address is left to other checks (F5).
func SecureBaseURL(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" {
		return true
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		h := strings.ToLower(u.Hostname())
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

// Configured is true when a request can be attempted (the key may be empty: Ollama).
func (c Config) Configured() bool { return c.BaseURL != "" && c.Model != "" }

// ConfigStore reads and writes agent.toml atomically with mode 0600.
type ConfigStore struct {
	path string
	mu   sync.RWMutex
	cfg  Config
}

// ConfigPath is agent.toml in the directory of config.toml.
func ConfigPath(configToml string) string {
	return filepath.Join(filepath.Dir(configToml), "agent.toml")
}

// LoadConfig reads path; a missing file is an empty config. A broken file is
// reported so the caller can log it, and an empty config is used.
func LoadConfig(path string) (*ConfigStore, error) {
	s := &ConfigStore{path: path, cfg: Config{}.normalized()}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	var c Config
	if err := toml.Unmarshal(data, &c); err != nil {
		return s, fmt.Errorf("parse agent.toml: %w", err)
	}
	c.fromDisk()
	s.cfg = c.normalized()
	return s, nil
}

func (s *ConfigStore) Path() string { return s.path }

func (s *ConfigStore) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.Services = append([]Service(nil), c.Services...)
	return c
}

// Put writes c to disk (tmp file 0600, then rename) and keeps it.
func (s *ConfigStore) Put(c Config) error {
	c = c.normalized()
	disk := c
	if len(disk.Services) > 0 { // the services carry these; no second copy of the key
		disk.BaseURL, disk.APIKey, disk.Model, disk.ContextWindow = "", "", "", 0
	}
	data, err := toml.Marshal(disk)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".agent.toml.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.cfg = c
	return nil
}
