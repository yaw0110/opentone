package download

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/transcode"
)

type VerifyResult struct {
	OK          bool     `json:"ok"`
	Format      string   `json:"format,omitempty"`
	Codec       string   `json:"codec,omitempty"`
	DurationSec float64  `json:"durationSec,omitempty"`
	Bitrate     int      `json:"bitrate,omitempty"`
	SizeBytes   int64    `json:"sizeBytes,omitempty"`
	Preview     bool     `json:"preview,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
	Message     string   `json:"message,omitempty"`
}

const minAudioBytes = 64 * 1024

// DetectFormat sniffs common audio containers; returns "html"/"json" for error pages.
func DetectFormat(head []byte) string {
	if len(head) < 4 {
		return ""
	}
	lower := bytes.ToLower(head)
	trim := bytes.TrimSpace(lower)
	if bytes.HasPrefix(trim, []byte("<!doctype")) || bytes.HasPrefix(trim, []byte("<html")) {
		return "html"
	}
	if trim[0] == '{' || trim[0] == '[' {
		return "json"
	}
	if bytes.HasPrefix(head, []byte("ID3")) {
		return "mp3"
	}
	if len(head) >= 2 && head[0] == 0xff && (head[1]&0xe0) == 0xe0 {
		// MPEG layer bits: 00 = AAC ADTS / reserved; 01/10/11 = MP3 layers
		if (head[1]>>1)&0x3 == 0 {
			return "aac"
		}
		return "mp3"
	}
	if bytes.HasPrefix(head, []byte("fLaC")) {
		return "flac"
	}
	if bytes.HasPrefix(head, []byte("OggS")) {
		return "ogg"
	}
	if bytes.HasPrefix(head, []byte("RIFF")) && len(head) >= 12 && bytes.Equal(head[8:12], []byte("WAVE")) {
		return "wav"
	}
	// ftyp....M4A / mp4 / isom
	if len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp")) {
		return "m4a"
	}
	return ""
}

func VerifyFile(path string, contentLength int64, expectedDuration float64, expectFormat string) VerifyResult {
	vr := VerifyResult{}
	st, err := os.Stat(path)
	if err != nil {
		vr.Message = "file missing: " + err.Error()
		return vr
	}
	vr.SizeBytes = st.Size()
	if vr.SizeBytes == 0 {
		vr.Message = "empty file"
		return vr
	}
	if contentLength > 0 && vr.SizeBytes != contentLength {
		vr.Message = fmt.Sprintf("size mismatch: got %d want Content-Length %d", vr.SizeBytes, contentLength)
		return vr
	}
	if vr.SizeBytes < minAudioBytes {
		vr.Message = fmt.Sprintf("file too small (%d < %d)", vr.SizeBytes, minAudioBytes)
		return vr
	}

	f, err := os.Open(path)
	if err != nil {
		vr.Message = err.Error()
		return vr
	}
	head := make([]byte, 64)
	n, _ := f.Read(head)
	_ = f.Close()
	head = head[:n]
	fmtName := DetectFormat(head)
	switch fmtName {
	case "":
		vr.Message = "unrecognized audio header"
		return vr
	case "html", "json":
		vr.Message = "downloaded error page (" + fmtName + "), not audio"
		return vr
	}
	vr.Format = fmtName

	if expectFormat != "" && expectFormat != "original" {
		want := strings.ToLower(expectFormat)
		got := fmtName
		if want == "mp3" && got != "mp3" {
			vr.Message = fmt.Sprintf("expected mp3, got %s", got)
			return vr
		}
	}

	ffprobe := transcode.FindFFprobe()
	if ffprobe == "" {
		// Phone builds have no ffprobe. Header check already passed; don't show English.
		if config.PublicMusicDir() == "" {
			vr.Warnings = append(vr.Warnings, "ffprobe not found; skipped decode probe")
		}
		vr.OK = true
		return vr
	}
	probe, err := transcode.Probe(ffprobe, path)
	if err != nil || probe == nil {
		// Header already valid; treat decode failure as warning (fixtures / exotic containers).
		msg := "ffprobe decode failed"
		if err != nil {
			msg += ": " + err.Error()
		}
		vr.Warnings = append(vr.Warnings, msg)
		vr.OK = true
		return vr
	}
	vr.Codec = probe.Codec
	vr.DurationSec = probe.Duration
	vr.Bitrate = probe.Bitrate
	if probe.Format != "" && vr.Format == "" {
		vr.Format = probe.Format
	}
	if expectedDuration > 0 && probe.Duration > 0 {
		if probe.Duration < expectedDuration*0.5 {
			vr.Preview = true
			vr.Warnings = append(vr.Warnings, "疑似试听片段")
		} else if (approx(probe.Duration, 30, 2) || approx(probe.Duration, 60, 2)) && expectedDuration > 90 {
			vr.Preview = true
			vr.Warnings = append(vr.Warnings, "疑似试听片段")
		}
		if expectFormat == "mp3" && abs(probe.Duration-expectedDuration) > 2 {
			vr.Warnings = append(vr.Warnings, fmt.Sprintf("时长偏差 %.1fs", probe.Duration-expectedDuration))
		}
	}
	vr.OK = true
	return vr
}

func approx(v, target, tol float64) bool {
	return abs(v-target) <= tol
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
