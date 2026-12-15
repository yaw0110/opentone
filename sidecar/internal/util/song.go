package util

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// Song is model.Song plus platform alias and playability flags for the frontend.
type Song struct {
	model.Song
	Platform string `json:"platform,omitempty"`
	Playable bool   `json:"playable"`
	Preview  bool   `json:"preview,omitempty"`
	Vip      bool   `json:"vip"`
}

func (s *Song) Normalize() {
	if s == nil {
		return
	}
	if s.Platform == "" {
		s.Platform = s.Source
	}
	if s.Source == "" {
		s.Source = s.Platform
	}
	s.applyPlayFlags()
}

func (s *Song) applyPlayFlags() {
	if s.Extra != nil {
		switch s.Extra["playable"] {
		case "false", "0":
			s.Playable = false
		case "true", "1":
			s.Playable = true
		}
		if s.Extra["vip"] == "true" || s.Extra["vip"] == "1" {
			s.Vip = true
		}
		if s.Extra["preview"] == "true" || s.Extra["preview"] == "1" {
			s.Preview = true
		}
	}
	if s.IsVIP {
		s.Vip = true
	}
}

func EnsurePlatform(songs []model.Song, platform string) []Song {
	out := make([]Song, len(songs))
	for i := range songs {
		out[i] = Song{Song: songs[i]}
		if out[i].Source == "" {
			out[i].Source = platform
		}
		out[i].Platform = out[i].Source
		if out[i].Platform == "" {
			out[i].Platform = platform
			out[i].Source = platform
		}
		out[i].Vip = songs[i].IsVIP
		if songs[i].Extra != nil {
			switch songs[i].Extra["vip"] {
			case "true", "1":
				out[i].Vip = true
			}
			switch songs[i].Extra["playable"] {
			case "false", "0":
				out[i].Playable = false
			default:
				out[i].Playable = true
			}
			if songs[i].Extra["preview"] == "true" || songs[i].Extra["preview"] == "1" {
				out[i].Preview = true
			}
		} else {
			out[i].Playable = true
		}
		if out[i].Vip && songs[i].Extra != nil && songs[i].Extra["playable"] == "false" {
			out[i].Playable = false
		}
	}
	return out
}

func DecodeSongB64(raw string) (*Song, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("empty song")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		data, err = base64.URLEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("base64 song: %w", err)
		}
	}
	return DecodeSongJSON(data)
}

func DecodeSongJSON(data []byte) (*Song, error) {
	var s Song
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	s.Normalize()
	if s.ID == "" || s.Source == "" {
		return nil, fmt.Errorf("song requires id and source/platform")
	}
	return &s, nil
}

func EncodeSongB64(s *Song) (string, error) {
	s.Normalize()
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func ModelSong(s *Song) *model.Song {
	if s == nil {
		return nil
	}
	s.Normalize()
	cp := s.Song
	return &cp
}
