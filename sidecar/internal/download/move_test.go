package download

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestMoveFileRenameSameDirectory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.part")
	dst := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("src still there: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "x" {
		t.Fatalf("dst %q %v", got, err)
	}
}

func TestMoveFileCopiesOnCrossDevice(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.part")
	dst := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := moveFileRename(src, dst, func(string, string) error {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: syscall.EXDEV}
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "hello" {
		t.Fatalf("dst %q %v", got, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("src still there: %v", err)
	}
}

func TestOpenPartUsesScratchWhenDestRejects(t *testing.T) {
	dest := t.TempDir()
	if err := os.Chmod(dest, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dest, 0o755) })
	scratch := t.TempDir()
	f, part, err := openPart(filepath.Join(dest, "Song.mp3"), scratch)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	t.Cleanup(func() { _ = os.Remove(part) })
	if filepath.Dir(part) != scratch {
		t.Fatalf("part %s not in scratch %s", part, scratch)
	}
	if _, err := os.Stat(filepath.Join(dest, "Song.mp3.part")); !os.IsNotExist(err) {
		t.Fatalf("dest part exists: %v", err)
	}
}

func TestCommitDownloadFallsBackWhenDestDenied(t *testing.T) {
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "a.part")
	if err := os.WriteFile(src, []byte("song"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := os.Chmod(dest, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dest, 0o755) })
	private := t.TempDir()
	saved, fallback, err := commitDownload(src, filepath.Join(dest, "a.mp3"), private)
	if err != nil {
		t.Fatal(err)
	}
	if !fallback || saved != filepath.Join(private, "a.mp3") {
		t.Fatalf("saved %q fallback %v", saved, fallback)
	}
	got, err := os.ReadFile(saved)
	if err != nil || string(got) != "song" {
		t.Fatalf("body %q %v", got, err)
	}
}
