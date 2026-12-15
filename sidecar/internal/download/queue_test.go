package download

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func testDB(t *testing.T, dir string) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(dir, "opentone.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func testCfg() config.File {
	t := true
	return config.File{DownloadFormat: "original", Mp3Bitrate: 320, WriteLrc: &t, EmbedLyrics: &t}
}

func audioPayload() []byte {
	data := make([]byte, minAudioBytes+2048)
	copy(data, []byte("ID3\x03\x00\x00"))
	return data
}

func TestEnqueueExists(t *testing.T) {
	dir := t.TempDir()
	payload := audioPayload()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
		},
		LyricsFn: func(song *model.Song) (string, error) { return "[00:00.00]x", nil },
	}
	music := filepath.Join(dir, "Music")
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(fake), func() string { return music }, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	song := util.Song{Song: model.Song{ID: "1", Name: "A", Artist: "B", Source: "qq", Duration: 200}}
	song.Normalize()
	r1, err := q.Enqueue(song)
	if err != nil || r1.Exists {
		t.Fatalf("%v %+v", err, r1)
	}
	waitDone(t, q, r1.ID)
	r2, err := q.Enqueue(song)
	if err != nil || !r2.Exists || r2.ID != r1.ID {
		t.Fatalf("exists: %+v err=%v", r2, err)
	}
}

func TestRetryAndSSE(t *testing.T) {
	dir := t.TempDir()
	var n int
	payload := audioPayload()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.WriteHeader(500)
			_, _ = w.Write([]byte("nope"))
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)

	fake := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		URLFn: func(song *model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
		},
		URLWithQualityFn: func(song *model.Song, quality string) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
		},
		LyricsFn: func(song *model.Song) (string, error) { return "", nil },
	}
	music := filepath.Join(dir, "Music")
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(fake), func() string { return music }, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	sub := q.Hub().Subscribe()
	defer q.Hub().Unsubscribe(sub)

	song := util.Song{Song: model.Song{ID: "9", Name: "R", Artist: "S", Source: "qq"}}
	song.Normalize()
	res, _ := q.Enqueue(song)
	waitDone(t, q, res.ID)

	q.mu.Lock()
	q.byID[res.ID].Status, q.byID[res.ID].Stage, q.byID[res.ID].Error = StatusError, StageError, "boom"
	q.mu.Unlock()
	if !q.Retry(res.ID) {
		t.Fatal("retry")
	}
	waitDone(t, q, res.ID)

	select {
	case <-sub.C:
	case <-time.After(2 * time.Second):
		t.Fatal("no sse")
	}
}

func TestDeleteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.mp3")
	_ = os.WriteFile(path, audioPayload(), 0o644)
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(), func() string { return dir }, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.mu.Lock()
	q.tasks = append(q.tasks, &Task{ID: "d1", Status: StatusDone, Path: path, Kind: "download"})
	q.byID["d1"] = q.tasks[0]
	q.mu.Unlock()
	if !q.Delete("d1", true, "user") {
		t.Fatal("delete")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file should be gone")
	}
}

func waitDone(t *testing.T, q *Queue, id string) Task {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := q.Get(id)
		if ok && task.Status == StatusDone {
			return task
		}
		if ok && task.Status == StatusError {
			t.Fatalf("error: %s verify=%+v", task.Error, task.Verify)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timeout")
	return Task{}
}
