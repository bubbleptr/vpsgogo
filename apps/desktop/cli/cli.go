// Package cli is the vpsgogo command line: each command calls one of the
// app's MCP tools over its socket and prints the JSON result, so the CLI
// passes the same redaction and audit log as an agent's MCP client
// (docs/SPEC.md §4.5.1). It never reads the keychain or logs in to a server.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientName is how the CLI shows in the audit log.
const ClientName = "vpsgogo-cli"

// Exit codes.
const (
	ExitToolError  = 1 // the tool ran and failed, such as an unknown server
	ExitUsage      = 2
	ExitNotRunning = 3
)

// command is one subcommand and the tool it calls.
type command struct {
	name, tool, summary string
	server              bool     // takes a server argument
	flags               []string // string flags, passed as tool arguments
	required            []string // flags that must be set
	intFlags            []string
}

var commands = []command{
	{name: "servers", tool: "list_servers", summary: "Every server with its status, alerts, usage and days to renewal"},
	{name: "status", tool: "server_status", summary: "One server's latest sample and alerts", server: true},
	{name: "history", tool: "metrics_history", summary: "One server's metrics over a range, in buckets", server: true,
		flags: []string{"since", "until"}, required: []string{"since"}},
	{name: "facts", tool: "server_facts", summary: "OS, disks, ports, services, containers and firewall of one server", server: true},
	{name: "renewals", tool: "list_renewals", summary: "Renewal plans and days left"},
	{name: "spend", tool: "spend_summary", summary: "What the plans cost this month and this year"},
	{name: "audit", tool: "audit_log", summary: "Calls agents made through VPSGoGo, newest first",
		flags: []string{"server", "since"}, intFlags: []string{"limit"}},
	{name: "add", tool: "add_server", summary: "Register an existing server, with its renewal plan if known; nothing is sent to it",
		flags:    []string{"host", "name", "user", "provider", "expires", "cycle", "price", "currency", "renew-url"},
		required: []string{"host", "user"}, intFlags: []string{"port"}},
}

// IsCommand reports whether the app's executable should run name as a
// CLI command instead of opening its window.
func IsCommand(name string) bool {
	if name == "help" || name == "--help" || name == "-h" {
		return true
	}
	for _, c := range commands {
		if c.name == name {
			return true
		}
	}
	return false
}

// Run runs args, such as ["status", "tokyo"], against the app listening on
// socket, and returns the exit code.
func Run(ctx context.Context, socket string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		usage(stdout)
		return 0
	}
	var cmd *command
	for i := range commands {
		if commands[i].name == args[0] {
			cmd = &commands[i]
		}
	}
	if cmd == nil {
		fmt.Fprintf(stderr, "vpsgogo: unknown command %q\n", args[0])
		usage(stderr)
		return ExitUsage
	}
	toolArgs, err := cmd.parse(args[1:])
	if err != nil {
		fmt.Fprintf(stderr, "vpsgogo %s: %v\n%s\n", cmd.name, err, cmd.usage())
		return ExitUsage
	}

	conn, err := net.Dial("unix", socket)
	if err != nil {
		fmt.Fprintf(stderr, "vpsgogo: %v\n", mcpserver.ErrNotRunning)
		return ExitNotRunning
	}
	defer conn.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: ClientName, Version: "1"}, nil).
		Connect(ctx, &mcp.IOTransport{Reader: conn, Writer: conn}, nil)
	if err != nil {
		fmt.Fprintf(stderr, "vpsgogo: %v\n", err)
		return ExitNotRunning
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: cmd.tool, Arguments: toolArgs})
	if err != nil {
		fmt.Fprintf(stderr, "vpsgogo %s: %v\n", cmd.name, err)
		return ExitToolError
	}
	var text string
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			text = tc.Text
		}
	}
	if res.IsError {
		fmt.Fprintf(stderr, "vpsgogo %s: %s\n", cmd.name, text)
		return ExitToolError
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, []byte(text), "", "  ") == nil {
		text = pretty.String()
	}
	fmt.Fprintln(stdout, text)
	return 0
}

// parse reads the server argument and flags, in any order.
func (c *command) parse(args []string) (map[string]any, error) {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	vals := map[string]*string{}
	for _, f := range c.flags {
		vals[f] = fs.String(f, "", "")
	}
	ints := map[string]*int{}
	for _, f := range c.intFlags {
		ints[f] = fs.Int(f, 0, "")
	}
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos, args = append(pos, args[0]), args[1:]
		}
	}

	out := map[string]any{}
	switch {
	case c.server && len(pos) != 1:
		return nil, errors.New("name one server")
	case !c.server && len(pos) > 0:
		return nil, fmt.Errorf("unexpected argument %q", pos[0])
	case c.server:
		out["server"] = pos[0]
	}
	for f, v := range vals {
		if *v != "" {
			out[strings.ReplaceAll(f, "-", "_")] = *v // --renew-url is renew_url
		}
	}
	for _, f := range c.required {
		if *vals[f] == "" {
			return nil, fmt.Errorf("--%s is required", f)
		}
	}
	for f, v := range ints {
		if *v != 0 {
			out[f] = *v
		}
	}
	return out, nil
}

func (c *command) usage() string {
	var b strings.Builder
	b.WriteString("usage: vpsgogo " + c.name)
	if c.server {
		b.WriteString(" <server>")
	}
	for _, f := range c.flags {
		if contains(c.required, f) {
			fmt.Fprintf(&b, " --%s <value>", f)
		} else {
			fmt.Fprintf(&b, " [--%s <value>]", f)
		}
	}
	for _, f := range c.intFlags {
		fmt.Fprintf(&b, " [--%s <n>]", f)
	}
	return b.String()
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "vpsgogo reads your servers from the running VPSGoGo app, and add registers one there. No command changes a server.")
	fmt.Fprintln(w, "A server is its name, ID or address. Times are RFC 3339 or a duration back from now, such as 24h.")
	fmt.Fprintln(w)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-60s %s\n", strings.TrimPrefix(c.usage(), "usage: "), c.summary)
	}
	fmt.Fprintf(w, "  %-60s %s\n", "vpsgogo mcp", "Serve the same tools to an agent over MCP (stdio)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Output is JSON. Exit codes: 1 the command failed, 2 usage, 3 VPSGoGo is not running or MCP is off in its settings.")
}
