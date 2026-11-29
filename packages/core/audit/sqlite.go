package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

var _ Log = (*SQLite)(nil)

// SQLite is the Log the desktop app uses. It shares a file with fleet.SQLite
// and the renewal store.
type SQLite struct {
	db *sqlite.DB
}

const schema = `CREATE TABLE IF NOT EXISTS audit_log (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	time      INTEGER NOT NULL,
	server_id TEXT NOT NULL,
	server    TEXT NOT NULL,
	tool      TEXT NOT NULL,
	args      TEXT NOT NULL,
	client    TEXT NOT NULL,
	decision  TEXT NOT NULL,
	error     TEXT NOT NULL,
	bytes     INTEGER NOT NULL
)`

// OpenSQLite opens (and creates if needed) the audit table in the database
// at path.
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		return nil, fmt.Errorf("audit: open %s: %w", path, err)
	}
	if _, err := db.Execute(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("audit: migrate: %w", err)
	}
	return &SQLite{db: db}, nil
}

func (r *SQLite) Close() error { return r.db.Close() }

func (r *SQLite) Append(ctx context.Context, e Entry) (Entry, error) {
	e, err := normalize(e)
	if err != nil {
		return e, err
	}
	res, err := r.db.Execute(ctx,
		`INSERT INTO audit_log (time, server_id, server, tool, args, client, decision, error, bytes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Time.UnixMilli(), e.ServerID, e.Server, e.Tool, e.Args, e.Client, e.Decision, e.Error, e.Bytes)
	if err != nil {
		return e, err
	}
	e.ID = res.LastInsertID
	return e, nil
}

const columns = `id, time, server_id, server, tool, args, client, decision, error, bytes`

func (r *SQLite) List(ctx context.Context, q Query) ([]Entry, error) {
	sql := `SELECT ` + columns + ` FROM audit_log WHERE 1`
	var args []any
	if q.ServerID != "" {
		sql += ` AND server_id = ?`
		args = append(args, q.ServerID)
	}
	if !q.Since.IsZero() {
		sql += ` AND time >= ?`
		args = append(args, q.Since.UnixMilli())
	}
	sql += ` ORDER BY time DESC, id DESC LIMIT ?`
	args = append(args, limit(q))
	rows, err := r.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows.Values))
	for _, v := range rows.Values {
		e, err := scan(v)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func scan(v []any) (Entry, error) {
	if len(v) != 10 {
		return Entry{}, fmt.Errorf("audit: row has %d columns", len(v))
	}
	str := func(i int) string { s, _ := v[i].(string); return s }
	num := func(i int) int64 { n, _ := v[i].(int64); return n }
	return Entry{
		ID:       num(0),
		Time:     time.UnixMilli(num(1)).UTC(),
		ServerID: str(2),
		Server:   str(3),
		Tool:     str(4),
		Args:     str(5),
		Client:   str(6),
		Decision: str(7),
		Error:    str(8),
		Bytes:    int(num(9)),
	}, nil
}
