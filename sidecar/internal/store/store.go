// Package store is the sidecar's local SQLite database: download progress, user playlists,
// play history, the blacklist, and small key/value app state.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/rules"

	_ "modernc.org/sqlite"
)

// historyCap bounds the live play_history; older plays are soft-deleted.
var historyCap = 5000

// Each entry upgrades the schema by one version (PRAGMA user_version). Never edit a shipped entry.
var migrations = []string{
	`CREATE TABLE downloads (
		id          TEXT PRIMARY KEY,
		kind        TEXT NOT NULL,
		status      TEXT NOT NULL,
		stage       TEXT NOT NULL,
		progress    REAL NOT NULL,
		notified    TEXT NOT NULL DEFAULT '',
		created_at  INTEGER NOT NULL,
		finished_at INTEGER,
		data        TEXT NOT NULL
	);
	CREATE INDEX downloads_created ON downloads(created_at);

	CREATE TABLE playlists (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		position   INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE playlist_songs (
		playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
		song_key    TEXT NOT NULL,
		position    INTEGER NOT NULL,
		song        TEXT NOT NULL,
		PRIMARY KEY (playlist_id, song_key)
	);

	CREATE TABLE play_history (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		song_key  TEXT NOT NULL,
		song      TEXT NOT NULL,
		played_at INTEGER NOT NULL
	);
	CREATE INDEX play_history_key ON play_history(song_key, played_at);

	CREATE TABLE kv (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// Unplayable songs awaiting a user-confirmed alternate source, plus confirmed maps.
	`CREATE TABLE source_map_pending (
		from_key   TEXT PRIMARY KEY,
		from_song  TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE source_maps (
		from_key   TEXT PRIMARY KEY,
		from_song  TEXT NOT NULL,
		to_song    TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// Keywords and songs the user never wants offered. Replaces the blacklist kv blob.
	`CREATE TABLE blacklist_keywords (
		keyword    TEXT PRIMARY KEY,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE blacklist_songs (
		song_key   TEXT PRIMARY KEY,
		source     TEXT NOT NULL,
		id         TEXT NOT NULL,
		name       TEXT NOT NULL,
		artist     TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);`,
	// Raw match candidates (filtered again on read) and in-trial substitutes.
	`CREATE TABLE match_candidates (
		from_key   TEXT PRIMARY KEY,
		candidates TEXT NOT NULL,
		matched_at INTEGER NOT NULL
	);
	CREATE TABLE source_map_trials (
		from_key   TEXT PRIMARY KEY,
		from_song  TEXT NOT NULL,
		to_song    TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);`,
	// User filter rules. Keyword and song blacklists stay in their own tables
	// and are applied as builtin rules at read time, not copied here.
	`CREATE TABLE filter_rules (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		enabled    INTEGER NOT NULL,
		match_mode TEXT NOT NULL,
		action     TEXT NOT NULL,
		conditions TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);`,
	// song_ref → song, so refs handed to agents survive a restart. Pruned by age and count.
	`CREATE TABLE song_refs (
		ref        TEXT PRIMARY KEY,
		song       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX song_refs_updated ON song_refs(updated_at);`,
	// In-app agent conversations. payload is the OpenAI message plus a ui part
	// the model never sees.
	`CREATE TABLE agent_sessions (
		id         TEXT PRIMARY KEY,
		title      TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX agent_sessions_updated ON agent_sessions(updated_at);
	CREATE TABLE agent_messages (
		session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
		seq        INTEGER NOT NULL,
		role       TEXT NOT NULL,
		payload    TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (session_id, seq)
	);`,
	// Per-playlist display sort: "", default, added, name, artist, duration.
	`ALTER TABLE playlists ADD COLUMN sort TEXT NOT NULL DEFAULT '';`,
	migrationSoftDelete,
	migrationPlugins,
	migrationLocalTracks,
}

// migrationLocalTracks (P4): the local music library. One live row per track_id (a hash of the
// file's absolute path); a file that disappears is soft-deleted, and coming back is a new row.
const migrationLocalTracks = `
CREATE TABLE local_tracks (
	seq         INTEGER PRIMARY KEY AUTOINCREMENT,
	track_id    TEXT NOT NULL,
	path        TEXT NOT NULL,
	size        INTEGER NOT NULL,
	mtime       INTEGER NOT NULL,
	title       TEXT NOT NULL,
	artist      TEXT NOT NULL DEFAULT '',
	album       TEXT NOT NULL DEFAULT '',
	duration    INTEGER NOT NULL DEFAULT 0,
	ext         TEXT NOT NULL,
	has_cover   INTEGER NOT NULL DEFAULT 0,
	lyrics_file TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	created_by  TEXT NOT NULL,
	updated_at  INTEGER NOT NULL,
	updated_by  TEXT NOT NULL,
	deleted_at  INTEGER,
	deleted_by  TEXT
);
CREATE UNIQUE INDEX local_tracks_live ON local_tracks(track_id) WHERE deleted_at IS NULL;
`

// migrationPlugins (P2): installed 音源插件. A live row per plugin_id; reinstalling after an
// uninstall (soft delete) is a new row, upgrading updates the live row in place.
const migrationPlugins = `
CREATE TABLE plugins (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	plugin_id    TEXT NOT NULL,
	name         TEXT NOT NULL,
	version      TEXT NOT NULL,
	api          INTEGER NOT NULL,
	hosts        TEXT NOT NULL DEFAULT '[]',
	sha256       TEXT NOT NULL,
	origin       TEXT NOT NULL,
	source_url   TEXT NOT NULL DEFAULT '',
	enabled      INTEGER NOT NULL DEFAULT 1,
	installed_at INTEGER NOT NULL,
	created_by   TEXT NOT NULL,
	updated_at   INTEGER NOT NULL,
	updated_by   TEXT NOT NULL,
	deleted_at   INTEGER,
	deleted_by   TEXT
);
CREATE UNIQUE INDEX plugins_live ON plugins(plugin_id) WHERE deleted_at IS NULL;
`

// migrationSoftDelete (H1b): every business table gets created_by / updated_at / updated_by /
// deleted_at / deleted_by (deleted_at NULL = live; deleted_at is always unix milliseconds).
// Rows that already exist are attributed to 'system'. Tables whose natural key made a re-add
// collide with a soft-deleted row are rebuilt with an autoincrement id and a unique index over
// live rows only. Only source_maps and kv keep physical deletes.
const migrationSoftDelete = `
ALTER TABLE downloads ADD COLUMN created_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE downloads ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE downloads ADD COLUMN updated_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE downloads ADD COLUMN deleted_at INTEGER;
ALTER TABLE downloads ADD COLUMN deleted_by TEXT;
UPDATE downloads SET updated_at = COALESCE(finished_at, created_at);

ALTER TABLE playlists ADD COLUMN created_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE playlists ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE playlists ADD COLUMN updated_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE playlists ADD COLUMN deleted_at INTEGER;
ALTER TABLE playlists ADD COLUMN deleted_by TEXT;
UPDATE playlists SET updated_at = created_at;

CREATE TABLE playlist_songs_v2 (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	playlist_id TEXT NOT NULL REFERENCES playlists(id),
	song_key    TEXT NOT NULL,
	position    INTEGER NOT NULL,
	song        TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	created_by  TEXT NOT NULL,
	updated_at  INTEGER NOT NULL,
	updated_by  TEXT NOT NULL,
	deleted_at  INTEGER,
	deleted_by  TEXT
);
INSERT INTO playlist_songs_v2 (playlist_id, song_key, position, song, created_at, created_by, updated_at, updated_by)
	SELECT ps.playlist_id, ps.song_key, ps.position, ps.song,
		COALESCE(CASE WHEN json_valid(ps.song) THEN json_extract(ps.song, '$.addedAt') END, p.created_at),
		'system',
		COALESCE(CASE WHEN json_valid(ps.song) THEN json_extract(ps.song, '$.addedAt') END, p.created_at),
		'system'
	FROM playlist_songs ps JOIN playlists p ON p.id = ps.playlist_id
	ORDER BY ps.playlist_id, ps.position;
DROP TABLE playlist_songs;
ALTER TABLE playlist_songs_v2 RENAME TO playlist_songs;
CREATE UNIQUE INDEX playlist_songs_live ON playlist_songs(playlist_id, song_key) WHERE deleted_at IS NULL;
CREATE INDEX playlist_songs_pos ON playlist_songs(playlist_id, position);

ALTER TABLE play_history ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE play_history ADD COLUMN created_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE play_history ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE play_history ADD COLUMN updated_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE play_history ADD COLUMN deleted_at INTEGER;
ALTER TABLE play_history ADD COLUMN deleted_by TEXT;
UPDATE play_history SET created_at = played_at, updated_at = played_at;

CREATE TABLE blacklist_keywords_v2 (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	keyword    TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT
);
INSERT INTO blacklist_keywords_v2 (keyword, created_at, created_by, updated_at, updated_by)
	SELECT keyword, created_at, 'system', created_at, 'system' FROM blacklist_keywords ORDER BY created_at, rowid;
DROP TABLE blacklist_keywords;
ALTER TABLE blacklist_keywords_v2 RENAME TO blacklist_keywords;
CREATE UNIQUE INDEX blacklist_keywords_live ON blacklist_keywords(keyword) WHERE deleted_at IS NULL;

CREATE TABLE blacklist_songs_v2 (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	song_key   TEXT NOT NULL,
	source     TEXT NOT NULL,
	song_id    TEXT NOT NULL,
	name       TEXT NOT NULL,
	artist     TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT
);
INSERT INTO blacklist_songs_v2 (song_key, source, song_id, name, artist, created_at, created_by, updated_at, updated_by)
	SELECT song_key, source, id, name, artist, created_at, 'system', created_at, 'system' FROM blacklist_songs ORDER BY created_at, rowid;
DROP TABLE blacklist_songs;
ALTER TABLE blacklist_songs_v2 RENAME TO blacklist_songs;
CREATE UNIQUE INDEX blacklist_songs_live ON blacklist_songs(song_key) WHERE deleted_at IS NULL;

ALTER TABLE filter_rules ADD COLUMN created_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE filter_rules ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE filter_rules ADD COLUMN updated_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE filter_rules ADD COLUMN deleted_at INTEGER;
ALTER TABLE filter_rules ADD COLUMN deleted_by TEXT;
UPDATE filter_rules SET updated_at = created_at;

CREATE TABLE song_refs_v2 (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	ref        TEXT NOT NULL,
	song       TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT
);
INSERT INTO song_refs_v2 (ref, song, updated_at, created_at, created_by, updated_by)
	SELECT ref, song, updated_at, updated_at, 'system', 'system' FROM song_refs;
DROP TABLE song_refs;
ALTER TABLE song_refs_v2 RENAME TO song_refs;
CREATE UNIQUE INDEX song_refs_live ON song_refs(ref) WHERE deleted_at IS NULL;
CREATE INDEX song_refs_updated ON song_refs(updated_at);

ALTER TABLE agent_sessions ADD COLUMN created_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE agent_sessions ADD COLUMN updated_by TEXT NOT NULL DEFAULT 'system';
ALTER TABLE agent_sessions ADD COLUMN deleted_at INTEGER;
ALTER TABLE agent_sessions ADD COLUMN deleted_by TEXT;

CREATE TABLE agent_messages_v2 (
	session_id TEXT NOT NULL REFERENCES agent_sessions(id),
	seq        INTEGER NOT NULL,
	role       TEXT NOT NULL,
	payload    TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT,
	PRIMARY KEY (session_id, seq)
);
INSERT INTO agent_messages_v2 (session_id, seq, role, payload, created_at, created_by, updated_at, updated_by)
	SELECT session_id, seq, role, payload, created_at, 'system', created_at, 'system' FROM agent_messages;
DROP TABLE agent_messages;
ALTER TABLE agent_messages_v2 RENAME TO agent_messages;

CREATE TABLE source_map_pending_v2 (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	from_key   TEXT NOT NULL,
	from_song  TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT
);
INSERT INTO source_map_pending_v2 (from_key, from_song, created_at, created_by, updated_at, updated_by)
	SELECT from_key, from_song, created_at, 'system', created_at, 'system' FROM source_map_pending ORDER BY created_at, rowid;
DROP TABLE source_map_pending;
ALTER TABLE source_map_pending_v2 RENAME TO source_map_pending;
CREATE UNIQUE INDEX source_map_pending_live ON source_map_pending(from_key) WHERE deleted_at IS NULL;

CREATE TABLE source_map_trials_v2 (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	from_key   TEXT NOT NULL,
	from_song  TEXT NOT NULL,
	to_song    TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	deleted_at INTEGER,
	deleted_by TEXT
);
INSERT INTO source_map_trials_v2 (from_key, from_song, to_song, created_at, created_by, updated_at, updated_by)
	SELECT from_key, from_song, to_song, created_at, 'system', created_at, 'system' FROM source_map_trials ORDER BY created_at, rowid;
DROP TABLE source_map_trials;
ALTER TABLE source_map_trials_v2 RENAME TO source_map_trials;
CREATE UNIQUE INDEX source_map_trials_live ON source_map_trials(from_key) WHERE deleted_at IS NULL;
`

type DB struct {
	db *sql.DB
}

func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// One connection: writes are tiny and this rules out SQLITE_BUSY between our own goroutines.
	db.SetMaxOpenConns(1)
	s := &DB{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	if err := s.importBlacklistState(); err != nil {
		db.Close()
		return nil, fmt.Errorf("blacklist %s: %w", path, err)
	}
	if err := s.seedFilterRules(); err != nil {
		db.Close()
		return nil, fmt.Errorf("filter rules %s: %w", path, err)
	}
	return s, nil
}

func (s *DB) Close() error { return s.db.Close() }

func (s *DB) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---------- downloads (progress table) ----------

type DownloadRow struct {
	ID         string
	Kind       string
	Status     string
	Stage      string
	Progress   float64
	Notified   string // final status ("done"/"error") the user has already been told about
	CreatedAt  time.Time
	FinishedAt *time.Time
	Data       []byte // full task JSON
	// CreatedBy is who queued it (user, a session id, mcp:<client>, cli). Only read on insert;
	// empty means user.
	CreatedBy string
}

func (s *DB) Downloads() ([]DownloadRow, error) {
	rows, err := s.db.Query(`SELECT id, kind, status, stage, progress, notified, created_at, finished_at, data
		FROM downloads WHERE deleted_at IS NULL ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DownloadRow
	for rows.Next() {
		var r DownloadRow
		var created int64
		var finished sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Kind, &r.Status, &r.Stage, &r.Progress, &r.Notified, &created, &finished, &r.Data); err != nil {
			return nil, err
		}
		r.CreatedAt = time.UnixMilli(created)
		if finished.Valid {
			t := time.UnixMilli(finished.Int64)
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *DB) SaveDownloads(list []DownloadRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A soft-deleted task stays deleted: a late snapshot of it must not bring it back.
	stmt, err := tx.Prepare(`INSERT INTO downloads (id, kind, status, stage, progress, notified, created_at, finished_at, data,
			created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'system')
		ON CONFLICT(id) DO UPDATE SET kind = excluded.kind, status = excluded.status, stage = excluded.stage,
			progress = excluded.progress, notified = excluded.notified, finished_at = excluded.finished_at, data = excluded.data,
			updated_at = excluded.updated_at, updated_by = 'system'
		WHERE downloads.deleted_at IS NULL`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range list {
		var finished any
		if r.FinishedAt != nil {
			finished = r.FinishedAt.UnixMilli()
		}
		by := r.CreatedBy
		if by == "" {
			by = ActorUser
		}
		if _, err := stmt.Exec(r.ID, r.Kind, r.Status, r.Stage, r.Progress, r.Notified, r.CreatedAt.UnixMilli(), finished, string(r.Data),
			by, nowMs()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteDownload soft-deletes the record; `by` is who removed it.
func (s *DB) DeleteDownload(id, by string) error {
	now := nowMs()
	_, err := s.db.Exec(`UPDATE downloads SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE id = ? AND deleted_at IS NULL`, now, by, now, by, id)
	return err
}

// ---------- play history ----------

type HistoryEntry struct {
	Song     json.RawMessage `json:"song"`
	PlayedAt int64           `json:"playedAt"`
	Plays    int             `json:"plays"`
}

func (s *DB) AddPlay(song json.RawMessage, at time.Time) error {
	key, err := songKey(song)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMs()
	if _, err := tx.Exec(`INSERT INTO play_history (song_key, song, played_at, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key, string(song), at.UnixMilli(), now, ActorUser, now, ActorUser); err != nil {
		return err
	}
	// Past historyCap live entries the oldest ones are soft-deleted (by system), never dropped.
	if _, err := tx.Exec(`UPDATE play_history SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE deleted_at IS NULL AND id <= (SELECT id FROM play_history WHERE deleted_at IS NULL ORDER BY id DESC LIMIT 1 OFFSET ?)`,
		now, ActorSystem, now, ActorSystem, historyCap); err != nil {
		return err
	}
	return tx.Commit()
}

// RecentPlays returns one entry per song, most recently played first, with its play count.
func (s *DB) RecentPlays(limit int) ([]HistoryEntry, error) {
	rows, err := s.db.Query(`SELECT h.song, g.last, g.plays FROM
			(SELECT song_key, MAX(id) AS last_id, MAX(played_at) AS last, COUNT(*) AS plays
			 FROM play_history WHERE deleted_at IS NULL GROUP BY song_key) g
		JOIN play_history h ON h.id = g.last_id
		ORDER BY g.last DESC, h.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		var raw string
		if err := rows.Scan(&raw, &e.PlayedAt, &e.Plays); err != nil {
			return nil, err
		}
		e.Song = json.RawMessage(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClearHistory soft-deletes every live entry; `by` is who cleared it.
func (s *DB) ClearHistory(by string) error {
	now := nowMs()
	_, err := s.db.Exec(`UPDATE play_history SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE deleted_at IS NULL`, now, by, now, by)
	return err
}

// ---------- key/value state ----------

// GetState returns the stored JSON value, or nil when the key was never set.
func (s *DB) GetState(key string) (json.RawMessage, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(v), nil
}

func (s *DB) SetState(key string, value json.RawMessage) error {
	_, err := s.db.Exec(`INSERT INTO kv (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, string(value), time.Now().UnixMilli())
	return err
}

func songKey(song json.RawMessage) (string, error) {
	var s struct {
		ID     string `json:"id"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(song, &s); err != nil {
		return "", err
	}
	if s.ID == "" || s.Source == "" {
		return "", fmt.Errorf("song needs id and source")
	}
	return s.Source + ":" + s.ID, nil
}

// ---------- source maps (user-confirmed alternate platforms) ----------

type SourceMapPending struct {
	FromKey   string          `json:"fromKey"`
	FromSong  json.RawMessage `json:"fromSong"`
	CreatedAt int64           `json:"createdAt"`
}

type SourceMap struct {
	FromKey   string          `json:"fromKey"`
	FromSong  json.RawMessage `json:"fromSong"`
	ToSong    json.RawMessage `json:"toSong"`
	UpdatedAt int64           `json:"updatedAt"`
}

func (s *DB) ListSourceMapPending() ([]SourceMapPending, error) {
	rows, err := s.db.Query(`SELECT from_key, from_song, created_at FROM source_map_pending
		WHERE deleted_at IS NULL ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceMapPending{}
	for rows.Next() {
		var e SourceMapPending
		var raw string
		if err := rows.Scan(&e.FromKey, &raw, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.FromSong = json.RawMessage(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *DB) UpsertSourceMapPending(songs []json.RawMessage) (int, error) {
	if len(songs) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	added := 0
	for _, song := range songs {
		key, err := songKey(song)
		if err != nil {
			return 0, err
		}
		// Skip if already mapped or already pending.
		var n int
		if err := tx.QueryRow(`SELECT COUNT(1) FROM source_maps WHERE from_key = ?`, key).Scan(&n); err != nil {
			return 0, err
		}
		if n > 0 {
			continue
		}
		// The unique index covers live rows only, so a key that was resolved earlier can queue again as a new row.
		res, err := tx.Exec(`INSERT OR IGNORE INTO source_map_pending (from_key, from_song, created_at, created_by, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?)`,
			key, string(song), now, ActorSystem, now, ActorSystem)
		if err != nil {
			return 0, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			added++
		}
	}
	return added, tx.Commit()
}

func (s *DB) DeleteSourceMapPending(key, by string) error {
	return softDelete(s.db, `source_map_pending`, `from_key = ?`, by, key)
}

func (s *DB) ListSourceMaps() ([]SourceMap, error) {
	rows, err := s.db.Query(`SELECT from_key, from_song, to_song, updated_at FROM source_maps ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceMap{}
	for rows.Next() {
		var e SourceMap
		var fromRaw, toRaw string
		if err := rows.Scan(&e.FromKey, &fromRaw, &toRaw, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.FromSong = json.RawMessage(fromRaw)
		e.ToSong = json.RawMessage(toRaw)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *DB) GetSourceMap(key string) (*SourceMap, error) {
	var e SourceMap
	var fromRaw, toRaw string
	err := s.db.QueryRow(`SELECT from_key, from_song, to_song, updated_at FROM source_maps WHERE from_key = ?`, key).
		Scan(&e.FromKey, &fromRaw, &toRaw, &e.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.FromSong = json.RawMessage(fromRaw)
	e.ToSong = json.RawMessage(toRaw)
	return &e, nil
}

// UpsertSourceMap stores the confirmed map and soft-deletes the song's pending row and trial (by).
func (s *DB) UpsertSourceMap(fromSong, toSong json.RawMessage, by string) error {
	fromKey, err := songKey(fromSong)
	if err != nil {
		return err
	}
	if _, err := songKey(toSong); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO source_maps (from_key, from_song, to_song, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(from_key) DO UPDATE SET from_song = excluded.from_song, to_song = excluded.to_song, updated_at = excluded.updated_at`,
		fromKey, string(fromSong), string(toSong), time.Now().UnixMilli()); err != nil {
		return err
	}
	if err := softDelete(tx, `source_map_pending`, `from_key = ?`, by, fromKey); err != nil {
		return err
	}
	if err := softDelete(tx, `source_map_trials`, `from_key = ?`, by, fromKey); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *DB) DeleteSourceMap(key string) error {
	_, err := s.db.Exec(`DELETE FROM source_maps WHERE from_key = ?`, key)
	return err
}

// ---------- blacklist ----------

const blacklistStateKey = "blacklist"

var (
	ErrEmptyKeyword = errors.New("empty keyword")
	ErrNeedSong     = errors.New("song needs id and source")
	ErrNeedKey      = errors.New("need key")
)

type BlacklistSong struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
}

type Blacklist struct {
	Keywords []string        `json:"keywords"`
	Songs    []BlacklistSong `json:"songs"`
}

func normKeyword(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// Blacklist lists keywords and songs oldest first.
func (s *DB) Blacklist() (Blacklist, error) {
	out := Blacklist{Keywords: []string{}, Songs: []BlacklistSong{}}
	kws, err := s.db.Query(`SELECT keyword FROM blacklist_keywords WHERE deleted_at IS NULL ORDER BY created_at, id`)
	if err != nil {
		return Blacklist{}, err
	}
	for kws.Next() {
		var k string
		if err := kws.Scan(&k); err != nil {
			kws.Close()
			return Blacklist{}, err
		}
		out.Keywords = append(out.Keywords, k)
	}
	err = kws.Err()
	kws.Close()
	if err != nil {
		return Blacklist{}, err
	}
	rows, err := s.db.Query(`SELECT song_id, source, name, artist FROM blacklist_songs WHERE deleted_at IS NULL ORDER BY created_at, id`)
	if err != nil {
		return Blacklist{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var song BlacklistSong
		if err := rows.Scan(&song.ID, &song.Source, &song.Name, &song.Artist); err != nil {
			return Blacklist{}, err
		}
		out.Songs = append(out.Songs, song)
	}
	return out, rows.Err()
}

// AddBlacklistKeyword stores the trimmed, lowercased keyword. An empty keyword is an error;
// adding one that is already there leaves the original row alone.
func (s *DB) AddBlacklistKeyword(raw string) error { return s.addBlacklistKeyword(raw, ActorUser) }

func (s *DB) addBlacklistKeyword(raw, by string) error {
	k := normKeyword(raw)
	if k == "" {
		return ErrEmptyKeyword
	}
	now := nowMs()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO blacklist_keywords (keyword, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?)`, k, now, by, now, by)
	return err
}

func (s *DB) DeleteBlacklistKeyword(raw string) error {
	k := normKeyword(raw)
	if k == "" {
		return ErrEmptyKeyword
	}
	return softDelete(s.db, `blacklist_keywords`, `keyword = ?`, ActorUser, k)
}

// AddBlacklistSong blocks source:id. A repeat does not change the stored name or artist.
func (s *DB) AddBlacklistSong(song BlacklistSong) error { return s.addBlacklistSong(song, ActorUser) }

func (s *DB) addBlacklistSong(song BlacklistSong, by string) error {
	song.ID = strings.TrimSpace(song.ID)
	song.Source = strings.TrimSpace(song.Source)
	if song.ID == "" || song.Source == "" {
		return ErrNeedSong
	}
	now := nowMs()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO blacklist_songs (song_key, source, song_id, name, artist, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		song.Source+":"+song.ID, song.Source, song.ID, song.Name, song.Artist, now, by, now, by)
	return err
}

func (s *DB) DeleteBlacklistSong(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return ErrNeedKey
	}
	return softDelete(s.db, `blacklist_songs`, `song_key = ?`, ActorUser, key)
}

// importBlacklistState copies a legacy /api/state "blacklist" blob into the tables and deletes
// the key. Running it again inserts nothing new. An unreadable blob is logged and left in place:
// a damaged blacklist must not keep the app from starting.
func (s *DB) importBlacklistState() error {
	raw, err := s.GetState(blacklistStateKey)
	if err != nil || len(raw) == 0 {
		return err
	}
	var saved struct {
		Keywords []string        `json:"keywords"`
		Songs    []BlacklistSong `json:"songs"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		log.Printf("store: legacy blacklist state unreadable, not imported: %v", err)
		return nil
	}
	for _, k := range saved.Keywords {
		if normKeyword(k) == "" {
			continue
		}
		if err := s.addBlacklistKeyword(k, ActorSystem); err != nil {
			return err
		}
	}
	for _, song := range saved.Songs {
		if strings.TrimSpace(song.ID) == "" || strings.TrimSpace(song.Source) == "" {
			continue
		}
		if err := s.addBlacklistSong(song, ActorSystem); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`DELETE FROM kv WHERE key = ?`, blacklistStateKey)
	return err
}

// ---------- filter rules ----------

// filterRulesSeededKey remembers that the preset rule was inserted. Deleting
// the preset must not bring it back on the next launch.
const filterRulesSeededKey = "filter_rules_seeded"

// ErrRuleMissing is returned when an update or delete names an unknown rule.
var ErrRuleMissing = errors.New("rule not found")

// FilterRule is one stored rule. Conditions is the JSON array.
type FilterRule struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Enabled    bool            `json:"enabled"`
	Match      string          `json:"match"`
	Action     string          `json:"action"`
	Conditions json.RawMessage `json:"conditions"`
	CreatedAt  int64           `json:"createdAt"`
}

func (s *DB) seedFilterRules() error {
	raw, err := s.GetState(filterRulesSeededKey)
	if err != nil || raw != nil {
		return err
	}
	preset := rules.PresetShort()
	cond, err := json.Marshal(preset.Conditions)
	if err != nil {
		return err
	}
	// Same connection as every other write (MaxOpenConns is 1), so the flag and
	// the row commit together. SetState would deadlock waiting for this tx.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(`INSERT INTO filter_rules (id, name, enabled, match_mode, action, conditions, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
		preset.ID, preset.Name, preset.Match, preset.Action, string(cond), now, ActorSystem, now, ActorSystem); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO kv (key, value, updated_at) VALUES (?, 'true', ?)`, filterRulesSeededKey, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ListFilterRules returns rules oldest first.
func (s *DB) ListFilterRules() ([]FilterRule, error) {
	rows, err := s.db.Query(`SELECT id, name, enabled, match_mode, action, conditions, created_at
		FROM filter_rules WHERE deleted_at IS NULL ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FilterRule{}
	for rows.Next() {
		var r FilterRule
		var enabled int
		var cond string
		if err := rows.Scan(&r.ID, &r.Name, &enabled, &r.Match, &r.Action, &cond, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		r.Conditions = json.RawMessage(cond)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *DB) InsertFilterRule(r FilterRule) error {
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	now := nowMs()
	_, err := s.db.Exec(`INSERT INTO filter_rules (id, name, enabled, match_mode, action, conditions, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Name, enabled, r.Match, r.Action, string(r.Conditions), now, ActorUser, now, ActorUser)
	return err
}

func (s *DB) UpdateFilterRule(r FilterRule) error {
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`UPDATE filter_rules SET name = ?, enabled = ?, match_mode = ?, action = ?, conditions = ?,
			updated_at = ?, updated_by = ? WHERE id = ? AND deleted_at IS NULL`,
		r.Name, enabled, r.Match, r.Action, string(r.Conditions), nowMs(), ActorUser, r.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRuleMissing
	}
	return nil
}

func (s *DB) DeleteFilterRule(id string) error {
	n, err := softDeleteN(s.db, `filter_rules`, `id = ?`, ActorUser, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRuleMissing
	}
	return nil
}
