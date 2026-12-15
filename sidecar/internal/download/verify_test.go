package download

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/config"
)

func writeFixture(t *testing.T, name string, head []byte, size int) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	data := make([]byte, size)
	copy(data, head)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetectFormat(t *testing.T) {
	cases := []struct {
		head []byte
		want string
	}{
		{[]byte("ID3\x03\x00"), "mp3"},
		{[]byte{0xff, 0xfb, 0x90, 0x00}, "mp3"},
		{[]byte("fLaC"), "flac"},
		{[]byte("OggS"), "ogg"},
		{[]byte("RIFF....WAVE"), "wav"},
		{append([]byte{0, 0, 0, 0x20}, []byte("ftypM4A ")...), "m4a"},
		{[]byte("<!DOCTYPE html><html>"), "html"},
		{[]byte(`{"error":true}`), "json"},
	}
	for _, c := range cases {
		if got := DetectFormat(c.head); got != c.want {
			t.Fatalf("DetectFormat(%q)=%q want %q", c.head[:min(8, len(c.head))], got, c.want)
		}
	}
}

func TestVerifyFileOK(t *testing.T) {
	path := writeFixture(t, "a.mp3", []byte("ID3\x03\x00\x00"), minAudioBytes+10)
	vr := VerifyFile(path, int64(minAudioBytes+10), 0, "mp3")
	if !vr.OK {
		t.Fatalf("want ok: %+v", vr)
	}
	if vr.Format != "mp3" {
		t.Fatalf("format=%s", vr.Format)
	}
}

func TestVerifyNoFFprobeWarningWhenPublicMusicDir(t *testing.T) {
	config.SetPublicMusicDir("/storage/emulated/0/Music")
	t.Cleanup(func() { config.SetPublicMusicDir("") })
	path := writeFixture(t, "a.mp3", []byte("ID3\x03\x00\x00"), minAudioBytes+10)
	vr := VerifyFile(path, int64(minAudioBytes+10), 0, "original")
	if !vr.OK {
		t.Fatalf("want ok: %+v", vr)
	}
	for _, w := range vr.Warnings {
		if strings.Contains(w, "ffprobe not found") {
			t.Fatalf("phone warning %q", w)
		}
	}
}

func TestVerifyFileTooSmall(t *testing.T) {
	path := writeFixture(t, "a.mp3", []byte("ID3"), 100)
	vr := VerifyFile(path, 100, 0, "mp3")
	if vr.OK {
		t.Fatal("expected fail")
	}
}

func TestVerifyFileHTML(t *testing.T) {
	head := []byte("<!DOCTYPE html><html>err</html>")
	path := writeFixture(t, "bad.mp3", head, minAudioBytes+10)
	vr := VerifyFile(path, int64(minAudioBytes+10), 0, "")
	if vr.OK || vr.Message == "" {
		t.Fatalf("want html fail: %+v", vr)
	}
}

func TestVerifyFileTruncatedContentLength(t *testing.T) {
	path := writeFixture(t, "a.mp3", []byte("ID3"), minAudioBytes+10)
	vr := VerifyFile(path, int64(minAudioBytes+100), 0, "mp3")
	if vr.OK {
		t.Fatal("expected size mismatch")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
