package download

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func storedTask(id string, status Status, notified string) store.DownloadRow {
	t := Task{
		ID: id, Status: status, Stage: Stage(status), Kind: "download", CreatedAt: time.Now(),
		Song: util.Song{Song: model.Song{ID: id, Name: "s" + id, Source: "qq"}},
	}
	data, _ := json.Marshal(t)
	return store.DownloadRow{ID: id, Kind: "download", Status: string(status), Stage: string(status),
		Notified: notified, CreatedAt: t.CreatedAt, Data: data}
}

func TestRestartInterruptsUnfinishedAndKeepsNotified(t *testing.T) {
	dir := t.TempDir()
	db := testDB(t, dir)
	if err := db.SaveDownloads([]store.DownloadRow{
		storedTask("1", StatusDone, "done"), storedTask("2", StatusQueued, ""), storedTask("3", StatusRunning, ""),
	}); err != nil {
		t.Fatal(err)
	}
	open := func() *Queue {
		q, err := NewQueue(db, dir, provider.NewRegistry(), func() string { return dir }, testCfg)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}

	q := open()
	if got, _ := q.Get("1"); got.Status != StatusDone || got.Notified != "done" || got.ErrorCode != "" {
		t.Fatalf("finished task must be untouched: %+v", got)
	}
	for _, id := range []string{"2", "3"} {
		if got, _ := q.Get(id); got.Status != StatusError || got.Error != "interrupted" || got.ErrorCode != CodeInterrupted || got.Notified != "" {
			t.Fatalf("unfinished task should come back interrupted and unannounced: %+v", got)
		}
	}
	if q.MarkNotified("3", StatusDone) {
		t.Fatal("must not mark a status the task doesn't have")
	}
	if !q.MarkNotified("3", StatusError) || q.MarkNotified("missing", StatusError) {
		t.Fatal("MarkNotified result")
	}
	q.Close()
	q.Close() // idempotent

	q = open()
	if got, _ := q.Get("3"); got.Status != StatusError || got.Notified != "error" || got.ErrorCode != CodeInterrupted {
		t.Fatalf("interrupted status and notified flag should persist: %+v", got)
	}
	// Retrying means the next result is news again.
	q.Retry("3")
	if got, _ := q.Get("3"); got.Notified != "" {
		t.Fatalf("retry should clear notified: %+v", got)
	}
	q.Close()
	// D-05: using the queue after Close used to panic (send on closed channel).
	if _, err := q.Enqueue(util.Song{Song: model.Song{ID: "late", Name: "x", Source: "qq"}}); err != nil {
		t.Fatal(err)
	}
	q.Retry("3")
}
