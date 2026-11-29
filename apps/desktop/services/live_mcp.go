package services

import (
	"context"
	"sync"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/bubbleptr/vpsgogo/packages/core/ops"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
)

// mcpHost is the MCP server while it is on.
type mcpHost struct {
	mu   sync.Mutex
	host *mcpserver.Host
}

var _ mcpserver.Source = (*Live)(nil)

// applyMCP starts or stops the MCP server to match the user's setting. It
// does nothing when the server is already so, or when the app was opened
// without a socket path (tests).
func (l *Live) applyMCP(on bool) error {
	if l.mcpSocket == "" {
		return nil
	}
	l.mcp.mu.Lock()
	defer l.mcp.mu.Unlock()
	switch {
	case on && l.mcp.host == nil:
		srv := mcpserver.New(mcpserver.Options{Source: l, Audit: l.audit, Version: l.version})
		h, err := mcpserver.Listen(l.mcpSocket, srv)
		if err != nil {
			return err
		}
		l.mcp.host = h
	case !on && l.mcp.host != nil:
		err := l.mcp.host.Close()
		l.mcp.host = nil
		return err
	}
	return nil
}

// Facts runs ops.FactsScript on the server as gogo.
func (l *Live) Facts(ctx context.Context, id string) (ops.Facts, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, historyTimeout)
		defer cancel()
	}
	c, err := l.connect(ctx, id)
	if err != nil {
		return ops.Facts{}, err
	}
	defer c.Close()
	return ops.CollectFacts(ctx, c)
}

// Secrets are the channels' tokens, passwords and URLs, which may hold
// tokens too.
func (l *Live) Secrets(context.Context) ([]string, error) {
	chans, err := l.channels()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ch := range chans {
		out = append(out, ch.Token, ch.Password)
		if ch.Type == "webhook" || ch.Type == "ntfy" {
			out = append(out, ch.URL)
		}
	}
	return out, nil
}

// Today is the date in the user's timezone, or the system's.
func (l *Live) Today() renewal.Date {
	now := time.Now()
	if st, err := l.storedSettings(); err == nil && st.Timezone != "" {
		if loc, err := time.LoadLocation(st.Timezone); err == nil {
			now = now.In(loc)
		}
	}
	return renewal.DateOf(now)
}
