// Package mcpserver is VPSGoGo's MCP server: the tools the user's own agent
// calls to read the fleet (docs/SPEC.md §4.5.1). Every call is redacted,
// bounded and written to the audit log before its result leaves the app.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/packages/core/audit"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/ops"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxResult is the most a tool result may hold, in bytes, after redaction.
const MaxResult = 64 << 10

// Source is what the tools read: the app's live backend, or a fake.
type Source interface {
	Servers(ctx context.Context) ([]fleet.Server, error)
	// History returns the agent's samples taken after since.
	History(ctx context.Context, id string, since time.Time) ([]monitoring.Sample, error)
	Plans(ctx context.Context) ([]renewal.Subscription, error)
	// Facts runs ops.FactsScript on the server.
	Facts(ctx context.Context, id string) (ops.Facts, error)
	// Secrets are the values to redact wherever they appear: channel
	// tokens, passwords and webhook URLs. On an error no result goes out.
	Secrets(ctx context.Context) ([]string, error)
	// Today is the date in the user's timezone.
	Today() renewal.Date
	// Register stores an imported server, and plan with it when not nil
	// (its ServerID is filled in). Nothing is sent to the server.
	Register(ctx context.Context, r fleet.Registration, plan *renewal.Subscription) (fleet.Server, error)
}

// Options configure New.
type Options struct {
	Source  Source
	Audit   audit.Log
	Version string
	// Now defaults to time.Now.
	Now func() time.Time
}

// New returns the server with its tools.
func New(o Options) *mcp.Server {
	if o.Now == nil {
		o.Now = time.Now
	}
	t := &tools{o: o}
	s := mcp.NewServer(&mcp.Implementation{Name: "vpsgogo", Title: "VPSGoGo", Version: o.Version}, &mcp.ServerOptions{
		Instructions: "VPSGoGo manages the user's VPS fleet. The tools read status, metrics, facts, renewals and VPSGoGo's audit log; add_server registers an existing server as a record. No tool changes a server. Name a server by its name, ID or address.",
	})
	t.register(s)
	s.AddReceivingMiddleware(t.guard)
	return s
}

// guard redacts, bounds and audits every tool call.
func (t *tools) guard(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if method != "tools/call" || !ok {
			return next(ctx, method, req)
		}
		secrets, err := t.o.Source.Secrets(ctx)
		if err != nil {
			return nil, fmt.Errorf("vpsgogo: could not read the secrets to redact, so nothing is returned: %w", err)
		}
		red := ops.NewRedactor(secrets...)
		res, err := next(ctx, method, req)
		var out *mcp.CallToolResult
		if err == nil {
			out, _ = res.(*mcp.CallToolResult)
		}
		entry := audit.Entry{
			Time:     t.o.Now(),
			Tool:     call.Params.Name,
			Args:     red.Redact(string(call.Params.Arguments)),
			Decision: "read-only",
		}
		if info := call.Session.InitializeParams(); info != nil && info.ClientInfo != nil {
			entry.Client = info.ClientInfo.Name
		}
		if call.Params.Name == "add_server" {
			entry.Decision = "refused" // until it registers a server
		}
		entry.Server, entry.ServerID = t.serverOf(ctx, call.Params.Arguments)
		entry.Server = red.Redact(entry.Server) // an unknown name is the caller's text
		switch {
		case err != nil:
			entry.Error = red.Redact(err.Error())
		case out != nil:
			bound(out, red)
			if out.IsError {
				entry.Error = text(out)
			}
			entry.Bytes = len(text(out))
			if call.Params.Name == "add_server" && !out.IsError {
				// The server it made: the log finds the call under it.
				var made struct{ ID, Name string }
				if json.Unmarshal([]byte(text(out)), &made) == nil {
					entry.ServerID, entry.Server, entry.Decision = made.ID, made.Name, "registered"
				}
			}
		}
		if _, aerr := t.o.Audit.Append(ctx, entry); aerr != nil {
			return nil, fmt.Errorf("vpsgogo: could not write the audit log, so the result is withheld: %w", aerr)
		}
		if err != nil {
			return nil, errors.New(red.Redact(err.Error()))
		}
		return res, nil
	}
}

// bound redacts the result's text and replaces it with an error when it
// is still too large. Structured content is dropped: the tools return
// JSON text only, so there is one copy to redact.
func bound(r *mcp.CallToolResult, red *ops.Redactor) {
	r.StructuredContent = nil
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	s := red.Redact(b.String())
	if len(s) > MaxResult {
		r.IsError = true
		s = fmt.Sprintf("The result is %d KiB, over the %d KiB limit. Ask for less: a shorter time range or one server.", len(s)>>10, MaxResult>>10)
	}
	r.Content = []mcp.Content{&mcp.TextContent{Text: s}}
}

func text(r *mcp.CallToolResult) string {
	if len(r.Content) == 0 {
		return ""
	}
	if tc, ok := r.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}

// serverOf returns the server a call names, as the caller wrote it, and
// its ID when it is known.
func (t *tools) serverOf(ctx context.Context, args json.RawMessage) (name, id string) {
	var a struct {
		Server string `json:"server"`
	}
	if json.Unmarshal(args, &a) != nil || a.Server == "" {
		return "", ""
	}
	if srv, err := t.find(ctx, a.Server); err == nil {
		return srv.Name, srv.ID
	}
	return a.Server, ""
}
