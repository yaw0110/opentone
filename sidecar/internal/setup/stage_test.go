package setup

import (
	"strings"
	"testing"
	"time"
)

func TestStageRegistry(t *testing.T) {
	g := NewStageRegistry()
	id := g.Put(&Staged{Name: "x", Models: []Model{{BaseURL: "https://a.example.com/v1", Key: "sk-1"}}})
	if len(id) != 24 || strings.ContainsAny(id, "ghijklmnopqrstuvwxyz") {
		t.Fatalf("id %q", id)
	}
	if g.Len() != 1 {
		t.Fatalf("len %d", g.Len())
	}
	// used up by the first take
	st, ok := g.Take(id)
	if !ok || st.Models[0].Key != "sk-1" {
		t.Fatalf("%+v %v", st, ok)
	}
	if _, ok := g.Take(id); ok {
		t.Fatal("a stage was taken twice")
	}
	if g.Len() != 0 {
		t.Fatalf("len %d", g.Len())
	}

	// an expired import is gone (with its key), and pruning drops it
	old := StageTTL
	StageTTL = 10 * time.Millisecond
	t.Cleanup(func() { StageTTL = old })
	expired := g.Put(&Staged{Models: []Model{{Key: "sk-2"}}})
	time.Sleep(20 * time.Millisecond)
	if _, ok := g.Take(expired); ok {
		t.Fatal("an expired import was taken")
	}
	g.Put(&Staged{})
	if g.Len() != 1 { // the expired one was pruned when the new one came in
		t.Fatalf("len %d", g.Len())
	}
}

// An import nobody confirmed does not keep its key in memory past its expiry, even when no other
// import comes in: Sweep is what the sidecar runs on a timer.
func TestStageExpiryDropsKeys(t *testing.T) {
	g := NewStageRegistry()
	old := StageTTL
	StageTTL = 5 * time.Millisecond
	t.Cleanup(func() { StageTTL = old })
	g.Put(&Staged{Models: []Model{{Key: "sk-a"}, {BaseURL: "http://127.0.0.1:11434/v1"}}})
	g.Put(&Staged{Models: []Model{{Key: "sk-b"}}})
	if n := g.KeyCount(); n != 2 {
		t.Fatalf("keys %d", n)
	}
	time.Sleep(20 * time.Millisecond)
	if n := g.Sweep(); n != 2 {
		t.Fatalf("swept %d", n)
	}
	if n := g.KeyCount(); n != 0 {
		t.Fatalf("%d keys survived the sweep", n)
	}
	if g.Len() != 0 {
		t.Fatal("stages survived the sweep")
	}
	// Len sweeps too, so nothing waits for the timer to be dropped
	g.Put(&Staged{Models: []Model{{Key: "sk-c"}}})
	time.Sleep(20 * time.Millisecond)
	if g.Len() != 0 || g.KeyCount() != 0 {
		t.Fatalf("len %d keys %d", g.Len(), g.KeyCount())
	}
}

// Peek is the read that does not use an import up (POST /api/agent/models asks a service's models with
// the key the import staged); Take is still the confirmation, and an expired import answers neither
// and keeps no key in memory.
func TestStagePeekDoesNotUseUp(t *testing.T) {
	g := NewStageRegistry()
	id := g.Put(&Staged{Name: "x", Models: []Model{{BaseURL: "https://api.example.com/v1", Model: "m", Key: "sk-stage"}}})
	st, ok := g.Peek(id)
	if !ok || len(st.Models) != 1 || st.Models[0].Key != "sk-stage" {
		t.Fatalf("get: %+v %v", st, ok)
	}
	if _, ok := g.Peek(id); !ok {
		t.Fatal("the second read used the import up")
	}
	if g.Len() != 1 {
		t.Fatalf("reads changed the table: len %d", g.Len())
	}
	if _, ok := g.Take(id); !ok {
		t.Fatal("take after reads")
	}
	if _, ok := g.Peek(id); ok {
		t.Fatal("a used import is still readable")
	}
	if _, ok := g.Peek("nope"); ok {
		t.Fatal("an unknown id was readable")
	}

	old := StageTTL
	StageTTL = 10 * time.Millisecond
	t.Cleanup(func() { StageTTL = old })
	expired := g.Put(&Staged{Models: []Model{{Key: "sk-expired"}}})
	time.Sleep(20 * time.Millisecond)
	if _, ok := g.Peek(expired); ok {
		t.Fatal("an expired import is readable")
	}
	// the read drops it, key and all: nothing waits for the sweep timer
	if n := g.KeyCount(); n != 0 {
		t.Fatalf("an expired key stayed in memory: %d", n)
	}
}
