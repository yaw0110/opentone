package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// seedStart opens (or reopens) the server on dir the way the app does: with the default source on.
func seedStart(t *testing.T, dir string, seed bool) *Server {
	t.Helper()
	s, err := New(Options{Token: "t", Config: newTestConfig(t, dir), DataDir: filepath.Join(dir, "data"), SeedDefaults: seed})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func seedStop(t *testing.T, s *Server) {
	t.Helper()
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func seedIDs(s *Server) []string {
	ids := []string{}
	for _, p := range s.plugins.List() {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestSeedDefaultsInstallsBundledSourceOnce(t *testing.T) {
	dir := t.TempDir()
	s := seedStart(t, dir, true)
	list := s.plugins.List()
	if len(list) != 1 || list[0].ID != "jamendo-cc" {
		t.Fatalf("a first start installs the bundled source, got %v", seedIDs(s))
	}
	p := list[0]
	if !p.Enabled || !p.Running || p.Origin != plugin.OriginBuiltin || p.CreatedBy != store.ActorSystem {
		t.Fatalf("enabled, running, origin builtin, installed by the system: %+v", p)
	}
	if _, ok := s.providers.Get("jamendo-cc"); !ok {
		t.Fatal("the source is registered: it shows in /api/platforms and takes part in search")
	}
	raw, err := s.db.GetState(seedKey)
	if err != nil || raw == nil {
		t.Fatalf("the mark is written: %s %v", raw, err)
	}
	var mark seedMark
	if json.Unmarshal(raw, &mark) != nil || len(mark.Installed) != 1 || mark.Installed[0] != "jamendo-cc" {
		t.Fatalf("mark = %s", raw)
	}
	seedStop(t, s)

	// a second start changes nothing
	s = seedStart(t, dir, true)
	if got := seedIDs(s); len(got) != 1 || got[0] != "jamendo-cc" {
		t.Fatalf("second start: %v", got)
	}
	// uninstalled by the user: it does not come back
	if err := s.plugins.Uninstall("jamendo-cc", store.ActorUser); err != nil {
		t.Fatal(err)
	}
	seedStop(t, s)
	s = seedStart(t, dir, true)
	defer seedStop(t, s)
	if got := seedIDs(s); len(got) != 0 {
		t.Fatalf("an uninstalled default source must not be installed again: %v", got)
	}
}

func TestSeedDefaultsLeavesAnExistingLibraryAlone(t *testing.T) {
	dir := t.TempDir()
	// an installation from before this version: one plugin of the user's own, later uninstalled
	s := seedStart(t, dir, false)
	if raw, _ := s.db.GetState(seedKey); raw != nil {
		t.Fatalf("without SeedDefaults nothing is marked: %s", raw)
	}
	pv, err := s.plugins.Inspect(context.Background(), pluginInspect(testPlugin("1.0.0", "https://demo.example")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.plugins.Install(pv.StageID, store.ActorUser); err != nil {
		t.Fatal(err)
	}
	if err := s.plugins.Uninstall("demo", store.ActorUser); err != nil {
		t.Fatal(err)
	}
	seedStop(t, s)

	s = seedStart(t, dir, true)
	if got := seedIDs(s); len(got) != 0 {
		t.Fatalf("a database that had plugins before is not given the default source: %v", got)
	}
	raw, _ := s.db.GetState(seedKey)
	var mark seedMark
	if raw == nil || json.Unmarshal(raw, &mark) != nil || len(mark.Installed) != 0 {
		t.Fatalf("it is still marked, with nothing installed: %s", raw)
	}
	seedStop(t, s)
}

// offlineTransport fails every request: the subscriber test must not go to feeds.example.
type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline test")
}

func TestSeedDefaultsSkipsASubscriber(t *testing.T) {
	dir := t.TempDir()
	// the subscription is loaded in the background at start; keep it off the network
	testFetchClient = &http.Client{Transport: offlineTransport{}}
	t.Cleanup(func() { testFetchClient = nil })
	// someone whose sources all come from a subscription has chosen them already
	feeds := `{"feeds":[{"id":"f1","url":"https://feeds.example/plugins.json","approved":{}}]}`
	if err := os.WriteFile(filepath.Join(dir, "plugin-feeds.json"), []byte(feeds), 0o600); err != nil {
		t.Fatal(err)
	}
	s := seedStart(t, dir, true)
	defer seedStop(t, s)
	if got := seedIDs(s); len(got) != 0 {
		t.Fatalf("a subscriber is not given the default source: %v", got)
	}
	if raw, _ := s.db.GetState(seedKey); raw == nil {
		t.Fatal("marked all the same")
	}
}
