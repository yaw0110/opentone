package api

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// seedKey is the kv mark that this database has been through seedDefaults. It is written once and
// never cleared: a user who uninstalls the bundled source does not get it back at the next start.
const seedKey = "defaults_seeded"

// seedMark is the value under seedKey: when it ran and what it installed (empty for a database that
// already had sources of its own).
type seedMark struct {
	At        int64    `json:"at"`
	Installed []string `json:"installed"`
}

// seedDefaults gives a new installation something to listen to: the first start on a database that
// never had a 音源插件 (and has no subscription) installs the sources carried in the binary
// (plugin.Builtins: Jamendo), enabled, as an ordinary plugin the user can switch off or uninstall.
// Anything else — an existing library, a second start — only gets the mark.
//
// It runs inside New, before the server listens: nothing else touches config.toml yet, so the
// install's enableNewPlatform needs no lock here.
func (s *Server) seedDefaults() {
	if raw, err := s.db.GetState(seedKey); err != nil || raw != nil {
		if err != nil {
			log.Printf("seed: %v", err)
		}
		return
	}
	mark := seedMark{At: time.Now().UnixMilli(), Installed: []string{}}
	rows, err := s.db.PluginRowsEver()
	if err != nil {
		log.Printf("seed: %v", err)
		return
	}
	if rows == 0 && len(s.feedFile.List()) == 0 {
		for _, b := range plugin.Builtins() {
			if err := s.installBuiltin(b.ID); err != nil {
				// not marked: a start that could not install tries again next time
				log.Printf("seed: %s: %v", b.ID, err)
				return
			}
			mark.Installed = append(mark.Installed, b.ID)
		}
	}
	b, _ := json.Marshal(mark)
	if err := s.db.SetState(seedKey, b); err != nil {
		log.Printf("seed: %v", err)
	}
}

// installBuiltin installs one bundled source the way the import does (inspect, then install the
// staged bytes), recorded as installed by the system.
func (s *Server) installBuiltin(id string) error {
	src, ok := plugin.BuiltinSource(id)
	if !ok {
		return plugin.ErrNotInstalled
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pv, err := s.plugins.Inspect(ctx, plugin.InspectInput{Text: src, Origin: plugin.OriginBuiltin})
	if err != nil {
		return err
	}
	_, err = s.plugins.Install(pv.StageID, store.ActorSystem)
	return err
}
