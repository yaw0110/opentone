package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A database written before the sources column (user_version 12) keeps working: an old row reads as a
// single source (id = plugin_id), and SavePlugin updates it in place.
func TestPluginSourcesMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opentone.db")
	prev := -1
	for i, m := range migrations {
		if strings.Contains(m, "ADD COLUMN sources") {
			prev = i
		}
	}
	if prev < 0 {
		t.Fatal("sources migration not found")
	}
	raw, err := sqlOpenBare(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < prev; i++ {
		if _, err := raw.Exec(migrations[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, prev)); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO plugins (plugin_id, name, version, api, hosts, sha256, origin, source_url,
		update_url, download_url, enabled, installed_at, created_by, updated_at, updated_by)
		VALUES ('old', '旧音源', '1.0.0', 1, '["a.example"]', 'sha', 'file', '', '', '', 1, 42, 'user', 42, 'user')`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version = %d (%v), want %d", v, err, len(migrations))
	}
	row, err := db.LivePlugin("old")
	if err != nil || row == nil {
		t.Fatalf("row %+v %v", row, err)
	}
	if len(row.Sources) != 0 {
		t.Fatalf("an old row has no sources list: %+v", row.Sources)
	}
	if got := row.SourcesOf(); len(got) != 1 || got[0].ID != "old" || got[0].Name != "旧音源" || got[0].Hosts[0] != "a.example" {
		t.Fatalf("old row as a source: %+v", got)
	}
	if _, err := db.SavePlugin(PluginRow{PluginID: "old", Name: "旧音源", Version: "2.0.0", API: 2,
		Hosts: []string{"a.example", "b.example"},
		Sources: []PluginSource{{ID: "alpha", Name: "甲", Hosts: []string{"a.example"}},
			{ID: "beta", Name: "乙", Hosts: []string{"b.example"}}},
		SHA256: "sha2", Origin: "file"}, "mcp:test"); err != nil {
		t.Fatal(err)
	}
	row, err = db.LivePlugin("old")
	if err != nil || len(row.Sources) != 2 || row.Sources[1].ID != "beta" || !row.Enabled || row.CreatedBy != "user" {
		t.Fatalf("after save %+v %v", row, err)
	}
}
