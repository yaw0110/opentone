package setup

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// StageTTL is how long an inspected import waits for the user to confirm it (the same 10 minutes a
// plugin check waits, plugin.StageTTL).
var StageTTL = 10 * time.Minute

// SweepEvery is how often the sidecar clears out expired imports on its own (api.Server.startBackground).
// The table also prunes on every use, so this only matters when nothing happens for a while: a key
// nobody confirmed must not sit in memory just because no new import came in.
const SweepEvery = time.Minute

// Staged is one recognised input kept for the confirmation step: what it contained, the plugins whose
// checks are still in the plugin manager's stage table (by their id), and the model services with their
// keys. It is used up by the first confirmation: Apply takes it out, so a second one is refused.
type Staged struct {
	ID        string
	Name      string
	Plugins   []PluginItem // texts only; the checked previews come from the plugin manager
	Pending   []Pending    // links to download before they can be checked
	Models    []Model      // with keys; never serialised (Model keeps the key out of JSON)
	Skipped   []Skipped
	ExpiresAt time.Time
	// Batch is the plugin manager's batch whose stages this import has (Manager.InspectBatch): apply
	// may only install those, never a stage of another check. Stages is how many of them there are.
	Batch  string
	Stages int
}

// StageRegistry is the in-memory table of staged imports. It holds keys, so nothing here writes to
// disk or to the log.
type StageRegistry struct {
	mu     sync.Mutex
	stages map[string]*Staged
}

// NewStageRegistry builds an empty table.
func NewStageRegistry() *StageRegistry { return &StageRegistry{stages: map[string]*Staged{}} }

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Put keeps st for StageTTL (dropping expired ones) and returns its id.
func (g *StageRegistry) Put(st *Staged) string {
	st.ID, st.ExpiresAt = randomID(), time.Now().Add(StageTTL)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked()
	g.stages[st.ID] = st
	return st.ID
}

// Take removes and returns a staged import: the confirmation uses it up. An expired one is dropped.
func (g *StageRegistry) Take(id string) (*Staged, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.stages[id]
	if ok {
		delete(g.stages, id)
	}
	if !ok || time.Now().After(st.ExpiresAt) {
		return nil, false
	}
	return st, true
}

// Peek returns a staged import without using it up (the confirmation's 「测试」 reads one of its
// services, and the user still confirms or cancels afterwards). An expired one is dropped.
func (g *StageRegistry) Peek(id string) (*Staged, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.stages[id]
	if !ok {
		return nil, false
	}
	if time.Now().After(st.ExpiresAt) {
		delete(g.stages, id)
		return nil, false
	}
	return st, true
}

// Sweep drops everything that expired (with its keys) and returns how many went. The sidecar calls it
// on a timer; every Put and Len does the same.
func (g *StageRegistry) Sweep() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pruneLocked()
}

// pruneLocked drops everything that expired (with its keys).
func (g *StageRegistry) pruneLocked() int {
	now := time.Now()
	n := 0
	for id, st := range g.stages {
		if now.After(st.ExpiresAt) {
			delete(g.stages, id)
			n++
		}
	}
	return n
}

// Len is how many imports are staged (tests).
func (g *StageRegistry) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked()
	return len(g.stages)
}

// KeyCount is how many keys are in memory right now, expired ones included (tests: an expired import
// must not keep its key).
func (g *StageRegistry) KeyCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, st := range g.stages {
		for _, m := range st.Models {
			if m.Key != "" {
				n++
			}
		}
	}
	return n
}
