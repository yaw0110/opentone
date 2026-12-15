package store

import (
	"database/sql"
	"errors"
	"time"
)

// LocalTrack is one audio file of the local music library (table local_tracks). TrackID is what
// songs, playlists and history refer to; Path never leaves the sidecar.
type LocalTrack struct {
	TrackID    string
	Path       string
	Size       int64
	Mtime      int64 // unix seconds
	Title      string
	Artist     string
	Album      string
	Duration   int
	Ext        string
	HasCover   bool
	LyricsFile string
}

const localCols = `track_id, path, size, mtime, title, artist, album, duration, ext, has_cover, lyrics_file`

func scanLocal(sc interface{ Scan(...any) error }) (LocalTrack, error) {
	var t LocalTrack
	var cover int
	err := sc.Scan(&t.TrackID, &t.Path, &t.Size, &t.Mtime, &t.Title, &t.Artist, &t.Album, &t.Duration, &t.Ext, &cover, &t.LyricsFile)
	t.HasCover = cover != 0
	return t, err
}

func (s *DB) queryLocal(q string, args ...any) ([]LocalTrack, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalTrack
	for rows.Next() {
		t, err := scanLocal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LiveLocalTracks is every live track, in path order.
func (s *DB) LiveLocalTracks() ([]LocalTrack, error) {
	return s.queryLocal(`SELECT ` + localCols + ` FROM local_tracks WHERE deleted_at IS NULL ORDER BY path`)
}

// LocalTrackByID returns the live track, or nil.
func (s *DB) LocalTrackByID(id string) (*LocalTrack, error) {
	t, err := scanLocal(s.db.QueryRow(`SELECT `+localCols+` FROM local_tracks WHERE track_id = ? AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// CountLocalTracks counts live tracks.
func (s *DB) CountLocalTracks() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM local_tracks WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}

// SaveLocalTrack inserts the track, or updates the live row with the same track_id in place.
func (s *DB) SaveLocalTrack(t LocalTrack, by string) error {
	now := time.Now().UnixMilli()
	cover := 0
	if t.HasCover {
		cover = 1
	}
	res, err := s.db.Exec(`UPDATE local_tracks SET path = ?, size = ?, mtime = ?, title = ?, artist = ?, album = ?, duration = ?,
		ext = ?, has_cover = ?, lyrics_file = ?, updated_at = ?, updated_by = ? WHERE track_id = ? AND deleted_at IS NULL`,
		t.Path, t.Size, t.Mtime, t.Title, t.Artist, t.Album, t.Duration, t.Ext, cover, t.LyricsFile, now, by, t.TrackID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.db.Exec(`INSERT INTO local_tracks (`+localCols+`, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.TrackID, t.Path, t.Size, t.Mtime, t.Title, t.Artist, t.Album, t.Duration, t.Ext, cover, t.LyricsFile, now, by, now, by)
	return err
}

// SoftDeleteLocalTracks marks the live rows of ids deleted (their files are gone or no longer in a library folder).
func (s *DB) SoftDeleteLocalTracks(ids []string, by string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE local_tracks SET deleted_at = ?, deleted_by = ? WHERE track_id = ? AND deleted_at IS NULL`, now, by, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SearchLocalTracks finds live tracks where every word appears in the title, artist or album
// (case-insensitive for ASCII). No words lists everything. Returns one page and the total.
func (s *DB) SearchLocalTracks(words []string, limit, offset int) ([]LocalTrack, int, error) {
	where := `deleted_at IS NULL`
	var args []any
	for _, w := range words {
		where += ` AND (title || ' ' || artist || ' ' || album) LIKE ? ESCAPE '\'`
		args = append(args, "%"+likeEscape(w)+"%")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM local_tracks WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out, err := s.queryLocal(`SELECT `+localCols+` FROM local_tracks WHERE `+where+` ORDER BY artist, album, title, seq LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	return out, total, err
}
