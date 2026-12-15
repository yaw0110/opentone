package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// AgentSession is one in-app agent conversation. Times are unix milliseconds.
type AgentSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// AgentMessage is one stored message. Payload is opaque JSON owned by the agent package.
type AgentMessage struct {
	Seq       int             `json:"seq"`
	Role      string          `json:"role"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt int64           `json:"createdAt"`
	// CreatedBy is "user" for what the user typed, otherwise the session id.
	CreatedBy string `json:"createdBy,omitempty"`
}

func nowMs() int64 { return time.Now().UnixMilli() }

func (s *DB) CreateAgentSession(id, title string) (AgentSession, error) {
	now := nowMs()
	_, err := s.db.Exec(`INSERT INTO agent_sessions (id, title, created_at, updated_at, created_by, updated_by) VALUES (?, ?, ?, ?, ?, ?)`,
		id, title, now, now, ActorUser, ActorUser)
	return AgentSession{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}, err
}

// AgentSessions lists sessions, most recently updated first.
func (s *DB) AgentSessions() ([]AgentSession, error) {
	rows, err := s.db.Query(`SELECT id, title, created_at, updated_at FROM agent_sessions WHERE deleted_at IS NULL ORDER BY updated_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSession{}
	for rows.Next() {
		var a AgentSession
		if err := rows.Scan(&a.ID, &a.Title, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AgentSession returns nil when there is no such session.
func (s *DB) AgentSession(id string) (*AgentSession, error) {
	var a AgentSession
	err := s.db.QueryRow(`SELECT id, title, created_at, updated_at FROM agent_sessions WHERE id = ? AND deleted_at IS NULL`, id).
		Scan(&a.ID, &a.Title, &a.CreatedAt, &a.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// RenameAgentSession reports false when the session does not exist.
func (s *DB) RenameAgentSession(id, title string) (bool, error) {
	res, err := s.db.Exec(`UPDATE agent_sessions SET title = ?, updated_at = ?, updated_by = ? WHERE id = ? AND deleted_at IS NULL`,
		title, nowMs(), ActorUser, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetAgentTitleIfEmpty sets the title only while it is still empty.
func (s *DB) SetAgentTitleIfEmpty(id, title string) error {
	_, err := s.db.Exec(`UPDATE agent_sessions SET title = ? WHERE id = ? AND title = '' AND deleted_at IS NULL`, title, id)
	return err
}

// DeleteAgentSession soft-deletes the session and its messages (same deleted_at); false when absent.
func (s *DB) DeleteAgentSession(id string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := nowMs()
	res, err := tx.Exec(`UPDATE agent_sessions SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE id = ? AND deleted_at IS NULL`, now, ActorUser, now, ActorUser, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if _, err := tx.Exec(`UPDATE agent_messages SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE session_id = ? AND deleted_at IS NULL`, now, ActorUser, now, ActorUser, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// AppendAgentMessage adds a message at the end and touches the session.
func (s *DB) AppendAgentMessage(sessionID, role string, payload []byte) (AgentMessage, error) {
	now := nowMs()
	tx, err := s.db.Begin()
	if err != nil {
		return AgentMessage{}, err
	}
	defer tx.Rollback()
	var seq int
	// seq counts every row, deleted ones included, so (session_id, seq) never repeats.
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM agent_messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return AgentMessage{}, err
	}
	// What the user typed is the user's; everything the assistant wrote or ran belongs to its session.
	by := sessionID
	if role == "user" {
		by = ActorUser
	}
	if _, err := tx.Exec(`INSERT INTO agent_messages (session_id, seq, role, payload, created_at, created_by, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, seq, role, string(payload), now, by, now, by); err != nil {
		return AgentMessage{}, err
	}
	if _, err := tx.Exec(`UPDATE agent_sessions SET updated_at = ? WHERE id = ? AND deleted_at IS NULL`, now, sessionID); err != nil {
		return AgentMessage{}, err
	}
	return AgentMessage{Seq: seq, Role: role, Payload: payload, CreatedAt: now}, tx.Commit()
}

// AgentMessages returns a session's messages in order.
func (s *DB) AgentMessages(sessionID string) ([]AgentMessage, error) {
	rows, err := s.db.Query(`SELECT seq, role, payload, created_at, created_by FROM agent_messages WHERE session_id = ? AND deleted_at IS NULL ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentMessage{}
	for rows.Next() {
		var m AgentMessage
		var p string
		if err := rows.Scan(&m.Seq, &m.Role, &p, &m.CreatedAt, &m.CreatedBy); err != nil {
			return nil, err
		}
		m.Payload = json.RawMessage(p)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AgentSessionFilter narrows FindAgentSessions. Every field is optional.
type AgentSessionFilter struct {
	// Terms must each appear (case-insensitively for ASCII) in the title or in the stored text of one
	// user or assistant message. The match on a message is made on its raw JSON, so callers still check
	// the decoded text; this only keeps the candidates short.
	Terms []string
	// SinceMs keeps sessions last updated at or after this unix millisecond time.
	SinceMs int64
	// ExcludeID leaves one session out (the one asking).
	ExcludeID string
	// Limit caps the rows; 0 means 200.
	Limit int
}

// likeEscape makes s safe inside LIKE ... ESCAPE '\'.
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// FindAgentSessions lists live sessions (never soft-deleted ones), most recently updated first.
func (s *DB) FindAgentSessions(f AgentSessionFilter) ([]AgentSession, error) {
	q := `SELECT id, title, created_at, updated_at FROM agent_sessions s WHERE deleted_at IS NULL`
	var args []any
	if f.ExcludeID != "" {
		q += ` AND id != ?`
		args = append(args, f.ExcludeID)
	}
	if f.SinceMs > 0 {
		q += ` AND updated_at >= ?`
		args = append(args, f.SinceMs)
	}
	for _, t := range f.Terms {
		like := "%" + likeEscape(t) + "%"
		q += ` AND (title LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM agent_messages m WHERE m.session_id = s.id
			AND m.deleted_at IS NULL AND m.role IN ('user', 'assistant') AND m.payload LIKE ? ESCAPE '\'))`
		args = append(args, like, like)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	q += ` ORDER BY updated_at DESC, rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSession{}
	for rows.Next() {
		var a AgentSession
		if err := rows.Scan(&a.ID, &a.Title, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AgentMessagesFrom returns up to limit live messages of a session whose seq is at least fromSeq, in
// order (limit <= 0: all of them).
func (s *DB) AgentMessagesFrom(sessionID string, fromSeq, limit int) ([]AgentMessage, error) {
	q := `SELECT seq, role, payload, created_at, created_by FROM agent_messages
		WHERE session_id = ? AND deleted_at IS NULL AND seq >= ? ORDER BY seq`
	args := []any{sessionID, fromSeq}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return s.queryAgentMessages(q, args...)
}

// AgentTextMessages returns a session's user and assistant messages in order (limit <= 0: all).
func (s *DB) AgentTextMessages(sessionID string, limit int) ([]AgentMessage, error) {
	q := `SELECT seq, role, payload, created_at, created_by FROM agent_messages
		WHERE session_id = ? AND deleted_at IS NULL AND role IN ('user', 'assistant') ORDER BY seq`
	args := []any{sessionID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return s.queryAgentMessages(q, args...)
}

// AgentMessageCount is how many live messages a session has.
func (s *DB) AgentMessageCount(sessionID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM agent_messages WHERE session_id = ? AND deleted_at IS NULL`, sessionID).Scan(&n)
	return n, err
}

func (s *DB) queryAgentMessages(q string, args ...any) ([]AgentMessage, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentMessage{}
	for rows.Next() {
		var m AgentMessage
		var p string
		if err := rows.Scan(&m.Seq, &m.Role, &p, &m.CreatedAt, &m.CreatedBy); err != nil {
			return nil, err
		}
		m.Payload = json.RawMessage(p)
		out = append(out, m)
	}
	return out, rows.Err()
}
