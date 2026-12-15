package api

import (
	"fmt"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// What the model (and MCP / the command line) gets of a song list. The
// interface keeps the full rows through tools.Shown; the model only needs
// enough to choose and to pass the song_ref on.
const (
	// modelSongCap: a toplist / playlist / album / my playlist gives the model at most this many songs.
	modelSongCap = 50
	// modelVersionCap: versions per search_songs group the model sees.
	modelVersionCap = 3
)

// slimSong is one song for the model: empty album, zero duration and
// playable true are left out (playable appears only as false); vip is dropped.
type slimSong struct {
	Ref      string `json:"song_ref"`
	Name     string `json:"name"`
	Artist   string `json:"artist,omitempty"`
	Album    string `json:"album,omitempty"`
	Duration int    `json:"duration,omitempty"`
	Platform string `json:"platform"`
	Playable *bool  `json:"playable,omitempty"`
}

var falsePtr = func() *bool { b := false; return &b }()

func slimOf(m mcpSong) slimSong {
	out := slimSong{Ref: m.Ref, Name: m.Name, Artist: m.Artist, Album: m.Album, Duration: m.Duration, Platform: m.Platform}
	if !m.Playable {
		out.Playable = falsePtr
	}
	return out
}

// slimSongPage fills songs (≤ modelSongCap), total, and a note only when cut.
// total is the list's full length (it may already be more than len(songs)).
func slimSongPage(out map[string]any, songs []mcpSong, total int) {
	n := min(len(songs), modelSongCap)
	list := make([]slimSong, 0, n)
	for _, s := range songs[:n] {
		list = append(list, slimOf(s))
	}
	out["songs"] = list
	out["total"] = total
	if total > n {
		out["note"] = fmt.Sprintf("共 %d 首，这里只返回前 %d 首", total, n)
	}
}

// slimGroup is one search_songs group for the model.
type slimGroup struct {
	Name     string           `json:"name"`
	Artist   string           `json:"artist,omitempty"`
	Album    string           `json:"album,omitempty"`
	Duration int              `json:"duration,omitempty"`
	Versions []map[string]any `json:"versions"`
	// VersionsTotal only when some versions were cut.
	VersionsTotal int `json:"versions_total,omitempty"`
}

func (s *Server) slimGroups(all [][]util.Song) []slimGroup {
	out := make([]slimGroup, 0, len(all))
	for _, songs := range all {
		head := songs[0]
		head.Normalize()
		picked := pickVersions(songs, modelVersionCap)
		g := slimGroup{Name: head.Name, Artist: head.Artist, Album: head.Album, Duration: head.Duration,
			Versions: make([]map[string]any, len(picked))}
		for i, song := range picked {
			g.Versions[i] = slimVersion(head, s.bindSong(song))
		}
		if len(songs) > len(picked) {
			g.VersionsTotal = len(songs)
		}
		out = append(out, g)
	}
	return out
}

// slimVersion repeats name, artist, album or duration only when it differs
// from the group and is not empty.
func slimVersion(head util.Song, v mcpSong) map[string]any {
	m := map[string]any{"song_ref": v.Ref, "platform": v.Platform}
	if !v.Playable {
		m["playable"] = false
	}
	if v.Name != "" && v.Name != head.Name {
		m["name"] = v.Name
	}
	if v.Artist != "" && v.Artist != head.Artist {
		m["artist"] = v.Artist
	}
	if v.Album != "" && v.Album != head.Album {
		m["album"] = v.Album
	}
	if v.Duration != 0 && v.Duration != head.Duration {
		m["duration"] = v.Duration
	}
	return m
}
