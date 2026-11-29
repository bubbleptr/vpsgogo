package audit

import (
	"context"
	"slices"
	"sync"
)

var _ Log = (*Memory)(nil)

// Memory is a Log held in memory, for tests. It is safe for concurrent use.
type Memory struct {
	mu      sync.Mutex
	entries []Entry // in Append order
}

func NewMemory() *Memory { return &Memory{} }

func (m *Memory) Append(_ context.Context, e Entry) (Entry, error) {
	e, err := normalize(e)
	if err != nil {
		return e, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = int64(len(m.entries)) + 1
	m.entries = append(m.entries, e)
	return e, nil
}

func (m *Memory) List(_ context.Context, q Query) ([]Entry, error) {
	since := q.Since.UnixMilli()
	m.mu.Lock()
	out := make([]Entry, 0, len(m.entries))
	for _, e := range m.entries {
		if (q.ServerID == "" || e.ServerID == q.ServerID) && (q.Since.IsZero() || e.Time.UnixMilli() >= since) {
			out = append(out, e)
		}
	}
	m.mu.Unlock()
	// Newest first; entries logged in the same millisecond, latest first.
	slices.SortFunc(out, func(a, b Entry) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return int(b.ID - a.ID)
	})
	return out[:min(len(out), limit(q))], nil
}
