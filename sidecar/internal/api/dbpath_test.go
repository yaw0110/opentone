package api_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/api"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

func TestExplicitDataDirKeepsDatabase(t *testing.T) {
	_, _, data := newServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	if _, err := os.Stat(filepath.Join(data, "opentone.db")); err != nil {
		t.Fatal(err)
	}
}

func TestNewMigratesDatabase(t *testing.T) {
	old := filepath.Join(t.TempDir(), "opentone.db")
	db, err := store.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetState("player", json.RawMessage(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(t.TempDir(), "opentone", "opentone.db")
	data := filepath.Join(t.TempDir(), "data")
	srv, err := api.New(api.Options{
		Token:         "t",
		Config:        filepath.Join(t.TempDir(), "config.toml"),
		DataDir:       data,
		DBPath:        newPath,
		MigrateDBFrom: old,
		Registry:      provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old db remains at original path: %v", err)
	}
	backups, err := filepath.Glob(old + ".migrated-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup: %v %v", backups, err)
	}
	if _, err := os.Stat(filepath.Join(data, "opentone.db")); !os.IsNotExist(err) {
		t.Fatalf("db also created in data dir: %v", err)
	}
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, err := store.Open(newPath)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	v, err := again.GetState("player")
	if err != nil || string(v) != `{"v":1}` {
		t.Fatalf("state %s %v", v, err)
	}
}

func TestMigrateFailureKeepsOldDatabase(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		migrateFailureKeepsOld(t, func(string, string) error { return errors.New("copy failed") }, nil)
	})
	t.Run("integrity", func(t *testing.T) {
		migrateFailureKeepsOld(t, nil, func(string) error { return errors.New("integrity_check: bad") })
	})
}

func migrateFailureKeepsOld(t *testing.T, copyFn func(string, string) error, verifyFn func(string) error) {
	t.Helper()
	store.SetRelocateHooksForTest(copyFn, verifyFn)
	t.Cleanup(func() { store.SetRelocateHooksForTest(nil, nil) })

	old := filepath.Join(t.TempDir(), "opentone.db")
	db, err := store.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetState("player", json.RawMessage(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	newDir := filepath.Join(t.TempDir(), "opentone")
	newPath := filepath.Join(newDir, "opentone.db")
	data := filepath.Join(t.TempDir(), "data")
	srv, err := api.New(api.Options{
		Token:         "t",
		Config:        filepath.Join(t.TempDir(), "config.toml"),
		DataDir:       data,
		DBPath:        newPath,
		MigrateDBFrom: old,
		Registry:      provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	rr := doReq(t, srv.Handler(), "GET", "/api/state/player", "t", nil)
	if rr.Code != 200 || rr.Body.String() != `{"v":1}` {
		t.Fatalf("running server state %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, srv.Handler(), "PUT", "/api/state/marker", "t", map[string]int{"n": 2}); rr.Code != 204 {
		t.Fatalf("put %d %s", rr.Code, rr.Body.String())
	}
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("new db created on failure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "opentone.db.tmp")); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind: %v", err)
	}
	again, err := store.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	v, err := again.GetState("player")
	if err != nil || string(v) != `{"v":1}` {
		t.Fatalf("old player %s %v", v, err)
	}
	m, err := again.GetState("marker")
	if err != nil || string(m) != `{"n":2}` {
		t.Fatalf("write landed outside the old db: %s %v", m, err)
	}
}
