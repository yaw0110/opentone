package agent

import (
	"fmt"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// Event types on the ndjson stream.
const (
	EvText       = "text"
	EvToolCall   = "tool_call"
	EvApproval   = "approval"
	EvToolResult = "tool_result"
	EvDone       = "done"
	EvError      = "error"
	// EvCompaction: earlier conversation was compacted (the chat shows a divider at this point).
	EvCompaction = "compaction"
	// EvRetry: the model request failed in passing and is tried again after DelayMs (D-40).
	EvRetry = "retry"
	// EvUser: a message the user sent while the turn ran was handed to the model (H1c); Text is
	// the message. The interface turns its 「待发送」 bar into a user bubble.
	EvUser = "user"
)

// Why a turn ended (Event.Reason on done and error; H1c).
const (
	ReasonCompleted = "completed" // the model answered
	ReasonLimit     = "limit"     // the step limits were used up; the wrap-up answer was the last
	ReasonTruncated = "truncated" // the last reply was cut off by the output limit
	ReasonCancelled = "cancelled" // the user stopped it
	ReasonFailed    = "failed"    // an error ended it
)

// Event is one ndjson line. Only the fields of its type are set.
type Event struct {
	Type      string           `json:"type"`
	Delta     string           `json:"delta,omitempty"`
	ID        string           `json:"id,omitempty"`
	Name      string           `json:"name,omitempty"`
	Arguments any              `json:"arguments,omitempty"`
	Risk      string           `json:"risk,omitempty"`
	Summary   string           `json:"summary,omitempty"`
	OK        *bool            `json:"ok,omitempty"`
	Result    any              `json:"result,omitempty"`
	Error     *tools.ToolError `json:"error,omitempty"`
	Usage     *provider.Usage  `json:"usage,omitempty"`
	// Notice on done: non-fatal issues during the turn (e.g. compaction could not complete).
	Notice string `json:"notice,omitempty"`
	// DurationMs on tool_result: how long the call took, approval wait included.
	DurationMs int64 `json:"durationMs,omitempty"`
	// Attempt / DelayMs on retry: which retry this is (1-based) and how long it waits.
	Attempt int    `json:"attempt,omitempty"`
	DelayMs int64  `json:"delayMs,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Hint    string `json:"hint,omitempty"`
	// Reason on done and error: one of the Reason constants.
	Reason string `json:"reason,omitempty"`
	// Text on user: the message handed to the model. On a terminal event with Next: the message
	// the next turn starts with. On a cancelled terminal event (no Next): the input that was still
	// waiting, given back so the client can put it into the input box.
	Text string `json:"text,omitempty"`
	// Next on a terminal event: input the user queued during the turn started a new turn of this
	// session already; GET …/events follows it.
	Next bool `json:"next,omitempty"`
}

// Terminal reports whether the event ends a turn.
func (e Event) Terminal() bool { return e.Type == EvDone || e.Type == EvError }

type pendingApproval struct {
	ev Event
	ch chan bool
}

// Turn is one running round of a session. Its events are kept in order so a
// reader that attaches late (or reconnects) can replay them.
type Turn struct {
	SessionID string
	cancel    func()

	mu       sync.Mutex
	events   []Event
	finished bool
	wake     chan struct{}
	pending  map[string]*pendingApproval
	order    []string
	doneCh   chan struct{}
	// downloaded: songs this turn's downloads queued (only the turn goroutine touches it).
	downloaded int
	// queued: what the user sent while this turn ran, merged into one text (H1c); noChain: the
	// session is being deleted, so nothing more is queued or started. Both under mu.
	queued  string
	noChain bool
}

func newTurn(sessionID string, cancel func()) *Turn {
	return &Turn{SessionID: sessionID, cancel: cancel, wake: make(chan struct{}),
		pending: map[string]*pendingApproval{}, doneCh: make(chan struct{})}
}

func (t *Turn) emit(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	t.events = append(t.events, e)
	if e.Terminal() {
		t.finished = true
	}
	close(t.wake)
	t.wake = make(chan struct{})
}

// Since returns events from index i, whether the turn has ended, and a channel
// closed on the next event.
func (t *Turn) Since(i int) ([]Event, bool, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []Event
	if i < len(t.events) {
		out = append(out, t.events[i:]...)
	}
	return out, t.finished, t.wake
}

// Done is closed when the turn's goroutine has exited (everything is stored).
func (t *Turn) Done() <-chan struct{} { return t.doneCh }

func (t *Turn) addPending(ev Event) chan bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	ch := make(chan bool, 1)
	t.pending[ev.ID] = &pendingApproval{ev: ev, ch: ch}
	t.order = append(t.order, ev.ID)
	return ch
}

func (t *Turn) dropPending(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.pending, id)
	for i, x := range t.order {
		if x == id {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
}

// Pending lists approval events still waiting for an answer.
func (t *Turn) Pending() []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []Event{}
	for _, id := range t.order {
		out = append(out, t.pending[id].ev)
	}
	return out
}

func (t *Turn) answer(id string, allow bool) bool {
	t.mu.Lock()
	p := t.pending[id]
	t.mu.Unlock()
	if p == nil {
		return false
	}
	select {
	case p.ch <- allow:
	default: // already answered
	}
	return true
}

// retryEvent tells the interface a model request is tried again (D-40).
func retryEvent(me *provider.Error, delay time.Duration, attempt, of int) Event {
	secs := int((delay + time.Second - 1) / time.Second)
	return Event{Type: EvRetry, Code: me.Code, Attempt: attempt, DelayMs: delay.Milliseconds(),
		Message: fmt.Sprintf("%s，%d 秒后自动重试（%d/%d）", me.Message, secs, attempt, of)}
}

// enqueue adds user input to the turn's queue (one text per session, lines joined by a newline)
// and returns the merged text. False when the session is being deleted.
func (t *Turn) enqueue(text string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.noChain {
		return "", false
	}
	if t.queued == "" {
		t.queued = text
	} else {
		t.queued += "\n" + text
	}
	return t.queued, true
}

// takeQueued empties the queue and returns what was in it.
func (t *Turn) takeQueued() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	q := t.queued
	t.queued = ""
	return q
}

// Queued is the user input waiting for the model's next step, or "".
func (t *Turn) Queued() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.queued
}

// stopChaining drops the queue and refuses more: the session is going away.
func (t *Turn) stopChaining() {
	t.mu.Lock()
	t.queued, t.noChain = "", true
	t.mu.Unlock()
}
