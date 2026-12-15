package store

import "database/sql"

// Who changed a row. Assistant edits carry the session id instead; external agents carry
// mcp:<client> and the command line cli (see api.actorOf).
const (
	ActorUser   = "user"
	ActorSystem = "system"
	ActorCLI    = "cli"
)

// execer is *sql.DB or *sql.Tx.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// softDelete marks the live rows of table matching `where` as deleted by `by`. This is the only
// way business rows leave a reader's sight: no business table is physically deleted from
// (source_maps and the internal kv table are the exceptions, see the guard test).
func softDelete(db execer, table, where, by string, args ...any) error {
	_, err := softDeleteN(db, table, where, by, args...)
	return err
}

// softDeleteN is softDelete that also reports how many live rows it hit.
func softDeleteN(db execer, table, where, by string, args ...any) (int64, error) {
	now := nowMs()
	all := append([]any{now, by, now, by}, args...)
	res, err := db.Exec(`UPDATE `+table+` SET deleted_at = ?, deleted_by = ?, updated_at = ?, updated_by = ?
		WHERE deleted_at IS NULL AND (`+where+`)`, all...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
