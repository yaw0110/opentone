package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Playlist is one live playlist with its live songs in stored order.
type Playlist struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	CreatedAt int64             `json:"createdAt"`
	Sort      string            `json:"sort,omitempty"`
	CreatedBy string            `json:"createdBy,omitempty"`
	UpdatedBy string            `json:"updatedBy,omitempty"`
	Songs     []json.RawMessage `json:"songs"`
	// SongBy is created_by of each song row, parallel to Songs. Not part of the REST body
	// (the song blobs stay as the user saved them); the tools read it.
	SongBy []string `json:"-"`
}

var (
	ErrPlaylistMissing = errors.New("playlist not found")
	ErrPlaylistExists  = errors.New("playlist id already used")
	ErrPlaylistName    = errors.New("playlist needs a name")
)

// Playlists returns the live playlists in order, each with its live songs.
// Soft-deleted playlists and songs never show.
func (s *DB) Playlists() ([]Playlist, error) {
	rows, err := s.db.Query(`SELECT id, name, created_at, sort, created_by, updated_by FROM playlists
		WHERE deleted_at IS NULL ORDER BY position, rowid`)
	if err != nil {
		return nil, err
	}
	var out []Playlist
	idx := map[string]int{}
	for rows.Next() {
		var p Playlist
		var sort string
		if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt, &sort, &p.CreatedBy, &p.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		p.Sort = normalizePlaylistSort(sort)
		p.Songs = []json.RawMessage{}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	songs, err := s.db.Query(`SELECT ps.playlist_id, ps.song, ps.created_by FROM playlist_songs ps
		JOIN playlists p ON p.id = ps.playlist_id
		WHERE ps.deleted_at IS NULL AND p.deleted_at IS NULL ORDER BY ps.position, ps.id`)
	if err != nil {
		return nil, err
	}
	defer songs.Close()
	for songs.Next() {
		var pid, raw, by string
		if err := songs.Scan(&pid, &raw, &by); err != nil {
			return nil, err
		}
		if i, ok := idx[pid]; ok {
			out[i].Songs = append(out[i].Songs, json.RawMessage(raw))
			out[i].SongBy = append(out[i].SongBy, by)
		}
	}
	return out, songs.Err()
}

// NewPlaylist is the input of CreatePlaylist. ID may be empty (the caller then has to read it back).
type NewPlaylist struct {
	ID        string
	Name      string
	Sort      string
	CreatedAt int64 // unix ms; 0 = now
	Songs     []json.RawMessage
	// Index is where the new playlist goes among the live ones; out of range or negative = last.
	Index int
}

// CreatePlaylist inserts a new playlist row (always a new row, even for a name or songs that
// existed before) with its songs, and returns it. A repeated song inside Songs is stored once.
func (s *DB) CreatePlaylist(in NewPlaylist, by string) (Playlist, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Playlist{}, ErrPlaylistName
	}
	if in.ID == "" {
		return Playlist{}, errors.New("playlist needs an id")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Playlist{}, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM playlists WHERE id = ?`, in.ID).Scan(&n); err != nil {
		return Playlist{}, err
	}
	if n > 0 {
		return Playlist{}, ErrPlaylistExists
	}
	now := nowMs()
	created := in.CreatedAt
	if created <= 0 && in.ID != "default" {
		created = now
	}
	ids, err := livePlaylistIDs(tx)
	if err != nil {
		return Playlist{}, err
	}
	at := in.Index
	if at < 0 || at > len(ids) {
		at = len(ids)
	}
	order := append(append(append([]string{}, ids[:at]...), in.ID), ids[at:]...)
	if _, err := tx.Exec(`INSERT INTO playlists (id, name, position, created_at, sort, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, name, at, created, normalizePlaylistSort(in.Sort), by, now, by); err != nil {
		return Playlist{}, err
	}
	for i, id := range order {
		if _, err := tx.Exec(`UPDATE playlists SET position = ? WHERE id = ? AND position <> ?`, i, id, i); err != nil {
			return Playlist{}, err
		}
	}
	if _, _, err := insertSongs(tx, in.ID, in.Songs, by, now); err != nil {
		return Playlist{}, err
	}
	if err := tx.Commit(); err != nil {
		return Playlist{}, err
	}
	return s.playlistByID(in.ID)
}

func livePlaylistIDs(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query(`SELECT id FROM playlists WHERE deleted_at IS NULL ORDER BY position, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *DB) playlistByID(id string) (Playlist, error) {
	list, err := s.Playlists()
	if err != nil {
		return Playlist{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return Playlist{}, ErrPlaylistMissing
}

// PlaylistPatch changes the playlist's own fields; a nil field is left alone.
type PlaylistPatch struct {
	Name *string
	Sort *string
}

// UpdatePlaylist renames and/or changes the display sort of a live playlist.
func (s *DB) UpdatePlaylist(id string, patch PlaylistPatch, by string) error {
	sets := []string{"updated_at = ?", "updated_by = ?"}
	args := []any{nowMs(), by}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			return ErrPlaylistName
		}
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if patch.Sort != nil {
		sets = append(sets, "sort = ?")
		args = append(args, normalizePlaylistSort(*patch.Sort))
	}
	args = append(args, id)
	res, err := s.db.Exec(`UPDATE playlists SET `+strings.Join(sets, ", ")+` WHERE id = ? AND deleted_at IS NULL`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPlaylistMissing
	}
	return nil
}

// DeletePlaylist soft-deletes the playlist and, in the same transaction and with the same
// deleted_at, every live song in it.
func (s *DB) DeletePlaylist(id, by string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMs()
	res, err := tx.Exec(`UPDATE playlists SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE id = ? AND deleted_at IS NULL`, now, by, now, by, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPlaylistMissing
	}
	if _, err := tx.Exec(`UPDATE playlist_songs SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE playlist_id = ? AND deleted_at IS NULL`, now, by, now, by, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddPlaylistSongs inserts new rows for songs not already live in the playlist, at the end or,
// when index >= 0, at that display position (the rows after it are shifted down). It returns the
// keys that were skipped because they are already in the list.
func (s *DB) AddPlaylistSongs(id string, songs []json.RawMessage, index int, by string) (added int, skipped []string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	if err := requireLivePlaylist(tx, id); err != nil {
		return 0, nil, err
	}
	now := nowMs()
	before, err := liveSongIDs(tx, id)
	if err != nil {
		return 0, nil, err
	}
	newIDs, skipped, err := insertSongs(tx, id, songs, by, now)
	if err != nil {
		return 0, nil, err
	}
	if index >= 0 && index < len(before) && len(newIDs) > 0 {
		order := append(append(append([]int64{}, before[:index]...), newIDs...), before[index:]...)
		if err := writePositions(tx, order); err != nil {
			return 0, nil, err
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ?, updated_by = ? WHERE id = ?`, now, by, id); err != nil {
		return 0, nil, err
	}
	return len(newIDs), skipped, tx.Commit()
}

// RemovePlaylistSongs soft-deletes the live rows of the given song keys; it returns how many went.
func (s *DB) RemovePlaylistSongs(id string, keys []string, by string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := requireLivePlaylist(tx, id); err != nil {
		return 0, err
	}
	removed := 0
	for _, key := range keys {
		n, err := softDeleteN(tx, `playlist_songs`, `playlist_id = ? AND song_key = ?`, by, id, key)
		if err != nil {
			return 0, err
		}
		removed += int(n)
	}
	if removed > 0 {
		if _, err := tx.Exec(`UPDATE playlists SET updated_at = ?, updated_by = ? WHERE id = ?`, nowMs(), by, id); err != nil {
			return 0, err
		}
	}
	return removed, tx.Commit()
}

// ReorderPlaylistSongs puts the listed song keys first, in that order; songs not listed keep their
// relative order after them. Only `position` changes.
func (s *DB) ReorderPlaylistSongs(id string, keys []string, by string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireLivePlaylist(tx, id); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id, song_key FROM playlist_songs WHERE playlist_id = ? AND deleted_at IS NULL ORDER BY position, id`, id)
	if err != nil {
		return err
	}
	type row struct {
		id  int64
		key string
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.key); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	byKey := map[string]int64{}
	for _, r := range all {
		byKey[r.key] = r.id
	}
	used := map[int64]bool{}
	var order []int64
	for _, k := range keys {
		if rid, ok := byKey[k]; ok && !used[rid] {
			used[rid] = true
			order = append(order, rid)
		}
	}
	for _, r := range all {
		if !used[r.id] {
			order = append(order, r.id)
		}
	}
	if err := writePositions(tx, order); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ?, updated_by = ? WHERE id = ?`, nowMs(), by, id); err != nil {
		return err
	}
	return tx.Commit()
}

func requireLivePlaylist(tx *sql.Tx, id string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM playlists WHERE id = ? AND deleted_at IS NULL`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrPlaylistMissing
	}
	return nil
}

func liveSongIDs(tx *sql.Tx, playlistID string) ([]int64, error) {
	rows, err := tx.Query(`SELECT id FROM playlist_songs WHERE playlist_id = ? AND deleted_at IS NULL ORDER BY position, id`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func writePositions(tx *sql.Tx, order []int64) error {
	for i, id := range order {
		if _, err := tx.Exec(`UPDATE playlist_songs SET position = ? WHERE id = ? AND position <> ?`, i, id, i); err != nil {
			return err
		}
	}
	return nil
}

// insertSongs appends new rows after the current last position and returns their row ids.
// Songs already live in the playlist are skipped and their keys returned.
func insertSongs(tx *sql.Tx, playlistID string, songs []json.RawMessage, by string, now int64) (ids []int64, skipped []string, err error) {
	var next int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position) + 1, 0) FROM playlist_songs WHERE playlist_id = ? AND deleted_at IS NULL`,
		playlistID).Scan(&next); err != nil {
		return nil, nil, err
	}
	for j, song := range songs {
		key, err := songKey(song)
		if err != nil {
			return nil, nil, fmt.Errorf("song %d: %w", j, err)
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(1) FROM playlist_songs WHERE playlist_id = ? AND song_key = ? AND deleted_at IS NULL`,
			playlistID, key).Scan(&n); err != nil {
			return nil, nil, err
		}
		if n > 0 {
			skipped = append(skipped, key)
			continue
		}
		res, err := tx.Exec(`INSERT INTO playlist_songs (playlist_id, song_key, position, song, created_at, created_by, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, playlistID, key, next, string(song), now, by, now, by)
		if err != nil {
			return nil, nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		next++
	}
	return ids, skipped, nil
}
