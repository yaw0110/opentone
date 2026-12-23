package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent"
	"github.com/yaw0110/opentone/sidecar/internal/agent/discover"
	"github.com/yaw0110/opentone/sidecar/internal/cache"
	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/local"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/setup"
	"github.com/yaw0110/opentone/sidecar/internal/sse"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/stream"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/update"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

type Options struct {
	Port     int
	Token    string
	Config   string
	DataDir  string
	Registry *provider.Registry // optional; for tests
	// DBPath, when set, is the sqlite file. Empty keeps it at DataDir/opentone.db.
	DBPath string
	// Detector asks the local model services for their models (GET /api/agent/detect). Empty asks the
	// two fixed addresses. The sidecar's command line sets a testing-only base here
	// (--agent-detect-ollama / --agent-detect-lmstudio); no route and no field can.
	Detector *discover.Detector
	// SeedDefaults installs the bundled source (Jamendo) the first time a database that never had a
	// plugin is opened (seed.go). The app sets it; tests and the e2e leave it off
	// (--no-default-sources), so they start from nothing and stay offline.
	SeedDefaults bool
	// UpdateURL is where the update check reads the latest release. Empty: GitHub (update.DefaultURL).
	// Only the sidecar's testing flag --update-url sets it.
	UpdateURL string
}

type Server struct {
	token          string
	agentToken     string // external agent credential (agent_cred.go); guarded by mu
	cfg            *config.Store
	dataDir        string
	providers      *provider.Registry
	db             *store.DB
	downloads      *download.Queue
	streamCache    *stream.Cache
	coverCache     *stream.Cache
	urlCache       *cache.TTL[*provider.URLResult]
	toplistCache   *cache.TTL[any]
	lyricsCache    *cache.TTL[any]
	searchCache    *cache.TTL[searchResult]
	matchSem       chan struct{}
	songRefs       *refStore
	toolReg        *tools.Registry
	replays        *tools.Replays        // first results by idempotency_key (D-50)
	outputs        map[string]toolSchema // tools/list outputSchema per tool (mcp_output.go)
	agent          *agent.Runtime
	plugins        *plugin.Manager
	feedFile       *plugin.FeedFile // subscriptions (plugin-feeds.json); their plugins live in memory only
	feeds          *feedState
	setupStages    *setup.StageRegistry // staged imports (model keys live here, in memory only)
	detector       *discover.Detector   // local model services (GET /api/agent/detect); guarded by mu
	localLib       *local.Library
	localProv      *local.Provider
	cfgMu          sync.Mutex // serializes read-modify-write of config.toml (handleConfig, plugin installs)
	agentHub       *sse.Hub
	agentWait      map[string]chan agentAck
	commands       map[string]*command // running window commands by commandKey (D-50)
	mcpDL          mcpDownloadRate
	embedded       bool // mobile / RootDir: MCP is unavailable and writes no runtime file
	seed           bool // Options.SeedDefaults
	publicURL      string
	mcpLast        *mcpClientInfo
	windowForTest  func(ctx context.Context, op string, args any) (json.RawMessage, error) // see dispatchToUI
	bgSem          chan struct{}
	bgCtx          context.Context
	bgCancel       context.CancelFunc
	bgWG           sync.WaitGroup
	fillWake       chan struct{}
	rematchMu      sync.Mutex
	rematchQ       []rematchJob
	rematchSeen    map[string]bool
	rematchRunning string
	nowFn          func() time.Time
	updateURL      string       // update.go
	updClient      *http.Client // update.go
	updGOOS        string       // the platform whose package the update check picks
	updGOARCH      string
	updMu          sync.Mutex // one update check at a time
	http           *http.Server
	ln             net.Listener
	mu             sync.Mutex
}

func New(opts Options) (*Server, error) {
	token := opts.Token
	if token == "" {
		token = randomToken()
	}
	cfgPath := opts.Config
	if cfgPath == "" {
		cfgPath = config.DefaultConfigPath()
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = config.DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	conf, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	var reg *provider.Registry
	if opts.Registry != nil {
		reg = opts.Registry
	} else {
		reg = provider.NewRegistry()
	}
	sc, err := stream.NewCache(dataDir)
	if err != nil {
		return nil, err
	}
	cc, err := stream.NewCacheAt(filepath.Join(dataDir, "cover-cache"), maxCoverCacheBytes)
	if err != nil {
		return nil, err
	}
	dbPath := opts.DBPath
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "opentone.db")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	db, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}
	q, err := download.NewQueue(db, dataDir, reg, func() string {
		return conf.Get().DownloadDir
	}, func() config.File {
		return conf.Get()
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Server{
		token:        token,
		agentToken:   randomToken(),
		cfg:          conf,
		dataDir:      dataDir,
		providers:    reg,
		db:           db,
		downloads:    q,
		streamCache:  sc,
		coverCache:   cc,
		urlCache:     cache.New[*provider.URLResult](10*time.Minute, 512),
		toplistCache: cache.New[any](5*time.Minute, 512),
		lyricsCache:  cache.New[any](30*time.Minute, 512),
		searchCache:  cache.New[searchResult](5*time.Minute, 256),
		songRefs:     newRefStore(db),
		agentHub:     sse.NewHub(),
		agentWait:    map[string]chan agentAck{},
		embedded:     config.RootDir() != "",
		matchSem:     make(chan struct{}, 4),
		setupStages:  setup.NewStageRegistry(),
		detector:     opts.Detector,
		seed:         opts.SeedDefaults,
		updateURL:    opts.UpdateURL,
		updClient:    newUpdateClient(),
		updGOOS:      runtime.GOOS,
		updGOARCH:    runtime.GOARCH,
	}
	if s.updateURL == "" {
		s.updateURL = update.DefaultURL
	}
	// Plugins live next to the database (the config directory on desktop), not in the cache directory.
	s.newLocal() // before the plugins: the local source comes first in the registry
	s.newPlugins(cfgPath, filepath.Dir(dbPath))
	s.registerTools()
	s.newAgent()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api/platforms", s.auth(s.handlePlatforms))
	mux.HandleFunc("/api/search", s.auth(s.handleSearch))
	mux.HandleFunc("/api/rank/weights", s.auth(s.handleRankWeights))
	mux.HandleFunc("/api/match", s.auth(s.handleMatch))
	mux.HandleFunc("/api/substitute", s.auth(s.handleSubstitute))
	s.catalogRoutes(mux)
	mux.HandleFunc("/api/lyrics", s.auth(s.handleLyrics))
	mux.HandleFunc("/api/url", s.auth(s.handleURL))
	mux.HandleFunc("/api/stream", s.auth(s.handleStream))
	mux.HandleFunc("/api/cover", s.auth(s.handleCover))
	mux.HandleFunc("/api/downloads", s.auth(s.handleDownloads))
	mux.HandleFunc("/api/events", s.auth(s.handleEvents))
	mux.HandleFunc("/api/agent/events", s.auth(s.handleAgentEvents))
	mux.HandleFunc("/api/agent/ack", s.auth(s.handleAgentAck))
	mux.HandleFunc("/api/downloads/", s.auth(s.handleDownloadID))
	mux.HandleFunc("/api/exports", s.auth(s.handleExports))
	mux.HandleFunc("/api/config", s.auth(s.handleConfig))
	mux.HandleFunc("/api/library", s.auth(s.handleLibrary))
	s.registerPlaylistRoutes(mux)
	mux.HandleFunc("/api/history", s.auth(s.handleHistory))
	mux.HandleFunc("/api/state/", s.auth(s.handleState))
	mux.HandleFunc("/api/source-maps/rematch", s.auth(s.handleRematch))
	mux.HandleFunc("/api/source-maps/trials/confirm", s.auth(s.handleTrialConfirm))
	mux.HandleFunc("/api/source-maps/trials", s.auth(s.handleTrials))
	mux.HandleFunc("/api/source-maps/search", s.auth(s.handleSourceMapSearch))
	mux.HandleFunc("/api/source-maps/pending", s.auth(s.handleSourceMapPending))
	mux.HandleFunc("/api/source-maps", s.auth(s.handleSourceMaps))
	mux.HandleFunc("GET /api/rules", s.auth(s.handleRulesGet))
	mux.HandleFunc("POST /api/rules", s.auth(s.handleRulesPost))
	mux.HandleFunc("PUT /api/rules/{id}", s.auth(s.handleRulePut))
	mux.HandleFunc("DELETE /api/rules/{id}", s.auth(s.handleRuleDelete))
	mux.HandleFunc("/api/blacklist", s.auth(s.handleBlacklist))
	mux.HandleFunc("/api/blacklist/keywords", s.auth(s.handleBlacklistKeywords))
	mux.HandleFunc("/api/blacklist/songs", s.auth(s.handleBlacklistSongs))
	mux.HandleFunc("/api/mcp/status", s.auth(s.handleMCPStatus))
	mux.HandleFunc("/api/mcp/clients", s.auth(s.handleMCPClients))
	mux.HandleFunc("/api/mcp/install", s.auth(s.handleMCPInstall))
	mux.HandleFunc("/api/mcp/install-all", s.auth(s.handleMCPInstallAll))
	mux.HandleFunc("/api/tools", s.toolAuth(s.handleTools))
	mux.HandleFunc("/api/tools/call", s.toolAuth(s.handleToolCall))
	s.agentRoutes(mux)
	s.agentModelRoutes(mux)
	s.pluginRoutes(mux)
	s.feedRoutes(mux)
	s.setupRoutes(mux)
	s.localRoutes(mux)
	s.updateRoutes(mux)
	mux.HandleFunc("/mcp", s.handleMCP)
	s.http = &http.Server{Handler: withCORS(mux)}
	s.startBackground()
	return s, nil
}

func (s *Server) Token() string { return s.token }

func (s *Server) ListenAndServe(port int) (url string, err error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	s.ln = ln
	actual := ln.Addr().(*net.TCPAddr).Port
	url = fmt.Sprintf("http://127.0.0.1:%d", actual)
	s.mu.Lock()
	s.publicURL = url
	s.mu.Unlock()
	s.syncMCPFile()
	go func() {
		if err := s.http.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("server: %v", err)
		}
	}()
	return url, nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.removeOwnRuntime()
	if s.agent != nil {
		s.agent.Close() // cancels running turns; they store what they have
	}
	if s.bgCancel != nil {
		s.bgCancel()
		s.bgWG.Wait()
	}
	s.downloads.Close()
	err := s.http.Shutdown(ctx)
	s.feedClose() // before the plugins close: a load in flight must not register a plugin afterwards
	s.plugins.Close()
	s.songRefs.Close()
	_ = s.db.Close()
	return err
}

// Close stops background work and the HTTP server.
func (s *Server) Close() error {
	return s.Shutdown(context.Background())
}

func (s *Server) Handler() http.Handler { return s.http.Handler }

func corsOriginAllowed(origin string) bool {
	switch origin {
	case "tauri://localhost",
		"http://tauri.localhost",
		"https://tauri.localhost",
		"http://localhost:1420",
		"http://127.0.0.1:1420",
		"https://localhost",
		"http://localhost":
		return true
	default:
		return strings.HasSuffix(origin, "://localhost") || strings.HasSuffix(origin, "://tauri.localhost")
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /mcp is not a browser API. A preflight must not be answered here,
		// or the browser would be allowed to send the real request.
		if r.URL.Path == "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if corsOriginAllowed(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		// X-OpenTone-Session / X-OpenTone-Actor: who is writing (api/actor.go).
		// Every custom header the front end sends must be listed here, or the
		// browser drops the request at the preflight (D-42).
		w.Header().Set("Access-Control-Allow-Headers", "X-Token, Range, Content-Type, X-OpenTone-Session, X-OpenTone-Actor")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Range, Accept-Ranges, Content-Length")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Token")
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		// The external agent credential is deliberately not accepted here (D-31).
		if !s.isMainToken(tok) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handlePlatforms(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.providers.Infos())
}

func (s *Server) readSongBody(r *http.Request) (*util.Song, error) {
	song, _, err := readSongPayload(r)
	return song, err
}

// readSongPayload decodes a song body and keeps the raw song object.
// A wrapper {"song":...} and a bare song object are both accepted.
func readSongPayload(r *http.Request) (*util.Song, json.RawMessage, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	var wrap struct {
		Song json.RawMessage `json:"song"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, nil, err
	}
	raw := data
	if len(wrap.Song) != 0 {
		raw = wrap.Song
	}
	song, err := util.DecodeSongJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	return song, raw, nil
}

// WatchStdin exits the process when stdin is closed (parent gone).
func WatchStdin() {
	go func() {
		buf := make([]byte, 1)
		for {
			_, err := os.Stdin.Read(buf)
			if err != nil {
				os.Exit(0)
			}
		}
	}()
}
