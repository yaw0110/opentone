package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAgentSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateAgentSession("s1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateAgentSession("s2", "旧"); err != nil {
		t.Fatal(err)
	}
	// Sessions sort by updated_at (milliseconds). Without a gap the appends below can land in the same
	// millisecond as s2's creation, the tie falls back to rowid and s2 comes first: a flaky failure.
	time.Sleep(3 * time.Millisecond)
	for i, role := range []string{"user", "assistant", "tool"} {
		m, err := db.AppendAgentMessage("s1", role, []byte(`{"role":"`+role+`"}`))
		if err != nil || m.Seq != i+1 {
			t.Fatalf("append %d %+v %v", i, m, err)
		}
	}
	if err := db.SetAgentTitleIfEmpty("s1", "第一句"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAgentTitleIfEmpty("s1", "第二句"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := db.AgentSessions()
	if err != nil || len(list) != 2 || list[0].ID != "s1" || list[0].Title != "第一句" {
		t.Fatalf("%+v %v", list, err)
	}
	msgs, err := db.AgentMessages("s1")
	if err != nil || len(msgs) != 3 || msgs[2].Role != "tool" || string(msgs[1].Payload) != `{"role":"assistant"}` {
		t.Fatalf("%+v %v", msgs, err)
	}
	if ok, err := db.RenameAgentSession("s2", "新"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := db.RenameAgentSession("nope", "x"); ok {
		t.Fatal("rename missing")
	}
	if ok, err := db.DeleteAgentSession("s1"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if msgs, _ := db.AgentMessages("s1"); len(msgs) != 0 {
		t.Fatal("messages left")
	}
	if a, _ := db.AgentSession("s1"); a != nil {
		t.Fatal("session left")
	}
	if a, _ := db.AgentSession("s2"); a == nil || a.Title != "新" {
		t.Fatalf("%+v", a)
	}
}
