package store

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
)

// MatchCandidateRow is the raw candidate list for one song, before blacklist and priority.
type MatchCandidateRow struct {
	FromKey    string
	Candidates json.RawMessage
	MatchedAt  int64 // unix seconds
}

func (s *DB) GetMatchCandidates(key string) (*MatchCandidateRow, error) {
	var raw string
	var at int64
	err := s.db.QueryRow(`SELECT candidates, matched_at FROM match_candidates WHERE from_key = ?`, key).Scan(&raw, &at)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &MatchCandidateRow{FromKey: key, Candidates: json.RawMessage(raw), MatchedAt: at}, nil
}

func (s *DB) PutMatchCandidates(key string, candidates json.RawMessage, matchedAt int64) error {
	if len(candidates) == 0 {
		candidates = []byte("[]")
	}
	_, err := s.db.Exec(`INSERT INTO match_candidates (from_key, candidates, matched_at) VALUES (?, ?, ?)
		ON CONFLICT(from_key) DO UPDATE SET candidates = excluded.candidates, matched_at = excluded.matched_at`,
		key, string(candidates), matchedAt)
	return err
}

// PendingMissingFresh lists pending songs whose candidates are missing or matched at or before cutoff
// (unix seconds), oldest pending first.
func (s *DB) PendingMissingFresh(cutoff int64) ([]SourceMapPending, error) {
	rows, err := s.db.Query(`SELECT p.from_key, p.from_song, p.created_at
		FROM source_map_pending p
		LEFT JOIN match_candidates m ON m.from_key = p.from_key
		WHERE p.deleted_at IS NULL AND (m.from_key IS NULL OR m.matched_at <= ?)
		ORDER BY p.created_at ASC, p.from_key ASC`, cutoff)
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

type SourceMapTrial struct {
	FromKey   string          `json:"fromKey"`
	FromSong  json.RawMessage `json:"fromSong"`
	ToSong    json.RawMessage `json:"toSong"`
	CreatedAt int64           `json:"createdAt"` // unix seconds
}

func scanTrial(row interface{ Scan(dest ...any) error }) (*SourceMapTrial, error) {
	var e SourceMapTrial
	var fromRaw, toRaw string
	err := row.Scan(&e.FromKey, &fromRaw, &toRaw, &e.CreatedAt)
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

func (s *DB) GetSourceMapTrial(key string) (*SourceMapTrial, error) {
	return scanTrial(s.db.QueryRow(`SELECT from_key, from_song, to_song, created_at FROM source_map_trials WHERE from_key = ? AND deleted_at IS NULL`, key))
}

func (s *DB) ListSourceMapTrials() ([]SourceMapTrial, error) {
	rows, err := s.db.Query(`SELECT from_key, from_song, to_song, created_at FROM source_map_trials WHERE deleted_at IS NULL ORDER BY created_at ASC, from_key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceMapTrial{}
	for rows.Next() {
		e, err := scanTrial(rows)
		if err != nil {
			return nil, err
		}
		if e != nil {
			out = append(out, *e)
		}
	}
	return out, rows.Err()
}

func (s *DB) UpsertSourceMapTrial(fromSong, toSong json.RawMessage, createdAt int64) error {
	fromKey, err := songKey(fromSong)
	if err != nil {
		return err
	}
	if _, err := songKey(toSong); err != nil {
		return err
	}
	now := nowMs()
	_, err = s.db.Exec(`INSERT INTO source_map_trials (from_key, from_song, to_song, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(from_key) WHERE deleted_at IS NULL DO UPDATE SET from_song = excluded.from_song, to_song = excluded.to_song,
			created_at = excluded.created_at, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		fromKey, string(fromSong), string(toSong), createdAt, ActorSystem, now, ActorSystem)
	return err
}

// DeleteSourceMapTrial soft-deletes the trial (by) and returns it. A missing key returns (nil, nil).
func (s *DB) DeleteSourceMapTrial(key, by string) (*SourceMapTrial, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tr, err := scanTrial(tx.QueryRow(`SELECT from_key, from_song, to_song, created_at FROM source_map_trials
		WHERE from_key = ? AND deleted_at IS NULL`, key))
	if err != nil || tr == nil {
		return nil, err
	}
	if err := softDelete(tx, `source_map_trials`, `from_key = ?`, by, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return tr, nil
}

// SourceMapHit is one row of GET /api/source-maps/search.
type SourceMapHit struct {
	FromKey      string          `json:"fromKey"`
	FromSong     json.RawMessage `json:"fromSong"`
	State        string          `json:"state"`
	ToSong       json.RawMessage `json:"toSong,omitempty"`
	LastPlayedAt int64           `json:"lastPlayedAt,omitempty"`
}

// SearchSourceMaps lists mapped, trial, and pending songs. q matches the from or to
// name/artist (case-insensitive); empty q does not filter. recent keeps only songs whose
// from key or to-song key appears in play_history, newest play first. lastPlayedAt is the
// play_history timestamp (unix milliseconds), the later of the two keys.
func (s *DB) SearchSourceMaps(q string, recent bool, limit int) ([]SourceMapHit, error) {
	if limit <= 0 {
		limit = 50
	}
	q = strings.ToLower(strings.TrimSpace(q))
	maps, err := s.ListSourceMaps()
	if err != nil {
		return nil, err
	}
	trials, err := s.ListSourceMapTrials()
	if err != nil {
		return nil, err
	}
	pending, err := s.ListSourceMapPending()
	if err != nil {
		return nil, err
	}
	played, err := s.playTimes()
	if err != nil {
		return nil, err
	}

	byKey := map[string]*SourceMapHit{}
	var order []string
	add := func(key string) *SourceMapHit {
		if h, ok := byKey[key]; ok {
			return h
		}
		h := &SourceMapHit{FromKey: key}
		byKey[key] = h
		order = append(order, key)
		return h
	}
	for _, p := range pending {
		h := add(p.FromKey)
		h.FromSong = p.FromSong
		h.State = "pending"
	}
	for _, tr := range trials {
		h := add(tr.FromKey)
		h.FromSong = tr.FromSong
		h.ToSong = tr.ToSong
		h.State = "trial"
	}
	for _, m := range maps {
		h := add(m.FromKey)
		h.FromSong = m.FromSong
		h.ToSong = m.ToSong
		h.State = "mapped"
	}

	hits := []SourceMapHit{}
	for _, key := range order {
		h := byKey[key]
		if q != "" && !songTextMatch(h.FromSong, q) && !songTextMatch(h.ToSong, q) {
			continue
		}
		last := played[h.FromKey]
		if toKey, err := songKey(h.ToSong); err == nil {
			if t := played[toKey]; t > last {
				last = t
			}
		}
		if recent && last == 0 {
			continue
		}
		h.LastPlayedAt = last
		hits = append(hits, *h)
	}
	if recent {
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].LastPlayedAt != hits[j].LastPlayedAt {
				return hits[i].LastPlayedAt > hits[j].LastPlayedAt
			}
			return hits[i].FromKey < hits[j].FromKey
		})
	} else {
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].FromKey < hits[j].FromKey })
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (s *DB) playTimes() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT song_key, MAX(played_at) FROM play_history WHERE deleted_at IS NULL GROUP BY song_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var at int64
		if err := rows.Scan(&k, &at); err != nil {
			return nil, err
		}
		out[k] = at
	}
	return out, rows.Err()
}

func songTextMatch(raw json.RawMessage, q string) bool {
	if len(raw) == 0 || q == "" {
		return false
	}
	var s struct {
		Name   string `json:"name"`
		Artist string `json:"artist"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	return strings.Contains(strings.ToLower(s.Name), q) || strings.Contains(strings.ToLower(s.Artist), q)
}
