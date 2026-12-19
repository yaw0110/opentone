package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// PluginRow is one installed 音源插件 (table plugins). The JS file itself lives in
// <data dir>/plugins/<plugin_id>.js; sha256 pins it to what the user confirmed.
type PluginRow struct {
	Seq       int64
	PluginID  string
	Name      string
	Version   string
	API       int
	Hosts     []string
	SHA256    string
	Origin    string // file | url | text
	SourceURL string
	// UpdateURL / DownloadURL are the @updateURL / @downloadURL of the plugin's header. Nothing fetches
	// them yet (PLUGIN-SPEC §2, @updateURL); a plugin installed from a link without them keeps that link in
	// SourceURL instead.
	UpdateURL   string
	DownloadURL string
	// Sources is what the plugin provides: one entry per 音源 (@api 2), or just the plugin itself
	// (@api 1, and rows written before that column existed).
	Sources     []PluginSource
	Enabled     bool
	InstalledAt int64
	CreatedBy   string
	UpdatedAt   int64
	UpdatedBy   string
}

const pluginCols = `seq, plugin_id, name, version, api, hosts, sha256, origin, source_url, update_url,
	download_url, sources, enabled, installed_at, created_by, updated_at, updated_by`

// PluginSource is one 音源 a plugin provides (the sources column of the plugins table).
type PluginSource struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Hosts []string `json:"hosts"`
}

func scanPlugin(sc interface{ Scan(...any) error }) (PluginRow, error) {
	var r PluginRow
	var hosts, sources string
	var enabled int
	err := sc.Scan(&r.Seq, &r.PluginID, &r.Name, &r.Version, &r.API, &hosts, &r.SHA256, &r.Origin, &r.SourceURL,
		&r.UpdateURL, &r.DownloadURL, &sources, &enabled, &r.InstalledAt, &r.CreatedBy, &r.UpdatedAt, &r.UpdatedBy)
	if err != nil {
		return r, err
	}
	r.Enabled = enabled != 0
	_ = json.Unmarshal([]byte(hosts), &r.Hosts)
	if r.Hosts == nil {
		r.Hosts = []string{}
	}
	_ = json.Unmarshal([]byte(sources), &r.Sources)
	return r, nil
}

// SourcesOf is what the plugin provides: the stored list, or the plugin itself as its one source
// (an @api 1 plugin, and any row saved before the sources column).
func (r PluginRow) SourcesOf() []PluginSource {
	if len(r.Sources) > 0 {
		return r.Sources
	}
	return []PluginSource{{ID: r.PluginID, Name: r.Name, Hosts: r.Hosts}}
}

// LivePlugins lists installed plugins in install order.
func (s *DB) LivePlugins() ([]PluginRow, error) {
	rows, err := s.db.Query(`SELECT ` + pluginCols + ` FROM plugins WHERE deleted_at IS NULL ORDER BY installed_at, seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PluginRow
	for rows.Next() {
		r, err := scanPlugin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LivePlugin returns the installed plugin id, or nil.
func (s *DB) LivePlugin(id string) (*PluginRow, error) {
	r, err := scanPlugin(s.db.QueryRow(`SELECT `+pluginCols+` FROM plugins WHERE plugin_id = ? AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// PluginRowsEver counts every row of plugins, uninstalled ones included: zero means this database
// never had a 音源插件 (the first start seeds the bundled one only then).
func (s *DB) PluginRowsEver() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM plugins`).Scan(&n)
	return n, err
}

// savePlugin writes r.PluginID through ex: update in place, else insert enabled.
func savePlugin(ex execer, r PluginRow, by string) error {
	now := time.Now().UnixMilli()
	hosts, _ := json.Marshal(r.Hosts)
	if r.Hosts == nil {
		hosts = []byte("[]")
	}
	sources, _ := json.Marshal(r.Sources)
	if r.Sources == nil {
		sources = []byte("[]")
	}
	res, err := ex.Exec(`UPDATE plugins SET name = ?, version = ?, api = ?, hosts = ?, sha256 = ?, origin = ?,
		source_url = ?, update_url = ?, download_url = ?, sources = ?, updated_at = ?, updated_by = ?
		WHERE plugin_id = ? AND deleted_at IS NULL`,
		r.Name, r.Version, r.API, string(hosts), r.SHA256, r.Origin, r.SourceURL, r.UpdateURL, r.DownloadURL,
		string(sources), now, by, r.PluginID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = ex.Exec(`INSERT INTO plugins (plugin_id, name, version, api, hosts, sha256, origin, source_url,
			update_url, download_url, sources, enabled, installed_at, created_by, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
			r.PluginID, r.Name, r.Version, r.API, string(hosts), r.SHA256, r.Origin, r.SourceURL, r.UpdateURL,
			r.DownloadURL, string(sources), now, by, now, by)
	}
	return err
}

// SavePlugin installs r.PluginID: the live row is updated in place (upgrade / reinstall /
// downgrade keep installed_at, created_by and enabled), otherwise a new row is inserted enabled.
func (s *DB) SavePlugin(r PluginRow, by string) (PluginRow, error) {
	if err := savePlugin(s.db, r, by); err != nil {
		return PluginRow{}, err
	}
	got, err := s.LivePlugin(r.PluginID)
	if err != nil || got == nil {
		return PluginRow{}, errors.Join(err, errors.New("plugin row missing after save"))
	}
	return *got, nil
}

// SavePluginTakingOver installs r and soft-deletes the single-source plugins it takes over in one
// transaction: either the new row and every removal happen, or nothing does.
func (s *DB) SavePluginTakingOver(r PluginRow, by string, takeover []string) (PluginRow, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return PluginRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := savePlugin(tx, r, by); err != nil {
		return PluginRow{}, err
	}
	now := time.Now().UnixMilli()
	for _, id := range takeover {
		if _, err := tx.Exec(`UPDATE plugins SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
			WHERE plugin_id = ? AND deleted_at IS NULL`, now, by, now, by, id); err != nil {
			return PluginRow{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return PluginRow{}, err
	}
	got, err := s.LivePlugin(r.PluginID)
	if err != nil || got == nil {
		return PluginRow{}, errors.Join(err, errors.New("plugin row missing after save"))
	}
	return *got, nil
}

// SetPluginEnabled switches the live row; false when no plugin id is installed.
func (s *DB) SetPluginEnabled(id string, enabled bool, by string) (bool, error) {
	v := 0
	if enabled {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE plugins SET enabled = ?, updated_at = ?, updated_by = ?
		WHERE plugin_id = ? AND deleted_at IS NULL`, v, time.Now().UnixMilli(), by, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SoftDeletePlugin uninstalls id (the row stays, marked deleted); false when it is not installed.
func (s *DB) SoftDeletePlugin(id, by string) (bool, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`UPDATE plugins SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE plugin_id = ? AND deleted_at IS NULL`, now, by, now, by, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ---------- ot.store (plugin key/value, in kv under plugin:<id>:) ----------

type pluginKV struct {
	V   string `json:"v"`
	Exp int64  `json:"exp,omitempty"` // unix ms; 0 = never
}

// PluginKVGet returns a live value; expired values read as missing.
func (s *DB) PluginKVGet(key string) (string, bool, error) {
	raw, err := s.GetState(key)
	if err != nil || raw == nil {
		return "", false, err
	}
	var e pluginKV
	if json.Unmarshal(raw, &e) != nil {
		return "", false, nil
	}
	if e.Exp > 0 && time.Now().UnixMilli() >= e.Exp {
		return "", false, nil
	}
	return e.V, true, nil
}

// PluginKVSet stores value under key; zero exp never expires.
func (s *DB) PluginKVSet(key, value string, exp time.Time) error {
	e := pluginKV{V: value}
	if !exp.IsZero() {
		e.Exp = exp.UnixMilli()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return s.SetState(key, b)
}

// PluginKVDelete removes one key (kv is internal state, deleted physically).
func (s *DB) PluginKVDelete(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
	return err
}

// PluginKVPrefixBytes is the space keys under prefix take (key + stored value), expired ones included.
func (s *DB) PluginKVPrefixBytes(prefix string) (int, error) {
	var n sql.NullInt64
	err := s.db.QueryRow(`SELECT SUM(length(CAST(key AS BLOB)) + length(CAST(value AS BLOB))) FROM kv
		WHERE substr(key, 1, ?) = ?`, len(prefix), prefix).Scan(&n)
	return int(n.Int64), err
}

// PluginKVDeletePrefix clears a plugin's whole store (uninstall).
func (s *DB) PluginKVDeletePrefix(prefix string) error {
	if prefix == "" {
		return errors.New("empty prefix")
	}
	_, err := s.db.Exec(`DELETE FROM kv WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	return err
}
