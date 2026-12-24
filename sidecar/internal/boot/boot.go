package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/discover"
	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/logsink"
)

// Options starts the local HTTP API. Empty Config/DataDir use platform defaults
// unless RootDir is set (mobile / embedded), which places both under RootDir.
type Options struct {
	Port    int
	Token   string
	Config  string
	DataDir string
	RootDir string
	// Detector finds the local model services (GET /api/agent/detect); nil asks the two fixed
	// addresses. Only the desktop sidecar's testing switches set it.
	Detector *discover.Detector
	// NoDefaultSources skips installing the bundled source on a first start (api.Options.SeedDefaults).
	// Only the desktop sidecar's testing switch sets it.
	NoDefaultSources bool
	// UpdateURL replaces GitHub as the update check's source (api.Options.UpdateURL).
	// Only the desktop sidecar's testing switch sets it.
	UpdateURL string
}

type Ready struct {
	Event string `json:"event"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type Handle struct {
	srv *api.Server
	URL string
	// closeLog puts the standard logger back to plain stderr and closes the log file.
	closeLog func()
}

var (
	mu      sync.Mutex
	current *Handle
)

func (o Options) resolve() Options {
	out := o
	if out.RootDir != "" {
		if out.Config == "" {
			out.Config = filepath.Join(out.RootDir, "config.toml")
		}
		if out.DataDir == "" {
			out.DataDir = filepath.Join(out.RootDir, "data")
		}
	}
	if out.Config == "" {
		out.Config = config.DefaultConfigPath()
	}
	if out.DataDir == "" {
		out.DataDir = config.DefaultDataDir()
	}
	return out
}

// Start listens on 127.0.0.1 and returns ready metadata. A previous instance is stopped.
func Start(opts Options) (*Ready, error) {
	mu.Lock()
	defer mu.Unlock()
	if current != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = current.srv.Shutdown(ctx)
		cancel()
		current.closeLog()
		current = nil
	}

	dbPath := ""
	// Desktop default only. An explicit --data, or mobile RootDir, keeps the db in the data dir.
	if opts.RootDir == "" && opts.DataDir == "" && config.RootDir() == "" {
		dbPath = config.DesktopDBPath()
	}
	opts = opts.resolve()
	prevRoot := config.RootDir()
	if opts.RootDir != "" {
		config.SetRootDir(opts.RootDir)
	}
	restoreRoot := func() {
		if opts.RootDir != "" {
			config.SetRootDir(prevRoot)
		}
	}

	// The log goes to stderr and to <data dir>/logs/sidecar.log, scrubbed of keys and tokens (H1e).
	closeLog, logErr := logsink.Setup(opts.DataDir)
	if logErr != nil {
		log.Printf("log file unavailable: %v", logErr)
	}
	srv, err := api.New(api.Options{
		Port:     opts.Port,
		Token:    opts.Token,
		Config:   opts.Config,
		DataDir:  opts.DataDir,
		DBPath:   dbPath,
		Detector: opts.Detector,
		// the app itself (desktop sidecar, phone library) always seeds; api tests build api.New directly
		SeedDefaults: !opts.NoDefaultSources,
		UpdateURL:    opts.UpdateURL,
	})
	if err != nil {
		restoreRoot()
		closeLog()
		return nil, err
	}
	logsink.AddSecret(srv.Token())
	url, err := srv.ListenAndServe(opts.Port)
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
		restoreRoot()
		closeLog()
		return nil, err
	}
	current = &Handle{srv: srv, URL: url, closeLog: closeLog}
	return &Ready{Event: "ready", URL: url, Token: srv.Token()}, nil
}

// Stop shuts down the embedded server started by Start.
func Stop() error {
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := current.srv.Shutdown(ctx)
	current.closeLog()
	current = nil
	config.SetRootDir("")
	return err
}

// ReadyJSON is a convenience for FFI / stdout.
func ReadyJSON(r *Ready) string {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Sprintf(`{"event":"error","error":%q}`, err.Error())
	}
	return string(b)
}
