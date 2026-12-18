package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Idempotency for the tools that change something (D-50). An external client that
// retries a call it did not hear back from ("ui_timeout", a dropped connection)
// puts the same idempotency_key in the arguments. For KeyWindow the caller, the
// tool and the key name one operation: the first result is stored and every repeat
// in that window gets it back with replayed: true, without running the tool again.
//
// Only the first outcome is stored — failures included: the first call may well
// have run its side effect before failing, and running it again is exactly what
// this is meant to stop. A caller that wants a real retry uses a new key. The
// exception is an outcome where nothing ran — the user declined in the window or
// there was no window (notRun): it is not kept, so asking again asks the user again.
//
// A key also remembers a fingerprint of the arguments it was first used with. The
// same key with different arguments is not a retry but a mistake (a model copying
// last call's key onto a new one), and answering it with the first result would
// drop the second call silently; it is idempotency_conflict instead. Only the hash
// is kept: the arguments carry the user's own words (playlist names, searches).
const (
	idemKeyArg  = "idempotency_key"
	idemKeyMax  = 64
	IdemMaxKeys = 1024
)

// KeyWindow is how long a key is remembered. Long enough to cover a user seeing a
// timeout and asking the agent to try again; short enough that a reused key from
// a much later session is not mistaken for a replay.
const KeyWindow = 10 * time.Minute

// replayKey names one operation. Caller is which source, tool is its name, key is
// the caller's idempotency_key.
type replayKey struct {
	src  Source
	tool string
	key  string
}

type replayCall struct {
	done     chan struct{} // closed when res is set
	res      any
	err      *ToolError // the first outcome, when the tool failed
	fp       string     // hash of the arguments the key was first used with
	at       time.Time  // when the first result was stored; zero while running
	inflight atomic.Bool
}

// Replays remembers first results by (source, tool, key) for KeyWindow.
type Replays struct {
	mu    sync.Mutex
	calls map[replayKey]*replayCall
	order []replayKey // insertion order, oldest first, for the size cap
	now   func() time.Time
}

func NewReplays(now func() time.Time) *Replays {
	if now == nil {
		now = time.Now
	}
	return &Replays{calls: map[replayKey]*replayCall{}, now: now}
}

// Do runs fn once per key in the window. A repeat gets the first outcome without
// calling fn (keyCheck checks the key again first); while the first call is still
// running, a repeat waits for it and shares its outcome. fp is the fingerprint of
// the arguments (argFingerprint): a repeat that carries different arguments is
// refused with idempotency_conflict and changes nothing, so the first result is
// still there for a retry that matches it again.
func (r *Replays) Do(src Source, tool, key, fp string, keyCheck func() *ToolError,
	fn func() (any, *ToolError)) (any, *ToolError) {
	if r == nil || key == "" {
		return fn()
	}
	k := replayKey{src: src, tool: tool, key: key}
	r.mu.Lock()
	r.purge(r.now())
	c, ok := r.calls[k]
	if ok && c.fp != fp {
		r.mu.Unlock()
		return nil, conflictError(tool)
	}
	r.mu.Unlock()
	if ok {
		if terr := keyCheck(); terr != nil {
			return nil, terr
		}
		<-c.done
		if c.err != nil {
			return nil, c.err // the first outcome was a failure; it is the answer
		}
		return replayOf(c.res), nil
	}
	// fp is set before the lock is released: a repeat racing this one sees the
	// arguments of the call it is joining, not an empty fingerprint.
	c = &replayCall{done: make(chan struct{}), fp: fp}
	c.inflight.Store(true)
	r.mu.Lock()
	if prev, racing := r.calls[k]; racing {
		// Another call filed this key while the lock was open. It had the same
		// fingerprint a moment ago; take its outcome after all rather than file
		// two calls under one key.
		r.mu.Unlock()
		c.inflight.Store(false)
		if prev.fp != fp {
			return nil, conflictError(tool)
		}
		<-prev.done
		if prev.err != nil {
			return nil, prev.err
		}
		return replayOf(prev.res), nil
	}
	r.calls[k] = c
	r.order = append(r.order, k)
	r.evict()
	r.mu.Unlock()

	// Every outcome of a call that ran is kept — failures too: the first call may
	// have done its side effect before failing, and doing it again is what this is
	// for. Calls refused before the tool ran never get here (the registry checks
	// arguments and the key before Do).
	res, err := fn()
	r.mu.Lock()
	c.res, c.err = res, err
	c.at = r.now()
	close(c.done)
	if notRun(err) && r.calls[k] == c {
		// The user said no in the window, or there was no window: nothing ran, so
		// there is nothing to protect from running twice. Forgetting it lets the
		// user change their mind — asking again asks again — instead of every later
		// identical request in the conversation being answered "declined" for
		// KeyWindow. Calls already waiting on this one still share its outcome.
		delete(r.calls, k)
		for i, o := range r.order {
			if o == k {
				r.order = append(r.order[:i], r.order[i+1:]...)
				break
			}
		}
	}
	r.mu.Unlock()
	c.inflight.Store(false)
	return res, err
}

// notRun is an outcome where the tool certainly did not do its side effect: the
// user declined in the window (rejected) or no window was there to run it.
func notRun(err *ToolError) bool {
	return err != nil && (err.Code == CodeRejected || err.Code == CodeUIOffline)
}

// InFlight reports whether the call filed under (source, tool, key) is still
// running, with a check the caller can keep asking. A tool about to send a window
// command looks this up by its own key and puts a still-running first call's
// command ahead of the repeat: a first call waiting on the window has its key
// filed, so a repeat that arrives once KeyWindow has passed (the key purged, the
// first still waiting) waits for that command instead of sending a second (D-50).
func (r *Replays) InFlight(src Source, tool, key string) (func() bool, bool) {
	if r == nil || key == "" {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.calls[replayKey{src: src, tool: tool, key: key}]
	if c == nil {
		return nil, false
	}
	return c.inflight.Load, true
}

type inflightKey struct{}

func withInFlight(ctx context.Context, inflight func() bool) context.Context {
	return context.WithValue(ctx, inflightKey{}, inflight)
}

// InFlightFrom returns the check Registry.Invoke put in ctx for a keyed call.
func InFlightFrom(ctx context.Context) (func() bool, bool) {
	f, ok := ctx.Value(inflightKey{}).(func() bool)
	return f, ok
}

// replayOf marks the first result as a replay. Results other than an object (a
// string, a list) are wrapped so the mark is never lost.
func replayOf(res any) any {
	switch v := res.(type) {
	case nil:
		return map[string]any{"replayed": true}
	case map[string]any:
		out := make(map[string]any, len(v)+1)
		for k, val := range v {
			out[k] = val
		}
		out["replayed"] = true
		return out
	}
	if s, ok := res.(Shown); ok {
		// The UI half is a suggestion drawer: keep it for the conversation, marked.
		return Shown{Model: replayOf(s.Model), UI: replayOf(s.UI)}
	}
	// Anything else: go through JSON for what a model sees, so the copy is not
	// shared with the stored result.
	raw, err := json.Marshal(ForModel(res))
	if err != nil {
		return map[string]any{"replayed": true}
	}
	var v any
	if json.Unmarshal(raw, &v) == nil {
		if obj, ok := v.(map[string]any); ok {
			obj["replayed"] = true
			return obj
		}
		return map[string]any{"replayed": true, "result": v}
	}
	return map[string]any{"replayed": true, "result": json.RawMessage(raw)}
}

// argFingerprint hashes the arguments of a keyed call, as the idempotency store
// remembers them. Semantic, not byte order: object keys are sorted ({"a":1,"b":2}
// and {"b":2,"a":1} are the same call — a client may serialize them either way)
// while array order is kept (a list of songs in another order is another call).
// Numbers compare by value (1, 1.0 and json.Number("1") are one number), so a
// value that went through this process's JSON does not look new. Strings compare
// exactly: a blank optional string stays as the caller sent it, since tools
// already treat the blank and the missing as the same.
//
// An encoding/json round trip does the whole job — object keys are written sorted,
// arrays in order, and a stray int, map[string]string or []string from a caller
// that did not go through JSON lands in the same form. It has to stay canonical:
// changing it would make a retry of a call made by an older build look like a
// conflict.
func argFingerprint(args map[string]any) string {
	if args == nil {
		args = map[string]any{} // no arguments and an empty object are one call
	}
	raw, err := json.Marshal(args)
	if err != nil {
		// A value JSON cannot write cannot be fingerprinted; no replay is safe for
		// it, so it never matches a stored fingerprint.
		return "unhashable:" + fmt.Sprint(len(args))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// conflictError refuses a repeat of a key that carries different arguments (D-50).
// It names no argument: the hint is what the model needs to move on.
func conflictError(tool string) *ToolError {
	return New(CodeIdemConflict,
		fmt.Sprintf("这个 idempotency_key 上一次调用 %s 时用的参数不同，这次没有执行", tool),
		"同一个 key 只用于重试同一次操作。换一个新的 key 重新调用；如果是重试上一次的操作，参数要和上次完全相同")
}

// purge drops expired keys. Callers hold r.mu.
func (r *Replays) purge(now time.Time) {
	cut := now.Add(-KeyWindow)
	keep := r.order[:0]
	for _, k := range r.order {
		c := r.calls[k]
		if c != nil && (!finished(c) || c.at.After(cut)) {
			keep = append(keep, k)
			continue
		}
		delete(r.calls, k)
	}
	r.order = append([]replayKey(nil), keep...)
}

// evict keeps the table bounded when many keys come in within the window.
// Callers hold r.mu.
func (r *Replays) evict() {
	for len(r.calls) > IdemMaxKeys && len(r.order) > 0 {
		k := r.order[0]
		r.order = r.order[1:]
		if c := r.calls[k]; c != nil && !finished(c) {
			// Still running: keep it, it holds a waiting caller.
			r.order = append(r.order, k)
			// Nothing else evictable means the table is all in flight; stop.
			if allInFlight(r) {
				return
			}
			continue
		}
		delete(r.calls, k)
	}
}

func allInFlight(r *Replays) bool {
	for _, k := range r.order {
		if c := r.calls[k]; c != nil && finished(c) {
			return false
		}
	}
	return true
}

func finished(c *replayCall) bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Len is how many keys are remembered; for tests.
func (r *Replays) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

type replayKeyCtxKey struct{}

// WithReplayKey lets a window command carry the caller's idempotency_key, so a
// side effect the window performs on a replayed result is not done twice either.
func WithReplayKey(ctx context.Context, key string) context.Context {
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, replayKeyCtxKey{}, key)
}

// ReplayKeyFrom returns the key WithReplayKey put in ctx.
func ReplayKeyFrom(ctx context.Context) (string, bool) {
	k, ok := ctx.Value(replayKeyCtxKey{}).(string)
	return k, ok
}
