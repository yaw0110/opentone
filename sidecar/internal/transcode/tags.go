package transcode

import (
	"encoding/json"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type Tags struct {
	Title  string
	Artist string
	Album  string
	Lyrics string // plain text (no timestamps) for embed
}

var lrcTimeRe = regexp.MustCompile(`\[\d{1,2}:\d{2}(?:\.\d{1,3})?\]`)

// StripLRCTimestamps turns timed LRC into plain lyrics for USLT / metadata.
func StripLRCTimestamps(lrc string) string {
	lines := strings.Split(lrc, "\n")
	var out []string
	for _, line := range lines {
		plain := strings.TrimSpace(lrcTimeRe.ReplaceAllString(line, ""))
		if plain == "" || strings.HasPrefix(plain, "[") {
			continue
		}
		out = append(out, plain)
	}
	return strings.Join(out, "\n")
}

type ProbeInfo struct {
	Format    string
	Codec     string
	Duration  float64
	Bitrate   int // kbps
	SizeBytes int64
	HasCover  bool
	HasLyrics bool
	Tags      Tags
}

// Probe runs ffprobe -show_format -show_streams as JSON.
func Probe(ffprobe, path string) (*ProbeInfo, error) {
	if ffprobe == "" {
		return nil, nil
	}
	cmd := exec.Command(ffprobe,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var raw struct {
		Streams []struct {
			CodecType   string         `json:"codec_type"`
			CodecName   string         `json:"codec_name"`
			BitRate     string         `json:"bit_rate"`
			Duration    string         `json:"duration"`
			Disposition map[string]int `json:"disposition"`
		} `json:"streams"`
		Format struct {
			Filename   string            `json:"filename"`
			FormatName string            `json:"format_name"`
			Duration   string            `json:"duration"`
			Size       string            `json:"size"`
			BitRate    string            `json:"bit_rate"`
			Tags       map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	info := &ProbeInfo{Format: raw.Format.FormatName}
	if d, err := strconv.ParseFloat(raw.Format.Duration, 64); err == nil {
		info.Duration = d
	}
	if s, err := strconv.ParseInt(raw.Format.Size, 10, 64); err == nil {
		info.SizeBytes = s
	}
	if b, err := strconv.ParseInt(raw.Format.BitRate, 10, 64); err == nil {
		info.Bitrate = int(b / 1000)
	}
	for _, s := range raw.Streams {
		if s.CodecType == "audio" && info.Codec == "" {
			info.Codec = s.CodecName
			if info.Bitrate == 0 {
				if b, err := strconv.ParseInt(s.BitRate, 10, 64); err == nil {
					info.Bitrate = int(b / 1000)
				}
			}
			if info.Duration == 0 {
				if d, err := strconv.ParseFloat(s.Duration, 64); err == nil {
					info.Duration = d
				}
			}
		}
		if s.CodecType == "video" && s.Disposition["attached_pic"] == 1 {
			info.HasCover = true
		}
	}
	if raw.Format.Tags != nil {
		info.Tags = Tags{
			Title:  firstTag(raw.Format.Tags, "title", "TITLE"),
			Artist: firstTag(raw.Format.Tags, "artist", "ARTIST"),
			Album:  firstTag(raw.Format.Tags, "album", "ALBUM"),
			Lyrics: firstTag(raw.Format.Tags, "lyrics", "LYRICS", "UNSYNCEDLYRICS"),
		}
		if info.Tags.Lyrics != "" {
			info.HasLyrics = true
		}
	}
	return info, nil
}

func firstTag(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
		for mk, mv := range m {
			if strings.EqualFold(mk, k) && strings.TrimSpace(mv) != "" {
				return strings.TrimSpace(mv)
			}
		}
	}
	return ""
}
