// Package model holds the song and list shapes every 音源 (plugin or built-in) hands to the rest of
// the sidecar. The JSON keys are a stored format: whole songs are persisted as JSON (playlists, history,
// source maps, candidates, song refs, download tasks), so a key must never be renamed.
package model

// Song is one track on one source. Source is the provider id; Extra is the provider's own data and
// travels with the song (url/lyrics calls get it back).
type Song struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Artist    string            `json:"artist"`
	Album     string            `json:"album"`
	AlbumID   string            `json:"album_id"`
	Duration  int               `json:"duration"` // seconds
	Size      int64             `json:"size"`
	Bitrate   int               `json:"bitrate"`
	Source    string            `json:"source"`
	URL       string            `json:"url"`
	Ext       string            `json:"ext"`
	Cover     string            `json:"cover"`
	Link      string            `json:"link"`
	Extra     map[string]string `json:"extra,omitempty"`
	IsInvalid bool              `json:"is_invalid,omitempty"`
	IsVIP     bool              `json:"is_vip,omitempty"`
}

// TopList is a chart offered by a source.
type TopList struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Cover           string            `json:"cover"`
	Description     string            `json:"description"`
	UpdateFrequency string            `json:"update_frequency"`
	TrackCount      int               `json:"track_count"`
	PlayCount       int64             `json:"play_count"`
	Source          string            `json:"source"`
	Link            string            `json:"link"`
	Extra           map[string]string `json:"extra,omitempty"`
}

// PlaylistCategory is one tag of a source's playlist square.
type PlaylistCategory struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Group  string            `json:"group"`
	Source string            `json:"source"`
	Count  int               `json:"count"`
	Hot    bool              `json:"hot,omitempty"`
	Extra  map[string]string `json:"extra,omitempty"`
}
