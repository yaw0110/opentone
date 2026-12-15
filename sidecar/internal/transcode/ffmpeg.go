package transcode

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func FindFFmpeg() string {
	return findTool("ffmpeg")
}

func FindFFprobe() string {
	return findTool("ffprobe")
}

var (
	toolMu    sync.Mutex
	toolPath  = map[string]string{}
	toolTried = map[string]time.Time{}
)

// findTool locates a runnable ffmpeg/ffprobe. Each probe spawns the binary, so a hit is
// cached for the process lifetime and a miss for 30s (the user may install it meanwhile).
func findTool(name string) string {
	toolMu.Lock()
	defer toolMu.Unlock()
	if p := toolPath[name]; p != "" {
		return p
	}
	if t, ok := toolTried[name]; ok && time.Since(t) < 30*time.Second {
		return ""
	}
	toolTried[name] = time.Now()
	// Prefer Homebrew keg paths before PATH — PATH may point at a broken ffmpeg-full link.
	candidates := []string{
		"/opt/homebrew/opt/ffmpeg/bin/" + name,
		"/usr/local/opt/ffmpeg/bin/" + name,
		"/opt/homebrew/bin/" + name,
		"/usr/local/bin/" + name,
	}
	if p, err := exec.LookPath(name); err == nil {
		candidates = append(candidates, p)
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		if seen[c] {
			continue
		}
		seen[c] = true
		if err := exec.Command(c, "-hide_banner", "-version").Run(); err == nil {
			toolPath[name] = c
			return c
		}
	}
	return ""
}

// EffectiveBitrate returns min(want, source) when source > 0; otherwise want.
func EffectiveBitrate(want, sourceKbps int) int {
	if want <= 0 {
		want = 320
	}
	if sourceKbps > 0 && sourceKbps < want {
		return sourceKbps
	}
	return want
}

// UniquePath returns path, or path with (n) before ext if taken.
func UniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}

type ProgressFunc func(ratio float64)

type ConvertOpts struct {
	FFmpeg   string
	Src      string
	Dst      string
	Format   string // mp3|flac|m4a|wav
	Bitrate  int    // kbps for lossy
	Tags     Tags
	Cover    string // optional image path
	Duration float64
	OnProg   ProgressFunc
}

// Convert runs ffmpeg to dst format with optional tags/cover. Progress via -progress pipe:1.
func Convert(opts ConvertOpts) error {
	if opts.FFmpeg == "" {
		return fmt.Errorf("ffmpeg not found; install with: brew install ffmpeg")
	}
	if opts.Format == "" {
		opts.Format = "mp3"
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", opts.Src}
	if opts.Cover != "" {
		args = append(args, "-i", opts.Cover)
	}
	args = append(args, "-map", "0:a:0")
	if opts.Cover != "" {
		args = append(args, "-map", "1:0", "-c:v", "mjpeg", "-disposition:v:0", "attached_pic")
	}
	args = append(args, "-map_metadata", "-1")
	switch opts.Format {
	case "mp3":
		br := opts.Bitrate
		if br <= 0 {
			br = 320
		}
		args = append(args, "-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", br), "-id3v2_version", "4")
	case "flac":
		args = append(args, "-c:a", "flac")
	case "m4a":
		br := opts.Bitrate
		if br <= 0 {
			br = 256
		}
		args = append(args, "-c:a", "aac", "-b:a", fmt.Sprintf("%dk", br), "-movflags", "+faststart")
	case "wav":
		args = append(args, "-c:a", "pcm_s16le")
	default:
		return fmt.Errorf("unsupported format %q", opts.Format)
	}
	args = append(args, metaArgs(opts.Tags)...)
	args = append(args, "-progress", "pipe:1", "-nostats", opts.Dst)

	cmd := exec.Command(opts.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdout)
	var outTime time.Duration
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "out_time_ms=") {
			us, _ := strconv.ParseInt(strings.TrimPrefix(line, "out_time_ms="), 10, 64)
			outTime = time.Duration(us) * time.Microsecond
		} else if strings.HasPrefix(line, "out_time=") {
			if d, err := parseFFmpegTime(strings.TrimPrefix(line, "out_time=")); err == nil {
				outTime = d
			}
		}
		if opts.OnProg != nil && opts.Duration > 0 && outTime > 0 {
			r := outTime.Seconds() / opts.Duration
			if r > 1 {
				r = 1
			}
			opts.OnProg(r)
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if opts.OnProg != nil {
		opts.OnProg(1)
	}
	return nil
}

// RemuxTags copies streams (-c copy) and writes metadata; clears source container tags.
func RemuxTags(ffmpeg, src, dst string, tags Tags, cover string) error {
	if ffmpeg == "" {
		return fmt.Errorf("ffmpeg not found")
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", src}
	if cover != "" {
		// Replace any prior attached pic with ours.
		args = append(args, "-i", cover, "-map", "0:a:0", "-map", "1:0", "-c", "copy", "-c:v", "mjpeg", "-disposition:v:0", "attached_pic")
	} else {
		args = append(args, "-map", "0", "-c", "copy")
	}
	args = append(args, "-map_metadata", "-1")
	srcExt := strings.ToLower(filepath.Ext(src))
	if srcExt == ".mp3" {
		args = append(args, "-id3v2_version", "4")
	}
	if srcExt == ".m4a" || srcExt == ".mp4" {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, metaArgs(tags)...)
	args = append(args, dst)
	out, err := exec.Command(ffmpeg, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg tag: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// WriteTagsInPlace remux-tags path in place. If cover fails, retries without cover and returns a warning.
func WriteTagsInPlace(ffmpeg, path string, tags Tags, cover string) (warning string, err error) {
	if ffmpeg == "" {
		return "", fmt.Errorf("ffmpeg not found")
	}
	ext := filepath.Ext(path)
	tagged := strings.TrimSuffix(path, ext) + ".tagged" + ext
	try := func(c string) error {
		if err := RemuxTags(ffmpeg, path, tagged, tags, c); err != nil {
			_ = os.Remove(tagged)
			return err
		}
		if err := os.Rename(tagged, path); err != nil {
			_ = os.Remove(tagged)
			return err
		}
		return nil
	}
	if cover != "" {
		if err := try(cover); err == nil {
			return "", nil
		}
		if err2 := try(""); err2 != nil {
			return "封面写入失败，标签也未写入: " + err2.Error(), err2
		}
		return "封面写入失败，已跳过封面", nil
	}
	if err := try(""); err != nil {
		return "", err
	}
	return "", nil
}

func parseFFmpegTime(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("bad time")
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	sec, err := strconv.ParseFloat(parts[2], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration((h*3600 + m*60 + sec) * float64(time.Second)), nil
}

func metaArgs(t Tags) []string {
	var args []string
	add := func(k, v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		args = append(args, "-metadata", k+"="+v)
	}
	add("title", t.Title)
	add("artist", t.Artist)
	add("album", t.Album)
	if t.Lyrics != "" {
		add("lyrics", t.Lyrics)
		add("LYRICS", t.Lyrics)
	}
	return args
}
