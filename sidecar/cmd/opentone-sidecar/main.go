package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/yaw0110/opentone/sidecar/internal/agent/discover"
	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/boot"
	"github.com/yaw0110/opentone/sidecar/internal/cli"
	"github.com/yaw0110/opentone/sidecar/internal/mcpbridge"
	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/sharecmd"
)

func main() {
	// Subcommands key off argv[1], not the executable name, so a copy named
	// `opentone` accepts the same words as `opentone-sidecar`.
	if code, ok := subcommand(os.Args); ok {
		os.Exit(code)
	}
	port := flag.Int("port", 0, "listen port (0 = random)")
	token := flag.String("token", "", "auth token (empty = generate)")
	cfgPath := flag.String("config", "", "config.toml path")
	dataDir := flag.String("data", "", "cache/data directory")
	// Hidden: lets 音源插件 and the cover proxy reach loopback (fake upstreams in tests and e2e).
	allowLoopback := flag.Bool("plugin-allow-loopback", false, "testing only")
	// Hidden: where GET /api/agent/detect looks for Ollama / LM Studio (the e2e runs a fake local model
	// on another port). Behaviour only: no route, field or tool tells the app.
	detectOllama := flag.String("agent-detect-ollama", "", "testing only")
	detectLM := flag.String("agent-detect-lmstudio", "", "testing only")
	// Hidden: a first start does not install the bundled source (Jamendo), so the e2e starts from
	// nothing and stays offline.
	noDefaults := flag.Bool("no-default-sources", false, "testing only")
	// Hidden: where the update check reads the latest release instead of GitHub (the e2e serves a
	// fake one, so no run reaches the network).
	updateURL := flag.String("update-url", "", "testing only")
	flag.Parse()
	if *updateURL != "" {
		log.Printf("update-url: update check reads %s (testing only)", *updateURL)
	}
	if *allowLoopback {
		netguard.SetAllowLoopback(true)
		log.Printf("plugin-allow-loopback: loopback reachable by plugins (testing only)")
	}
	var detector *discover.Detector
	if *detectOllama != "" || *detectLM != "" {
		detector = discover.NewOverrides(*detectOllama, *detectLM)
		if d := detector.OllamaOverride; d != "" {
			log.Printf("agent-detect-ollama: Ollama looked for at %s (testing only)", d)
		}
		if d := detector.LMOverride; d != "" {
			log.Printf("agent-detect-lmstudio: LM Studio looked for at %s (testing only)", d)
		}
	}

	api.WatchStdin()

	ready, err := boot.Start(boot.Options{
		Port:             *port,
		Token:            *token,
		Config:           *cfgPath,
		DataDir:          *dataDir,
		Detector:         detector,
		NoDefaultSources: *noDefaults,
		UpdateURL:        *updateURL,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init: %v\n", err)
		os.Exit(1)
	}

	line, _ := json.Marshal(ready)
	fmt.Println(string(line))

	// boot.Start already pointed the logger at stderr and <data dir>/logs/sidecar.log (scrubbed).
	log.Printf("listening on %s", ready.URL)
	select {}
}

// subcommand handles mcp, tools, tool, and share. ok is false when args should start the server.
func subcommand(args []string) (int, bool) {
	if len(args) < 2 {
		return 0, false
	}
	switch args[1] {
	case "mcp":
		return mcpbridge.Main(args[2:]), true
	case "tools", "tool":
		return cli.Main(args[1:]), true
	case "share":
		return sharecmd.Main(args[2:]), true
	default:
		return 0, false
	}
}
