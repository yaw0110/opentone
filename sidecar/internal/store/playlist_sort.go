package store

import (
	"encoding/json"
	"sort"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

var zhCollator = collate.New(language.Chinese)

type sortRow struct {
	raw   json.RawMessage
	index int
	meta  songSortMeta
}

type songSortMeta struct {
	addedAt  int64
	name     string
	artist   string
	duration int
}

func normalizePlaylistSort(raw string) string {
	switch raw {
	case "added", "name", "artist", "duration":
		return raw
	default:
		return ""
	}
}

func decodeSongSortMeta(raw json.RawMessage) songSortMeta {
	var m struct {
		AddedAt  int64   `json:"addedAt"`
		Name     string  `json:"name"`
		Artist   string  `json:"artist"`
		Duration float64 `json:"duration"`
	}
	_ = json.Unmarshal(raw, &m)
	dur := 0
	if m.Duration > 0 {
		dur = int(m.Duration)
	}
	return songSortMeta{addedAt: m.AddedAt, name: m.Name, artist: m.Artist, duration: dur}
}

// SortSongs returns display order for tool output; storage order is unchanged in the DB.
func SortSongs(songs []json.RawMessage, sortMode string) []json.RawMessage {
	mode := normalizePlaylistSort(sortMode)
	if mode == "" || len(songs) < 2 {
		return songs
	}
	rows := make([]sortRow, len(songs))
	for i, raw := range songs {
		rows[i] = sortRow{raw: raw, index: i, meta: decodeSongSortMeta(raw)}
	}
	cmpIndex := func(a, b sortRow) int {
		if a.index < b.index {
			return -1
		}
		if a.index > b.index {
			return 1
		}
		return 0
	}
	switch mode {
	case "added":
		sort.SliceStable(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			ha := a.meta.addedAt > 0
			hb := b.meta.addedAt > 0
			if ha && hb && a.meta.addedAt != b.meta.addedAt {
				return a.meta.addedAt > b.meta.addedAt
			}
			if ha != hb {
				return ha
			}
			return cmpIndex(a, b) < 0
		})
	case "name":
		sort.SliceStable(rows, func(i, j int) bool {
			c := compareZhText(rows[i].meta.name, rows[j].meta.name)
			return c < 0 || (c == 0 && cmpIndex(rows[i], rows[j]) < 0)
		})
	case "artist":
		sort.SliceStable(rows, func(i, j int) bool {
			c := compareZhText(rows[i].meta.artist, rows[j].meta.artist)
			return c < 0 || (c == 0 && cmpIndex(rows[i], rows[j]) < 0)
		})
	case "duration":
		sort.SliceStable(rows, func(i, j int) bool {
			c := compareDuration(rows[i].meta.duration, rows[j].meta.duration)
			return c < 0 || (c == 0 && cmpIndex(rows[i], rows[j]) < 0)
		})
	}
	out := make([]json.RawMessage, len(rows))
	for i := range rows {
		out[i] = rows[i].raw
	}
	return out
}

func compareZhText(a, b string) int {
	ta, tb := trimSpace(a), trimSpace(b)
	if ta == "" && tb == "" {
		return 0
	}
	if ta == "" {
		return 1
	}
	if tb == "" {
		return -1
	}
	return zhCollator.CompareString(ta, tb)
}

func compareDuration(a, b int) int {
	da, db := a, b
	if da <= 0 {
		da = 0
	}
	if db <= 0 {
		db = 0
	}
	if da == 0 && db == 0 {
		return 0
	}
	if da == 0 {
		return 1
	}
	if db == 0 {
		return -1
	}
	if da < db {
		return -1
	}
	if da > db {
		return 1
	}
	return 0
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n') {
		end--
	}
	return s[start:end]
}

func playlistSortLabel(sortMode string) string {
	switch normalizePlaylistSort(sortMode) {
	case "added":
		return "最近添加"
	case "name":
		return "歌名"
	case "artist":
		return "歌手"
	case "duration":
		return "时长"
	default:
		return "默认顺序"
	}
}
