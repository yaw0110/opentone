package download

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func rawText(t *testing.T, dir, q string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "opentone.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v sql.NullString
	if err := db.QueryRow(q).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v.String
}

// H1b: removing a download keeps its record (soft delete, by whoever asked); only "同时删除文件" removes files.
func TestDeleteKeepsTheRecordAndSaysWhoQueuedAndWhoRemovedIt(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.mp3")
	lyrics := filepath.Join(dir, "a.lrc")
	keep := filepath.Join(dir, "b.mp3")
	for _, p := range []string{audio, lyrics, keep} {
		if err := os.WriteFile(p, audioPayload(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db := testDB(t, dir)
	q, err := NewQueue(db, dir, provider.NewRegistry(), func() string { return dir }, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.mu.Lock()
	for id, path := range map[string]string{"a": audio, "b": keep} {
		task := &Task{ID: id, Status: StatusDone, Stage: StageDone, Path: path, Kind: "download", CreatedBy: "sess_dl"}
		q.tasks = append(q.tasks, task)
		q.byID[id] = task
	}
	q.mu.Unlock()
	if err := q.save(*q.byID["a"], *q.byID["b"]); err != nil {
		t.Fatal(err)
	}
	if got := rawText(t, dir, `SELECT created_by FROM downloads WHERE id='a'`); got != "sess_dl" {
		t.Fatalf("created_by = %q", got)
	}

	if !q.Delete("a", true, "mcp:Cursor") { // with the files
		t.Fatal("delete a")
	}
	if !q.Delete("b", false, "user") { // record only
		t.Fatal("delete b")
	}
	for _, gone := range []string{audio, lyrics} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed from disk", gone)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("the file of a record-only delete must stay: %v", err)
	}
	if rows, _ := db.Downloads(); len(rows) != 0 {
		t.Fatalf("deleted downloads are visible: %+v", rows)
	}
	if got := rawText(t, dir, `SELECT deleted_by FROM downloads WHERE id='a'`); got != "mcp:Cursor" {
		t.Fatalf("a deleted_by = %q", got)
	}
	if got := rawText(t, dir, `SELECT deleted_by FROM downloads WHERE id='b'`); got != "user" {
		t.Fatalf("b deleted_by = %q", got)
	}
	// A restart does not bring them back.
	q2, err := NewQueue(db, dir, provider.NewRegistry(), func() string { return dir }, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer q2.Close()
	if len(q2.List()) != 0 {
		t.Fatalf("deleted downloads came back after a restart: %+v", q2.List())
	}
}
