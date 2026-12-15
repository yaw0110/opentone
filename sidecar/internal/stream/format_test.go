package stream

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExtFromURL(t *testing.T) {
	tests := map[string]string{
		"https://ws.stream.qqmusic.qq.com/O801xxx.ogg":                    "ogg",
		"https://example.com/a/b/M800xxx.mp3?token=1":                     "mp3",
		"https://example.com/track.m4a":                                   "m4a",
		"https://example.com/path/file.FLAC":                              "flac",
		"https://example.com/noext":                                       "",
		"https://upos.bilivideo.com/x/44053694401-1-30280.m4s?deadline=1": "m4a",
	}
	for in, want := range tests {
		if got := ExtFromURL(in); got != want {
			t.Fatalf("ExtFromURL(%q)=%q want %q", in, got, want)
		}
	}
}

func TestIsWebKitPlayable(t *testing.T) {
	for _, ok := range []string{"mp3", ".m4a", "flac", "AAC", "wav"} {
		if !IsWebKitPlayable(ok) {
			t.Fatalf("%q should be playable", ok)
		}
	}
	for _, bad := range []string{"ogg", "oga", "opus", ""} {
		if IsWebKitPlayable(bad) {
			t.Fatalf("%q should not be playable", bad)
		}
	}
}

func TestFindFFmpeg(t *testing.T) {
	// Best-effort: if a runnable ffmpeg exists on this machine, FindFFmpeg must return it.
	path := FindFFmpeg()
	if path == "" {
		t.Log("no runnable ffmpeg found (ok on CI without brew)")
		return
	}
	t.Logf("ffmpeg=%s", path)
}

func TestTranscodeToM4APartSuffix(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.wav")
	if out, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", src).CombinedOutput(); err != nil {
		t.Skipf("cannot make fixture: %v %s", err, out)
	}
	dst := filepath.Join(dir, "out.m4a.part")
	if err := TranscodeToM4A(ff, src, dst); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		t.Fatalf("empty output: %v", err)
	}
}
