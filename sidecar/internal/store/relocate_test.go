package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRelocateDBCopiesAndKeepsBackup(t *testing.T) {
	oldPath := filepath.Join(t.TempDir(), "opentone.db")
	db, err := Open(oldPath)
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
	if err := RelocateDB(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old db still at original path: %v", err)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(oldPath + suf); !os.IsNotExist(err) {
			t.Fatalf("old %s still at original path: %v", suf, err)
		}
	}
	backups, err := filepath.Glob(oldPath + ".migrated-*")
	if err != nil || len(backups) == 0 {
		t.Fatalf("backup missing: %v %v", backups, err)
	}
	assertState(t, newPath, `{"v":1}`)
	assertState(t, backups[0], `{"v":1}`)

	if _, err := os.Stat(filepath.Join(filepath.Dir(newPath), "opentone.db.tmp")); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind: %v", err)
	}
}

func TestRelocateDBIncludesUncheckpointedWAL(t *testing.T) {
	oldPath := filepath.Join(t.TempDir(), "opentone.db")
	dsn := "file:" + oldPath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE t (v TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO t VALUES ('only-wal')`); err != nil {
		t.Fatal(err)
	}
	main, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(oldPath + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if len(wal) == 0 {
		t.Fatal("expected wal frames")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Close checkpoints. Put the pre-close main+wal back so the row exists only in the WAL.
	if err := os.WriteFile(oldPath, main, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath+"-wal", wal, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(oldPath + "-shm")

	newPath := filepath.Join(t.TempDir(), "opentone", "opentone.db")
	if err := RelocateDB(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	got := queryOne(t, newPath, `SELECT v FROM t`)
	if got != "only-wal" {
		t.Fatalf("new db %q", got)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old db not backed up: %v", err)
	}
}

func TestRelocateDBExistingNewIsUntouched(t *testing.T) {
	oldPath := filepath.Join(t.TempDir(), "opentone.db")
	newPath := filepath.Join(t.TempDir(), "opentone", "opentone.db")
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath+"-wal", []byte("wal"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RelocateDB(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(newPath)
	if err != nil || string(got) != "new" {
		t.Fatalf("new file changed: %q %v", got, err)
	}
	old, err := os.ReadFile(oldPath)
	if err != nil || string(old) != "old" {
		t.Fatalf("old file changed: %q %v", old, err)
	}
	wal, err := os.ReadFile(oldPath + "-wal")
	if err != nil || string(wal) != "wal" {
		t.Fatalf("old wal changed: %q %v", wal, err)
	}
}

func TestRelocateDBMissingOld(t *testing.T) {
	newPath := filepath.Join(t.TempDir(), "opentone.db")
	if err := RelocateDB(filepath.Join(t.TempDir(), "missing.db"), newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("created new from nothing: %v", err)
	}
}

func assertState(t *testing.T, path, want string) {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.GetState("player")
	if err != nil || string(got) != want {
		t.Fatalf("%s state %s %v", path, got, err)
	}
}

func queryOne(t *testing.T, path, q string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow(q).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}
