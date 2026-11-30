// Package audit is the append-only log of operations done through VPSGoGo's
// MCP server: who called which tool, on which server, when, and how it
// ended. See the audit bounded context in docs/SPEC.md §3.
package audit

import (
	"context"
	"errors"
	"time"
)

// Entry is one operation.
type Entry struct {
	ID       int64     // assigned by the store on Append; ignored on input
	Time     time.Time // UTC
	ServerID string    // empty when the call names no server or an unknown one
	Server   string    // the server's name at the time, or what the caller asked for
	Tool     string    // e.g. "server_facts"
	Args     string    // the call's arguments as JSON, already redacted by the caller
	Client   string    // the MCP client's name, e.g. "claude-code"
	Decision string    // "read-only"; for add_server "registered" or "refused"
	Error    string    // empty on success
	Bytes    int       // size of the result returned to the client
}

// Query selects entries for List.
type Query struct {
	ServerID string    // empty: all servers
	Since    time.Time // zero: from the start
	Limit    int       // <= 0 means 100; capped at 1000
}

// Log is the store. It is append-only.
type Log interface {
	Append(ctx context.Context, e Entry) (Entry, error) // returns e with ID set
	List(ctx context.Context, q Query) ([]Entry, error) // newest first
}

const (
	defaultLimit = 100
	maxLimit     = 1000
)

// normalize checks e and puts its time in the form both stores keep: UTC at
// millisecond precision, as the SQLite stores encode times.
func normalize(e Entry) (Entry, error) {
	if e.Tool == "" {
		return e, errors.New("audit: entry has no tool")
	}
	if e.Time.IsZero() {
		return e, errors.New("audit: entry has no time")
	}
	e.ID = 0
	e.Time = time.UnixMilli(e.Time.UnixMilli()).UTC()
	return e, nil
}

func limit(q Query) int {
	if q.Limit <= 0 {
		return defaultLimit
	}
	return min(q.Limit, maxLimit)
}
