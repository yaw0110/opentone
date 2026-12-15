package transcode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveBitrate(t *testing.T) {
	if EffectiveBitrate(320, 192) != 192 {
		t.Fatal("should take min")
	}
	if EffectiveBitrate(128, 320) != 128 {
		t.Fatal("should keep want when source higher")
	}
	if EffectiveBitrate(320, 0) != 320 {
		t.Fatal("no source → want")
	}
}

func TestUniquePath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.mp3")
	if UniquePath(p) != p {
		t.Fatal("missing file should return same")
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := UniquePath(p)
	if u == p || filepath.Base(u) != "a (2).mp3" {
		t.Fatalf("got %s", u)
	}
}

func TestStripLRCTimestamps(t *testing.T) {
	in := "[00:01.00]hello\n[00:02.00]world\n"
	got := StripLRCTimestamps(in)
	if got != "hello\nworld" {
		t.Fatalf("%q", got)
	}
}

func TestWriteTagsInPlaceRoundTrip(t *testing.T) {
	ffmpeg := FindFFmpeg()
	ffprobe := FindFFprobe()
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("ffmpeg/ffprobe not available")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp3")
	cover := filepath.Join(dir, "cover.jpg")
	if out, err := exec.Command(ffmpeg, "-y", "-f", "lavfi", "-i", "sine=f=440:d=0.4",
		"-c:a", "libmp3lame", "-b:a", "64k", src).CombinedOutput(); err != nil {
		t.Fatalf("gen mp3: %v %s", err, out)
	}
	if out, err := exec.Command(ffmpeg, "-y", "-f", "lavfi", "-i", "color=c=blue:s=32x32:d=1",
		"-frames:v", "1", cover).CombinedOutput(); err != nil {
		t.Fatalf("gen cover: %v %s", err, out)
	}
	tags := Tags{Title: "晴天", Artist: "周杰伦", Album: "叶惠美", Lyrics: "故事的小黄花"}
	if w, err := WriteTagsInPlace(ffmpeg, src, tags, cover); err != nil {
		t.Fatalf("WriteTagsInPlace: %v", err)
	} else if w != "" {
		t.Fatalf("unexpected warning: %s", w)
	}
	info, err := Probe(ffprobe, src)
	if err != nil || info == nil {
		t.Fatalf("probe: %v %#v", err, info)
	}
	if info.Tags.Title != tags.Title || info.Tags.Artist != tags.Artist || info.Tags.Album != tags.Album {
		t.Fatalf("tags=%+v want %+v", info.Tags, tags)
	}
	if !info.HasCover {
		t.Fatal("missing cover")
	}
	if !info.HasLyrics || !strings.Contains(info.Tags.Lyrics, "小黄花") {
		t.Fatalf("lyrics=%q", info.Tags.Lyrics)
	}
}
