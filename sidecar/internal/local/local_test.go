package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

// testdata/* are 3-second tones made with ffmpeg (see testdata/README.md).
func TestDurationOfEachFormat(t *testing.T) {
	for _, name := range []string{"tagged.mp3", "cbr.mp3", "tagged.flac", "tagged.m4a", "tagged.ogg", "tagged.opus", "plain.wav"} {
		f, err := os.Open(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		st, _ := f.Stat()
		format := Sniff(f, "")
		if want := map[string]string{"tagged.mp3": "mp3", "cbr.mp3": "mp3", "tagged.flac": "flac", "tagged.m4a": "m4a", "tagged.ogg": "ogg", "tagged.opus": "opus", "plain.wav": "wav"}[name]; format != want {
			t.Errorf("%s: sniffed %q want %q", name, format, want)
		}
		got := Duration(f, st.Size(), format)
		f.Close()
		if got != 3 {
			t.Errorf("%s: duration %d, want 3", name, got)
		}
	}
}

func TestDurationOfGarbageIsUnknown(t *testing.T) {
	dir := t.TempDir()
	for _, ext := range []string{"mp3", "flac", "m4a", "ogg", "wav"} {
		p := filepath.Join(dir, "x."+ext)
		_ = os.WriteFile(p, []byte("not audio at all, just some bytes that are long enough to read"), 0o644)
		f, _ := os.Open(p)
		if d := Duration(f, 60, ext); d != 0 {
			t.Errorf("%s: garbage gave %d", ext, d)
		}
		f.Close()
	}
}

func TestReadMetaTagsAndCover(t *testing.T) {
	for _, name := range []string{"tagged.mp3", "tagged.m4a", "tagged.flac"} {
		m, err := ReadMeta(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if m.Title != "晴天" || m.Artist != "周杰伦" || m.Album != "叶惠美" || m.Duration != 3 {
			t.Errorf("%s: %+v", name, m)
		}
		// the flac has no picture of its own: testdata/cover.png next to it counts
		if !m.HasCover {
			t.Errorf("%s: no cover", name)
		}
	}
	b, mime, err := Cover(filepath.Join("testdata", "tagged.mp3"))
	if err != nil || mime != "image/png" || len(b) == 0 {
		t.Fatalf("cover %d %q %v", len(b), mime, err)
	}
	if got := Lyrics(filepath.Join("testdata", "tagged.mp3"), ""); got != "[00:00.00]晴天的歌词" {
		t.Errorf("embedded lyrics %q", got)
	}
}

func TestFromFilename(t *testing.T) {
	for in, want := range map[string][2]string{
		"周杰伦 - 晴天.mp3":      {"周杰伦", "晴天"},
		"01. 周杰伦 - 晴天.flac": {"周杰伦", "晴天"},
		"03 - 七里香.mp3":      {"", "七里香"},
		"晴天.m4a":            {"", "晴天"},
		"A - B - C.mp3":     {"A", "B - C"},
	} {
		a, ti := FromFilename(in)
		if a != want[0] || ti != want[1] {
			t.Errorf("%q → %q / %q, want %q / %q", in, a, ti, want[0], want[1])
		}
	}
}

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanSearchRescanAndRemove(t *testing.T) {
	db := openDB(t)
	lib := New(db, nil)
	root := t.TempDir()
	copyFile(t, "testdata/tagged.mp3", filepath.Join(root, "a", "x.mp3"))
	copyFile(t, "testdata/cbr.mp3", filepath.Join(root, "a", "陈奕迅 - 十年.mp3"))
	copyFile(t, "testdata/tagged.flac", filepath.Join(root, "b", "y.flac"))
	copyFile(t, "testdata/plain.wav", filepath.Join(root, ".hidden", "z.wav"))
	_ = os.WriteFile(filepath.Join(root, "a", "notes.txt"), []byte("x"), 0o644)

	st := lib.Scan(context.Background(), []string{root})
	if st.Added != 3 || st.Count != 3 || st.Removed != 0 || st.Error != "" {
		t.Fatalf("first scan %+v", st)
	}
	p := NewProvider(db)
	songs, more, err := p.Search(context.Background(), "十年 陈奕迅", 1, 30)
	if err != nil || more || len(songs) != 1 || songs[0].Name != "十年" || songs[0].Artist != "陈奕迅" || songs[0].Source != ID {
		t.Fatalf("search %+v %v %v", songs, more, err)
	}
	songs, _, _ = p.Search(context.Background(), "晴天", 1, 30)
	if len(songs) != 2 {
		t.Fatalf("晴天 should match the mp3 and the flac: %+v", songs)
	}
	for _, s := range songs {
		if s.Duration != 3 {
			t.Errorf("duration %+v", s)
		}
	}
	// The path never leaves the sidecar.
	if songs[0].Link != "" || songs[0].URL != "" {
		t.Errorf("song exposes a location: %+v", songs[0])
	}

	// Unchanged files are not re-read; an .lrc appearing is picked up.
	_ = os.WriteFile(filepath.Join(root, "a", "陈奕迅 - 十年.lrc"), []byte("[00:01.00]十年"), 0o644)
	st = lib.Scan(context.Background(), []string{root})
	if st.Added != 0 || st.Updated != 1 || st.Removed != 0 {
		t.Fatalf("rescan %+v", st)
	}
	ten, _, _ := p.Search(context.Background(), "十年", 1, 30)
	if lrc, err := p.Lyrics(&ten[0]); err != nil || lrc != "[00:01.00]十年" {
		t.Fatalf("lrc %q %v", lrc, err)
	}
	if path, ext, err := p.LocalPath(&ten[0]); err != nil || ext != "mp3" || filepath.Base(path) != "陈奕迅 - 十年.mp3" {
		t.Fatalf("local path %q %q %v", path, ext, err)
	}

	// A deleted file is soft-deleted on the next scan; its song then says so.
	_ = os.Remove(filepath.Join(root, "a", "陈奕迅 - 十年.mp3"))
	st = lib.Scan(context.Background(), []string{root})
	if st.Removed != 1 || st.Count != 2 {
		t.Fatalf("after delete %+v", st)
	}
	if _, err := p.URL(&ten[0]); err == nil {
		t.Fatal("removed track still resolves")
	}
	// The same file coming back is a new row with the same track id (playlists keep working).
	copyFile(t, "testdata/cbr.mp3", filepath.Join(root, "a", "陈奕迅 - 十年.mp3"))
	st = lib.Scan(context.Background(), []string{root})
	if st.Added != 1 {
		t.Fatalf("re-add %+v", st)
	}
	if _, err := p.URL(&ten[0]); err != nil {
		t.Fatalf("re-added track: %v", err)
	}
}

func TestMissingFolderKeepsItsTracksRemovedFolderDropsThem(t *testing.T) {
	db := openDB(t)
	lib := New(db, nil)
	a, b := t.TempDir(), t.TempDir()
	copyFile(t, "testdata/tagged.mp3", filepath.Join(a, "x.mp3"))
	copyFile(t, "testdata/tagged.flac", filepath.Join(b, "y.flac"))
	if st := lib.Scan(context.Background(), []string{a, b}); st.Count != 2 {
		t.Fatalf("%+v", st)
	}
	gone := filepath.Join(t.TempDir(), "unplugged")
	_ = os.Rename(b, gone)
	st := lib.Scan(context.Background(), []string{a, b})
	if st.Count != 2 || len(st.Missing) != 1 || st.Removed != 0 {
		t.Fatalf("missing folder should keep its tracks: %+v", st)
	}
	st = lib.Scan(context.Background(), []string{a}) // the user took b out of the library
	if st.Count != 1 || st.Removed != 1 {
		t.Fatalf("removed folder should drop its tracks: %+v", st)
	}
}

func TestCoverOfTrackAndPrefix(t *testing.T) {
	db := openDB(t)
	root := t.TempDir()
	copyFile(t, "testdata/tagged.m4a", filepath.Join(root, "x.m4a"))
	copyFile(t, "testdata/tagged.flac", filepath.Join(root, "sub", "y.flac"))
	copyFile(t, "testdata/cover.png", filepath.Join(root, "sub", "cover.png"))
	New(db, nil).Scan(context.Background(), []string{root})
	p := NewProvider(db)
	songs, _, _ := p.Search(context.Background(), "晴天", 1, 30)
	if len(songs) != 2 {
		t.Fatalf("%+v", songs)
	}
	for _, s := range songs {
		if s.Cover != CoverPrefix+s.ID {
			t.Errorf("cover %q", s.Cover)
		}
		if b, mime, err := p.CoverOf(s.ID); err != nil || mime != "image/png" || len(b) == 0 {
			t.Errorf("%s cover: %q %v", s.Ext, mime, err)
		}
	}
	if _, err := p.Lyrics(&model.Song{ID: "nope"}); err == nil {
		t.Error("unknown song has lyrics")
	}
}

func TestSniffBeatsTheExtension(t *testing.T) {
	dir := t.TempDir()
	// An MP4 saved as .aac (old OpenTone downloads did this) and a real ADTS stream.
	copyFile(t, "testdata/tagged.m4a", filepath.Join(dir, "misnamed.aac"))
	for name, want := range map[string]struct {
		format string
		dur    int
	}{filepath.Join(dir, "misnamed.aac"): {"m4a", 3}, "testdata/adts.aac": {"aac", 3}} {
		m, err := ReadMeta(name)
		if err != nil || m.Format != want.format || m.Duration != want.dur {
			t.Errorf("%s: %+v %v, want %+v", name, m, err, want)
		}
	}
}

// P4 review: a folder whose listing fails (permissions revoked) must not lose its songs.
func TestUnreadableSubfolderKeepsItsTracks(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	db := openDB(t)
	lib := New(db, nil)
	root := t.TempDir()
	copyFile(t, "testdata/tagged.mp3", filepath.Join(root, "a.mp3"))
	copyFile(t, "testdata/tagged.flac", filepath.Join(root, "locked", "b.flac"))
	if st := lib.Scan(context.Background(), []string{root}); st.Count != 2 {
		t.Fatalf("%+v", st)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if st := lib.Scan(context.Background(), []string{root}); st.Count != 2 || st.Removed != 0 {
		t.Fatalf("unreadable subfolder lost its tracks: %+v", st)
	}
}

// P4 review: a library folder that is itself a symlink is followed.
func TestSymlinkedLibraryFolder(t *testing.T) {
	db := openDB(t)
	real := t.TempDir()
	copyFile(t, "testdata/tagged.mp3", filepath.Join(real, "a.mp3"))
	link := filepath.Join(t.TempDir(), "music")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	lib := New(db, nil)
	if st := lib.Scan(context.Background(), []string{link}); st.Count != 1 || st.Added != 1 {
		t.Fatalf("symlinked folder: %+v", st)
	}
	if st := lib.Scan(context.Background(), []string{link}); st.Count != 1 || st.Removed != 0 || st.Added != 0 {
		t.Fatalf("rescan of a symlinked folder: %+v", st)
	}
}

// A background scan asked for while another runs is not lost, and scans never overlap.
func TestQueuedScanRuns(t *testing.T) {
	db := openDB(t)
	a, b := t.TempDir(), t.TempDir()
	copyFile(t, "testdata/tagged.mp3", filepath.Join(a, "a.mp3"))
	copyFile(t, "testdata/tagged.flac", filepath.Join(b, "b.flac"))
	lib := New(db, nil)
	lib.ScanAsync([]string{a})
	lib.ScanAsync([]string{a, b}) // queued behind the first
	st := lib.Scan(context.Background(), []string{a, b})
	for i := 0; i < 100 && lib.Status().Scanning; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if got := lib.Status(); got.Scanning || got.Count != 2 || st.Count < 1 {
		t.Fatalf("after queued scans: %+v (sync %+v)", got, st)
	}
}
