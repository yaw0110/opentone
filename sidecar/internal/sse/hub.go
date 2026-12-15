package sse

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Event is one server-sent event. Downloads use "task" and "removed";
// the agent channel uses "command".
type Event struct {
	Name string
	Data []byte
}

// Hub broadcasts events to SSE subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
}

// Subscriber receives events on C. Lost reports (and clears) whether it fell so far behind
// that events were dropped; its view of the tasks is then stale and needs a fresh snapshot.
type Subscriber struct {
	C    chan Event
	lost atomic.Bool
}

func (s *Subscriber) Lost() bool { return s.lost.Swap(false) }

func NewHub() *Hub { return &Hub{subs: make(map[*Subscriber]struct{})} }

func (h *Hub) Subscribe() *Subscriber {
	s := &Subscriber{C: make(chan Event, 64)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *Hub) Unsubscribe(s *Subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// Subscribers is the number of current listeners. Agent commands refuse to
// dispatch when this is zero.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Publish sends v to every subscriber. One that is 64 events behind misses it and is flagged.
func (h *Hub) Publish(name string, v any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) == 0 {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	for s := range h.subs {
		select {
		case s.C <- Event{name, data}:
		default:
			s.lost.Store(true)
		}
	}
}

// ServeSSE streams events until the client disconnects: first "snapshot" (the state after
// subscribing, so nothing published in between is lost), then live events, with a keepalive
// comment every 15s. A client that missed events gets a new snapshot, so it always converges.
func ServeSSE(w http.ResponseWriter, r *http.Request, h *Hub, snapshot func() any) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "sse unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	flusher.Flush() // headers out now: the client's connect must not wait for the first event
	send := func(name string, data []byte) {
		_, _ = w.Write([]byte("event: " + name + "\ndata: "))
		_, _ = w.Write(data)
		_, _ = w.Write([]byte("\n\n"))
		flusher.Flush()
	}
	sendSnapshot := func() {
		if data, err := json.Marshal(snapshot()); err == nil {
			send("snapshot", data)
		}
	}
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)
	sendSnapshot()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			_, _ = w.Write([]byte(": keepalive\n\n"))
			flusher.Flush()
		case ev := <-sub.C:
			send(ev.Name, ev.Data)
			if len(sub.C) == 0 && sub.Lost() { // caught up after dropping events
				sendSnapshot()
			}
		}
	}
}
