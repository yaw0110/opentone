package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/cache"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// song_ref retention. A ref is the hash of platform + id, so the same song always
// gets the same ref and re-binding it only refreshes its time. Refs are kept while
// they are handed out or resolved at least once every 30 days, and at most 20000
// rows (about 10-20 MB of song JSON) — enough for months of agent use, small next
// to the rest of the database. Over the cap the least recently refreshed go first.
const (
	songRefKeep       = 30 * 24 * time.Hour
	songRefMax        = 20000
	songRefTouch      = 24 * time.Hour // an unchanged ref is re-written at most once a day
	songRefFlushDelay = 200 * time.Millisecond
	songRefPruneEvery = time.Hour
	songRefMemMax     = 4096
)

func songRef(song util.Song) string {
	plat := song.Platform
	if plat == "" {
		plat = song.Source
	}
	sum := sha256.Sum256([]byte(plat + "\x00" + song.ID))
	enc := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
	return "s_" + enc[:12]
}

type refEntry struct {
	song    util.Song
	raw     []byte
	savedAt time.Time // when the DB row was last written (or queued)
}

// refStore resolves song_ref. Memory is the front; SQLite keeps refs across
// restarts. Writes are batched: a search binds up to ~180 songs, which become one
// transaction a moment later instead of 180 commits on the request path.
type refStore struct {
	mem *cache.TTL[refEntry]
	db  *store.DB
	now func() time.Time

	mu        sync.Mutex
	pending   map[string]store.SongRefRow
	timer     *time.Timer
	closed    bool
	lastPrune time.Time
	flushMu   sync.Mutex // one flush at a time; Close waits for a running one
}

func newRefStore(db *store.DB) *refStore { return newRefStoreClock(db, time.Now) }

// newRefStoreClock prunes stale rows at open, by now.
func newRefStoreClock(db *store.DB, now func() time.Time) *refStore {
	r := &refStore{
		mem:     cache.New[refEntry](songRefTouch, songRefMemMax),
		db:      db,
		now:     now,
		pending: map[string]store.SongRefRow{},
	}
	r.prune()
	return r
}

// Set binds ref to song in memory and queues it for the database when it is new,
// changed, or not refreshed for a day.
func (r *refStore) Set(ref string, song util.Song) {
	raw, err := json.Marshal(song)
	if err != nil {
		return
	}
	now := r.now()
	prev, ok := r.mem.Get(ref)
	entry := refEntry{song: song, raw: raw, savedAt: prev.savedAt}
	if !ok || !bytes.Equal(prev.raw, raw) || now.Sub(prev.savedAt) >= songRefTouch {
		entry.savedAt = now
		r.queue(ref, raw, now)
	}
	r.mem.Set(ref, entry)
}

// Get resolves a ref from memory, then from the queue, then from the database.
func (r *refStore) Get(ref string) (util.Song, bool) {
	now := r.now()
	if e, ok := r.mem.Get(ref); ok {
		if now.Sub(e.savedAt) >= songRefTouch {
			e.savedAt = now
			r.mem.Set(ref, e)
			r.queue(ref, e.raw, now)
		}
		return e.song, true
	}
	r.mu.Lock()
	p, queued := r.pending[ref]
	r.mu.Unlock()
	if queued {
		return r.adopt(ref, p.Song, now)
	}
	if r.db == nil {
		return util.Song{}, false
	}
	row, err := r.db.GetSongRef(ref)
	if err != nil {
		log.Printf("song_ref: %v", err)
		return util.Song{}, false
	}
	if row == nil {
		return util.Song{}, false
	}
	saved := time.Unix(row.UpdatedAt, 0)
	if now.Sub(saved) >= songRefKeep {
		return util.Song{}, false // stale; the next prune removes it
	}
	if now.Sub(saved) >= songRefTouch {
		r.queue(ref, row.Song, now)
		saved = now
	}
	return r.adopt(ref, row.Song, saved)
}

func (r *refStore) adopt(ref string, raw []byte, saved time.Time) (util.Song, bool) {
	var song util.Song
	if err := json.Unmarshal(raw, &song); err != nil || song.ID == "" {
		return util.Song{}, false
	}
	r.mem.Set(ref, refEntry{song: song, raw: append([]byte(nil), raw...), savedAt: saved})
	return song, true
}

func (r *refStore) queue(ref string, raw []byte, at time.Time) {
	if r.db == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.pending[ref] = store.SongRefRow{Ref: ref, Song: append([]byte(nil), raw...), UpdatedAt: at.Unix()}
	if r.timer == nil {
		r.timer = time.AfterFunc(songRefFlushDelay, r.flush)
	}
}

func (r *refStore) take() []store.SongRefRow {
	rows := make([]store.SongRefRow, 0, len(r.pending))
	for _, row := range r.pending {
		rows = append(rows, row)
	}
	r.pending = map[string]store.SongRefRow{}
	r.timer = nil
	return rows
}

func (r *refStore) flush() {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	rows := r.take()
	prune := r.now().Sub(r.lastPrune) >= songRefPruneEvery
	r.mu.Unlock()
	if err := r.db.PutSongRefs(rows); err != nil {
		log.Printf("song_ref save: %v", err)
	}
	if prune {
		r.prune()
	}
}

func (r *refStore) prune() {
	if r.db == nil {
		return
	}
	now := r.now()
	r.mu.Lock()
	r.lastPrune = now
	r.mu.Unlock()
	if _, err := r.db.PruneSongRefs(now.Add(-songRefKeep).Unix(), songRefMax); err != nil {
		log.Printf("song_ref prune: %v", err)
	}
}

// Close writes what is queued. Call it before closing the database.
func (r *refStore) Close() {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
	rows := r.take()
	r.mu.Unlock()
	if r.db != nil {
		if err := r.db.PutSongRefs(rows); err != nil {
			log.Printf("song_ref save: %v", err)
		}
	}
}

// Flush writes what is queued now (tests).
func (r *refStore) Flush() { r.flush() }
