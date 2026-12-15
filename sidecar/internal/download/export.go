package download

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/transcode"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

type ExportItem struct {
	DownloadID string `json:"downloadId,omitempty"`
	Path       string `json:"path,omitempty"`
}

type ExportRequest struct {
	Items     []ExportItem `json:"items"`
	Format    string       `json:"format"`
	Bitrate   int          `json:"bitrate,omitempty"`
	OutDir    string       `json:"outDir,omitempty"`
	EmbedTags *bool        `json:"embedTags,omitempty"`
	WriteLrc  *bool        `json:"writeLrc,omitempty"`
}

func (q *Queue) EnqueueExport(req ExportRequest) ([]string, error) {
	format := strings.ToLower(strings.TrimSpace(req.Format))
	switch format {
	case "mp3", "flac", "m4a", "wav":
	default:
		return nil, fmt.Errorf("unsupported format %q", req.Format)
	}
	if transcode.FindFFmpeg() == "" {
		return nil, fmt.Errorf("ffmpeg not found; install with: brew install ffmpeg")
	}
	embed := true
	if req.EmbedTags != nil {
		embed = *req.EmbedTags
	}
	writeLrc := true
	if req.WriteLrc != nil {
		writeLrc = *req.WriteLrc
	}
	br := req.Bitrate
	if br == 0 {
		br = 320
	}

	ids := make([]string, 0, len(req.Items))
	for _, it := range req.Items {
		inPath := it.Path
		var song util.Song
		if it.DownloadID != "" {
			t, ok := q.Get(it.DownloadID)
			if !ok {
				return nil, fmt.Errorf("download %s not found", it.DownloadID)
			}
			if t.Path == "" {
				return nil, fmt.Errorf("download %s has no file", it.DownloadID)
			}
			inPath = t.Path
			song = t.Song
		}
		if inPath == "" {
			return nil, fmt.Errorf("item requires downloadId or path")
		}
		if _, err := os.Stat(inPath); err != nil {
			return nil, fmt.Errorf("input %s: %w", inPath, err)
		}
		outDir := req.OutDir
		if outDir == "" {
			outDir = filepath.Join(q.downloadDir(), "export", format)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return nil, err
		}
		base := strings.TrimSuffix(filepath.Base(inPath), filepath.Ext(inPath))
		outPath := transcode.UniquePath(filepath.Join(outDir, base+"."+format))

		id := fmt.Sprintf("e%d", time.Now().UnixNano()+int64(q.seq.Add(1)))
		t := &Task{
			ID: id, Song: song, Status: StatusQueued, Stage: StageQueued,
			Format: format, InPath: inPath, OutPath: outPath,
			CreatedAt: time.Now(), Kind: "export",
			ExportBitrate: br, EmbedTags: embed, WriteLrcFlag: writeLrc,
		}
		q.mu.Lock()
		q.tasks = append(q.tasks, t)
		q.byID[id] = t
		snap := *t
		q.mu.Unlock()
		q.changed(snap)
		ids = append(ids, id)
		q.enqueueJob(id)
	}
	return ids, nil
}

func (q *Queue) runExport(ctx context.Context, id string, song util.Song, inPath, format string) (string, error) {
	select {
	case q.exportSem <- struct{}{}:
		defer func() { <-q.exportSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	q.mu.Lock()
	t := q.byID[id]
	outPath, bitrate, embedTags, writeLrc := "", 320, true, true
	if t != nil {
		outPath = t.OutPath
		bitrate = t.ExportBitrate
		embedTags = t.EmbedTags
		writeLrc = t.WriteLrcFlag
		if bitrate <= 0 {
			bitrate = 320
		}
	}
	q.mu.Unlock()
	if outPath == "" {
		return "", fmt.Errorf("missing out path")
	}

	ffmpeg := transcode.FindFFmpeg()
	ffprobe := transcode.FindFFprobe()
	probe, _ := transcode.Probe(ffprobe, inPath)
	srcBr := 0
	dur := float64(song.Duration)
	tags := transcode.Tags{Title: song.Name, Artist: song.Artist, Album: song.Album}
	warnings := []string{}
	if probe != nil {
		srcBr = probe.Bitrate
		if dur <= 0 {
			dur = probe.Duration
		}
		if song.Name == "" {
			tags = probe.Tags
		}
	}
	srcLrc := strings.TrimSuffix(inPath, filepath.Ext(inPath)) + ".lrc"
	var lrcBytes []byte
	if data, err := os.ReadFile(srcLrc); err == nil && len(data) > 0 {
		lrcBytes = data
		if embedTags && tags.Lyrics == "" {
			tags.Lyrics = transcode.StripLRCTimestamps(string(data))
		}
	}
	ext := strings.ToLower(filepath.Ext(inPath))
	if (format == "flac" || format == "wav") && (ext == ".mp3" || ext == ".ogg" || ext == ".m4a") {
		warnings = append(warnings, "不会提升音质")
	}
	br := transcode.EffectiveBitrate(bitrate, srcBr)

	q.setStage(id, StageConverting, 0)
	opts := transcode.ConvertOpts{
		FFmpeg: ffmpeg, Src: inPath, Dst: outPath, Format: format, Bitrate: br, Duration: dur,
		OnProg: func(r float64) { q.setProgress(id, r) },
	}
	if embedTags {
		opts.Tags = tags
		cover, coverWarn := q.prepareCover(ctx, q.clientForSource(song.Source), song.Cover, filepath.Dir(outPath))
		if cover != "" {
			opts.Cover = cover
			defer os.Remove(cover)
		}
		if coverWarn != "" {
			warnings = append(warnings, coverWarn)
		}
	}
	err := transcode.Convert(opts)
	if err != nil && opts.Cover != "" {
		opts.Cover = ""
		err = transcode.Convert(opts)
		if err == nil {
			warnings = append(warnings, "封面写入失败，已跳过封面")
		}
	}
	if err != nil {
		_ = os.Remove(outPath)
		return "", err
	}

	if writeLrc && len(lrcBytes) > 0 {
		dstLrc := strings.TrimSuffix(outPath, filepath.Ext(outPath)) + ".lrc"
		_ = os.WriteFile(dstLrc, lrcBytes, 0o644)
	}

	q.setStage(id, StageVerifying, 0.99)
	expect := format
	if format != "mp3" {
		expect = "original"
	}
	vr := VerifyFile(outPath, 0, dur, expect)
	vr.Warnings = append(warnings, vr.Warnings...)
	q.updateTask(id, func(t *Task) {
		t.Verify = &vr
		t.Format = format
		t.Path = outPath
		t.OutPath = outPath
	})
	if !vr.OK {
		_ = os.Remove(outPath)
		return "", fmt.Errorf("%s", vr.Message)
	}
	return outPath, nil
}
