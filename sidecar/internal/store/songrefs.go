package store

import (
	"database/sql"
	"encoding/json"
)

// SongRefRow is one persisted song_ref.
type SongRefRow struct {
	Ref       string
	Song      json.RawMessage
	UpdatedAt int64 // unix seconds; refreshed whenever the ref is handed out or resolved
}

// GetSongRef returns nil when the ref is unknown.
func (s *DB) GetSongRef(ref string) (*SongRefRow, error) {
	var raw string
	var at int64
	err := s.db.QueryRow(`SELECT song, updated_at FROM song_refs WHERE ref = ? AND deleted_at IS NULL`, ref).Scan(&raw, &at)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &SongRefRow{Ref: ref, Song: json.RawMessage(raw), UpdatedAt: at}, nil
}

// PutSongRefs upserts rows in one transaction.
func (s *DB) PutSongRefs(rows []SongRefRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO song_refs (ref, song, updated_at, created_at, created_by, updated_by)
		VALUES (?, ?, ?, ?, 'system', 'system')
		ON CONFLICT(ref) WHERE deleted_at IS NULL DO UPDATE SET song = excluded.song, updated_at = excluded.updated_at`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(r.Ref, string(r.Song), r.UpdatedAt, r.UpdatedAt); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// PruneSongRefs soft-deletes (by system) refs not refreshed since cutoff (unix seconds), then the
// oldest live ones beyond keep. It returns how many rows went.
func (s *DB) PruneSongRefs(cutoff int64, keep int) (int64, error) {
	n, err := softDeleteN(s.db, `song_refs`, `updated_at < ?`, ActorSystem, cutoff)
	if err != nil {
		return 0, err
	}
	if keep <= 0 {
		return n, nil
	}
	m, err := softDeleteN(s.db, `song_refs`, `id IN (
		SELECT id FROM song_refs WHERE deleted_at IS NULL ORDER BY updated_at DESC, ref LIMIT -1 OFFSET ?)`, ActorSystem, keep)
	if err != nil {
		return n, err
	}
	return n + m, nil
}

// SongRefCount is for tests and diagnostics.
func (s *DB) SongRefCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM song_refs WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}
