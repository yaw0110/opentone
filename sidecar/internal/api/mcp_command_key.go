package api

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// commandGrace is how long a finished command's answer is kept for a repeat. It has
// to outlast what a client does between its first call returning and its retry
// arriving — a model turn, a backoff — or the retry would publish the command
// again and a slow window could run it twice. That is KeyWindow, the same window
// the result itself is kept for (D-50); the table stays bounded by commandMax.
var commandGrace = tools.KeyWindow

const commandMax = 1024

// A window command running under an idempotency_key (D-50). A key can reach
// dispatchToUI twice — two requests racing, or the same request again after the
// argument check spent the window that would have replayed it at the tool level.
// The second call does not publish a second command: it waits for the first and
// takes its answer. Different arguments under one key are different commands
// (the in-app conversation can run two player.play calls under one model-supplied
// key), so the name includes them.
type command struct {
	name string
	done chan struct{} // closed when the window answered or the call gave up
	ack  agentAck
	seen bool // the window answered (rather than timing out)
	// waiters is how many calls are on this command now, its starter included. The
	// entry stays until commandGrace after the window answered, then a repeat
	// starts a new command.
	waiters int
	at      time.Time // when the window answered; zero for a timeout
}

// commandKey names a command by idempotency_key, op and arguments. The hash never
// leaves the process; it only has to keep commands apart within one.
func commandKey(key, op string, args any) string {
	raw, _ := json.Marshal(args)
	sum := sha256.Sum256(raw)
	return key + "\x00" + op + "\x00" + string(sum[:])
}

// commandJoin returns a running or just-finished command to wait on, or nil to
// start one. Finished commands are forgotten here once their grace has passed,
// and the table is cut back to commandMax on every join.
func (s *Server) commandJoin(cmdID string) *command {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, cm := range s.commands {
		if cm.waiters <= 0 && !cm.at.IsZero() && time.Since(cm.at) > commandGrace {
			delete(s.commands, k)
		}
	}
	cm := s.commands[cmdID]
	if cm == nil {
		return nil
	}
	if cm.waiters <= 0 && !cm.at.IsZero() && time.Since(cm.at) > commandGrace {
		delete(s.commands, cmdID) // timed out and long gone
		return nil
	}
	cm.waiters++
	return cm
}

// commandStart files a new command under the key and publishes it. Callers hold
// s.mu.
func (s *Server) commandStart(cmdID string) *command {
	if s.commands == nil {
		s.commands = map[string]*command{}
	}
	cm := &command{name: cmdID, done: make(chan struct{}), waiters: 1}
	s.commands[cmdID] = cm
	// The cap: drop the oldest finished entries. Anything still running stays.
	for len(s.commands) > commandMax {
		oldest, oldestName := (*command)(nil), ""
		for k, c := range s.commands {
			if c.waiters > 0 {
				continue
			}
			if oldest == nil || c.at.Before(oldest.at) {
				oldest, oldestName = c, k
			}
		}
		if oldest == nil {
			return cm // every entry is in flight; nothing to drop
		}
		delete(s.commands, oldestName)
	}
	return cm
}

// commandEnd finishes a command and answers everyone waiting on it. Callers hold
// s.mu.
func (s *Server) commandEnd(cm *command, ack agentAck, ok bool) {
	cm.ack, cm.seen = ack, ok
	cm.at = time.Now()
	close(cm.done)
}

// commandLeave is called by every call that joined or started cm, once it has its
// answer (or gave up waiting). The last one out drops the entry, so a repeat after
// that starts a new command.
func (s *Server) commandLeave(cm *command) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commandLeaveLocked(cm)
}

// commandLeaveLocked is commandLeave for a caller that holds s.mu.
func (s *Server) commandLeaveLocked(cm *command) {
	if cm.waiters > 0 {
		cm.waiters--
	}
	if !cm.seen && cm.waiters == 0 && s.commands[cm.name] == cm {
		delete(s.commands, cm.name) // a timeout: a repeat may run it again
	}
}
