package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/bubbleptr/vpsgogo/packages/core/audit"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/ops"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

type source struct{ since time.Time }

func (s *source) Servers(context.Context) ([]fleet.Server, error) {
	return []fleet.Server{{ID: "s1", Name: "tokyo", Host: "203.0.113.1", User: provisioning.OpsUser}}, nil
}
func (s *source) History(_ context.Context, _ string, since time.Time) ([]monitoring.Sample, error) {
	s.since = since
	return []monitoring.Sample{{Time: now.Add(-time.Minute), CPU: 12, MemUsed: 1, MemTotal: 4}}, nil
}
func (s *source) Plans(context.Context) ([]renewal.Subscription, error) { return nil, nil }
func (s *source) Facts(context.Context, string) (ops.Facts, error) {
	return ops.Facts{OS: "Debian GNU/Linux 12 (bookworm)"}, nil
}
func (s *source) Secrets(context.Context) ([]string, error) { return nil, nil }
func (s *source) Today() renewal.Date                       { return renewal.DateOf(now) }

type rig struct {
	sock string
	src  *source
	log  *audit.Memory
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "vg") // socket paths are short on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	r := &rig{sock: filepath.Join(dir, "mcp", "mcp.sock"), src: &source{}, log: audit.NewMemory()}
	h, err := mcpserver.Listen(r.sock, mcpserver.New(mcpserver.Options{Source: r.src, Audit: r.log, Now: func() time.Time { return now }}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return r
}

func (r *rig) run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(context.Background(), r.sock, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestServersPrintsTheToolsJSON(t *testing.T) {
	r := newRig(t)
	code, out, errOut := r.run("servers")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var servers []struct{ Name, Status string }
	if err := json.Unmarshal([]byte(out), &servers); err != nil || len(servers) != 1 || servers[0].Status != "online" {
		t.Errorf("%v %s", err, out)
	}
	entries, _ := r.log.List(context.Background(), audit.Query{})
	if len(entries) != 1 || entries[0].Client != ClientName || entries[0].Tool != "list_servers" {
		t.Errorf("audit: %+v", entries)
	}
}

func TestFlagsBeforeOrAfterTheServer(t *testing.T) {
	r := newRig(t)
	for _, args := range [][]string{
		{"history", "tokyo", "--since", "2h"},
		{"history", "--since=2h", "tokyo"},
	} {
		if code, _, errOut := r.run(args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut)
		}
		if want := now.Add(-2 * time.Hour); r.src.since.Sub(want).Abs() > time.Microsecond {
			t.Errorf("%v: asked since %v, want %v", args, r.src.since, want)
		}
	}
	if code, out, _ := r.run("facts", "tokyo"); code != 0 || !strings.Contains(out, "bookworm") {
		t.Errorf("facts: %d %s", code, out)
	}
}

func TestErrors(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		args []string
		code int
		says string
	}{
		{[]string{"status", "nowhere"}, ExitToolError, "no server"},
		{[]string{"status"}, ExitUsage, "usage"},
		{[]string{"status", "a", "b"}, ExitUsage, "usage"},
		{[]string{"history", "tokyo"}, ExitUsage, "--since"},
		{[]string{"servers", "--nope"}, ExitUsage, "nope"},
		{[]string{"reboot", "tokyo"}, ExitUsage, "unknown command"},
	}
	for _, c := range cases {
		code, out, errOut := r.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.says) || out != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", c.args, code, out, errOut)
		}
	}
}

func TestNotRunning(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), "/tmp/vg-none/mcp.sock", []string{"servers"}, &out, &errOut)
	if code != ExitNotRunning || out.Len() != 0 || !strings.Contains(errOut.String(), "not running") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), "", []string{"help"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, cmd := range []string{"servers", "status", "history", "facts", "renewals", "spend", "audit", "mcp"} {
		if !strings.Contains(out.String(), cmd) {
			t.Errorf("help does not mention %s", cmd)
		}
	}
}
