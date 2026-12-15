package download

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

type sseEvent struct{ name, data string }

// sseClient connects to an SSE endpoint and delivers parsed events on a channel.
func sseClient(t *testing.T, url string) <-chan sseEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan sseEvent, 256)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[6:]
			case line == "" && ev.name != "":
				out <- ev
				ev = sseEvent{}
			}
		}
	}()
	return out
}

func nextEvent(t *testing.T, ch <-chan sseEvent, name string) sseEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.name == name {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %q event", name)
		}
	}
}

func TestEventsSnapshotTaskRemoved(t *testing.T) {
	dir := t.TempDir()
	payload := audioPayload()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)
	fake := &provider.Fake{IDVal: "qq", NameVal: "QQ",
		URLFn: func(*model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
		},
		LyricsFn: func(*model.Song) (string, error) { return "", nil }}
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(fake), func() string { return filepath.Join(dir, "Music") }, cfgOriginal)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeSSE(w, r, q.Hub(), func() any { return map[string]any{"downloads": q.List(), "exports": q.ListExports()} })
	}))
	t.Cleanup(srv.Close)
	events := sseClient(t, srv.URL)

	var snap struct {
		Downloads []Task `json:"downloads"`
		Exports   []Task `json:"exports"`
	}
	if err := json.Unmarshal([]byte(nextEvent(t, events, "snapshot").data), &snap); err != nil || snap.Downloads == nil || snap.Exports == nil {
		t.Fatalf("snapshot: %+v err=%v", snap, err)
	}

	song := util.Song{Song: model.Song{ID: "hub1", Name: "H", Artist: "A", Source: "qq"}}
	res, _ := q.Enqueue(song)
	// Every status transition is delivered as a full task; the last one is the finished task.
	var last Task
	for last.Status != StatusDone {
		if err := json.Unmarshal([]byte(nextEvent(t, events, "task").data), &last); err != nil {
			t.Fatal(err)
		}
		if last.ID != res.ID || last.Kind != "download" || last.Song.Name != "H" {
			t.Fatalf("task event is not the full task: %+v", last)
		}
	}
	if last.Path == "" || last.Progress != 1 {
		t.Fatalf("final event: %+v", last)
	}

	q.Delete(res.ID, false, "user")
	var removed struct{ ID string }
	if err := json.Unmarshal([]byte(nextEvent(t, events, "removed").data), &removed); err != nil || removed.ID != res.ID {
		t.Fatalf("removed: %+v err=%v", removed, err)
	}
}

// D-06: the snapshot used to be taken before subscribing, so a change in between was lost.
func TestEventsSubscribeBeforeSnapshot(t *testing.T) {
	h := NewHub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeSSE(w, r, h, func() any {
			h.Publish("task", map[string]string{"id": "during-snapshot"})
			return []string{}
		})
	}))
	t.Cleanup(srv.Close)
	events := sseClient(t, srv.URL)
	nextEvent(t, events, "snapshot")
	if ev := nextEvent(t, events, "task"); !strings.Contains(ev.data, "during-snapshot") {
		t.Fatalf("got %+v", ev)
	}
}

// D-04: retrying a running task must not leave two runs writing the same file.
func TestRetryWhileRunningRunsOnce(t *testing.T) {
	dir := t.TempDir()
	payload := audioPayload()
	release := make(chan struct{})
	concurrent, peak := 0, 0
	lock := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock <- struct{}{}
		concurrent++
		peak = max(peak, concurrent)
		<-lock
		select {
		case <-release:
		case <-r.Context().Done():
		}
		lock <- struct{}{}
		concurrent--
		<-lock
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(up.Close)
	fake := &provider.Fake{IDVal: "qq", NameVal: "QQ",
		URLFn: func(*model.Song) (*provider.URLResult, error) {
			return &provider.URLResult{URL: up.URL, Ext: "mp3"}, nil
		},
		LyricsFn: func(*model.Song) (string, error) { return "", nil }}
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(fake), func() string { return filepath.Join(dir, "Music") }, cfgOriginal)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	res, _ := q.Enqueue(util.Song{Song: model.Song{ID: "r1", Name: "R", Artist: "A", Source: "qq"}})
	waitStatus(t, q, res.ID, StatusRunning)
	for i := 0; i < 3; i++ {
		if !q.Retry(res.ID) {
			t.Fatal("retry")
		}
		time.Sleep(30 * time.Millisecond)
	}
	close(release)
	if got := waitDone(t, q, res.ID); got.Error != "" {
		t.Fatalf("final task: %+v", got)
	}
	if peak > 1 {
		t.Fatalf("%d runs of the same task fetched at once", peak)
	}
}

// A subscriber that fell behind and missed events is sent a fresh snapshot once it catches
// up, so the UI cannot stay stuck on a stale task.
func TestEventsResendSnapshotAfterOverflow(t *testing.T) {
	h := NewHub()
	release := make(chan struct{})
	first := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeSSE(w, r, h, func() any {
			if first { // hold the stream so events pile up past the buffer
				first = false
				<-release
			}
			return []string{"state"}
		})
	}))
	t.Cleanup(srv.Close)
	events := sseClient(t, srv.URL)
	deadline := time.Now().Add(2 * time.Second)
	for h.Subscribers() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for i := 0; i < 200; i++ {
		h.Publish("task", map[string]int{"n": i})
	}
	close(release)
	nextEvent(t, events, "snapshot")
	nextEvent(t, events, "snapshot") // the second one makes up for the dropped events
}
