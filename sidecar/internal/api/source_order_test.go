package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/local"
	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// A fresh library installs Jamendo (builtin) first; the user's own plugin and the local library join
// later. Without a saved platformOrder the default is local, then the user's sources in the order they
// were written, then the bundled plugin.
func TestDefaultSourceOrder(t *testing.T) {
	dir := t.TempDir()
	s := seedStart(t, dir, true)
	defer seedStop(t, s)

	pv, err := s.plugins.Inspect(context.Background(), plugin.InspectInput{Text: multiPlugin("1.0.0", ""), Origin: plugin.OriginFile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.plugins.Install(pv.StageID, store.ActorUser); err != nil {
		t.Fatal(err)
	}
	// the local source joins the registry as it does at start when folders are set, before any order is saved
	s.providers.Replace(local.NewProvider(s.db))

	want := []string{"local", "alpha", "beta", "jamendo-cc"}
	if got := s.platformOrder(); !slices.Equal(got, want) {
		t.Fatalf("platformOrder %v, want %v", got, want)
	}

	req := httptest.NewRequest("GET", "/api/platforms", nil)
	req.Header.Set("X-Token", "t")
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("/api/platforms %d %s", rr.Code, rr.Body.String())
	}
	var plats []provider.Info
	if err := json.Unmarshal(rr.Body.Bytes(), &plats); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(plats))
	for _, p := range plats {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("/api/platforms order %v, want %v", ids, want)
	}
	if last := plats[len(plats)-1]; last.Origin != plugin.OriginBuiltin {
		t.Fatalf("the bundled source says its origin: %+v", last)
	}
	// every source of an @api 2 pack carries the plugin's origin
	for _, p := range plats[1:3] {
		if p.PluginID != "demo-pack" || p.Origin != plugin.OriginFile {
			t.Fatalf("a source of the user's pack: %+v", p)
		}
	}

	// a saved order wins for the ids it names; the rest keep the default order
	cfg := s.cfg.Get()
	cfg.PlatformOrder = []string{"jamendo-cc", "alpha"}
	if err := s.cfg.Put(cfg); err != nil {
		t.Fatal(err)
	}
	want = []string{"jamendo-cc", "alpha", "local", "beta"}
	if got := s.platformOrder(); !slices.Equal(got, want) {
		t.Fatalf("saved order %v, want %v", got, want)
	}
}
