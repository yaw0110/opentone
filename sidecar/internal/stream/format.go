package stream

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/transcode"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// WebKit-playable container/codecs for WKWebView <audio>.
var webkitPlayable = map[string]bool{
	"mp3":  true,
	"mpeg": true,
	"m4a":  true,
	"aac":  true,
	"mp4":  true,
	"flac": true,
	"wav":  true,
}

// PlayableQualities are tried (in order) when the auto URL is not WebKit-playable.
var PlayableQualities = []string{"high", "standard", "higher", "low", "lossless"}

func IsWebKitPlayable(ext string) bool {
	ext = util.NormalizeExt(ext)
	return webkitPlayable[ext]
}

// ExtFromURL infers a file extension from a media URL path (ignores query).
func ExtFromURL(raw string) string {
	return util.ExtFromURL(raw)
}

// ResolveExt prefers claimed ext, then URL path.
func ResolveExt(claimed, mediaURL string) string {
	return util.ResolveExt(claimed, mediaURL)
}

// FindFFmpeg returns a runnable ffmpeg binary, or "" (lookup is cached in transcode).
func FindFFmpeg() string { return transcode.FindFFmpeg() }

// TranscodeToM4A converts src audio to AAC-in-m4a (256k) at dst.
func TranscodeToM4A(ffmpeg, src, dst string) error {
	if ffmpeg == "" {
		return fmt.Errorf("ffmpeg not found")
	}
	cmd := exec.Command(ffmpeg,
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", src,
		"-c:a", "aac", "-b:a", "256k",
		"-movflags", "+faststart",
		"-f", "mp4",
		dst,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
