package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeFilename(t *testing.T) {
	got := SanitizeFilename(`a/b:c*d?e"f<g>h|i`)
	for _, c := range []string{`/`, `:`, `*`, `?`, `"`, `<`, `>`, `|`} {
		if strings.Contains(got, c) {
			t.Fatalf("still contains %q: %q", c, got)
		}
	}
	if SanitizeFilename("   ") != "unknown" {
		t.Fatal("empty should become unknown")
	}
}

func TestBuildDownloadPathCollision(t *testing.T) {
	dir := t.TempDir()
	p1 := BuildDownloadPath(dir, "Artist", "Song", "mp3")
	if err := os.WriteFile(p1, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p2 := BuildDownloadPath(dir, "Artist", "Song", "mp3")
	if p1 == p2 {
		t.Fatalf("expected unique path, got same %q", p1)
	}
	if filepath.Base(p2) != "Artist - Song (2).mp3" {
		t.Fatalf("got %q", filepath.Base(p2))
	}
}
