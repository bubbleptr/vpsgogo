package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/packages/core/audit"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/ops"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const botToken = "123456:telegram-bot-token"

type fakeSource struct {
	mu        sync.Mutex
	servers   []fleet.Server
	samples   map[string][]monitoring.Sample
	down      map[string]bool
	facts     ops.Facts
	plans     []renewal.Subscription
	sinces    []time.Time
	vaultDown bool
	factsFor  []string
	// registered are the add_server calls that got through.
	registered []fleet.Registration
	newPlans   []*renewal.Subscription
}

func (f *fakeSource) Register(_ context.Context, r fleet.Registration, plan *renewal.Subscription) (fleet.Server, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registered = append(f.registered, r)
	f.newPlans = append(f.newPlans, plan)
	user := r.User
	if user == "" {
		user = "root"
	}
	s := fleet.Server{ID: fmt.Sprintf("n%d", len(f.registered)), Name: r.Name, Host: r.Host, Port: 22, User: user, Imported: true}
	f.servers = append(f.servers, s)
	return s, nil
}

func (f *fakeSource) Servers(context.Context) ([]fleet.Server, error) { return f.servers, nil }
func (f *fakeSource) Plans(context.Context) ([]renewal.Subscription, error) {
	return f.plans, nil
}
func (f *fakeSource) Secrets(context.Context) ([]string, error) {
	if f.vaultDown {
		return nil, errors.New("keychain locked")
	}
	return []string{botToken}, nil
}
func (f *fakeSource) Today() renewal.Date { return renewal.DateOf(now) }
func (f *fakeSource) History(_ context.Context, id string, since time.Time) ([]monitoring.Sample, error) {
	f.mu.Lock()
	f.sinces = append(f.sinces, since)
	f.mu.Unlock()
	if f.down[id] {
		return nil, errors.New("dial tcp 203.0.113.9:22: i/o timeout")
	}
	var out []monitoring.Sample
	for _, s := range f.samples[id] {
		if s.Time.After(since) {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeSource) Facts(_ context.Context, id string) (ops.Facts, error) {
	f.factsFor = append(f.factsFor, id)
	return f.facts, nil
}

func sample(at time.Time, cpu float64, memPct uint64) monitoring.Sample {
	return monitoring.Sample{Time: at, CPU: cpu, MemUsed: memPct, MemTotal: 100,
		Disks: []monitoring.Disk{{Mount: "/", Used: 40, Total: 100}}, Load1: 0.5, TCPConns: 3, Uptime: 1000}
}

func newFake() *fakeSource {
	return &fakeSource{
		servers: []fleet.Server{
			{ID: "s1", Name: "tokyo", Host: "203.0.113.1", User: provisioning.OpsUser},
			{ID: "s2", Name: "frankfurt", Host: "203.0.113.2", User: provisioning.OpsUser},
			{ID: "s3", Name: "new-box", Host: "203.0.113.3", User: "root"},
		},
		samples: map[string][]monitoring.Sample{
			"s1": {sample(now.Add(-2*time.Minute), 20, 50), sample(now.Add(-time.Minute), 30, 95)},
		},
		down: map[string]bool{"s2": true},
		plans: []renewal.Subscription{
			{ServerID: "s1", ExpiresAt: renewal.DateOf(now).AddDays(3), Cycle: renewal.Monthly, Price: "5", Currency: "USD"},
			{ServerID: "s2", ExpiresAt: renewal.DateOf(now).AddDays(200), Cycle: renewal.Yearly, Price: "60", Currency: "EUR"},
		},
	}
}

type rig struct {
	src *fakeSource
	log *audit.Memory
	cs  *mcp.ClientSession
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{src: newFake(), log: audit.NewMemory()}
	srv := New(Options{Source: r.src, Audit: r.log, Version: "test", Now: func() time.Time { return now }})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	r.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.cs.Close() })
	return r
}

// call returns the tool's text and whether it is an error.
func (r *rig) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := r.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.StructuredContent != nil {
		t.Errorf("%s: structured content is a second, unredacted copy: %v", tool, res.StructuredContent)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d content blocks", tool, len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func (r *rig) callJSON(t *testing.T, tool string, args map[string]any, v any) {
	t.Helper()
	out, isErr := r.call(t, tool, args)
	if isErr {
		t.Fatalf("%s failed: %s", tool, out)
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("%s: %v\n%s", tool, err, out)
	}
}

func TestToolsTakeNoCommandsOrPaths(t *testing.T) {
	r := newRig(t)
	res, err := r.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"server", "since", "until", "limit"}
	// add_server only writes a record in VPSGoGo: no command, path or secret.
	register := []string{"name", "host", "port", "user", "provider", "expires", "cycle", "price", "currency", "renew_url"}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		allowed := allowed
		if tool.Name == "add_server" {
			allowed = register
			if tool.Annotations == nil || tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
				t.Errorf("add_server annotations %+v: it writes, but destroys nothing", tool.Annotations)
			}
		} else if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
		schema, _ := json.Marshal(tool.InputSchema)
		var s struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		json.Unmarshal(schema, &s)
		for p, d := range s.Properties {
			if !slices.Contains(allowed, p) {
				t.Errorf("%s takes %q: read-only tools take no commands or paths", tool.Name, p)
			}
			if d.Description == "" {
				t.Errorf("%s.%s has no description", tool.Name, p)
			}
		}
	}
	slices.Sort(names)
	want := []string{"add_server", "audit_log", "list_renewals", "list_servers", "metrics_history", "server_facts", "server_status", "spend_summary"}
	if !slices.Equal(names, want) {
		t.Errorf("tools %v, want %v", names, want)
	}
}

func TestListServersMatchesTheDashboard(t *testing.T) {
	r := newRig(t)
	var got []serverSummary
	r.callJSON(t, "list_servers", nil, &got)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	tokyo, frankfurt, fresh := got[0], got[1], got[2]
	if tokyo.Status != Online || !slices.Equal(tokyo.Alerts, []string{"Memory 95%"}) || *tokyo.CPU != 30 || *tokyo.Memory != 95 || *tokyo.Disk != 40 {
		t.Errorf("tokyo: %+v", tokyo)
	}
	if *tokyo.DaysLeft != 3 || !tokyo.RenewalDue {
		t.Errorf("tokyo renewal: %+v", tokyo)
	}
	if frankfurt.Status != Offline || !strings.Contains(frankfurt.Error, "timeout") || frankfurt.RenewalDue {
		t.Errorf("frankfurt: %+v", frankfurt)
	}
	if fresh.Status != NotProvisioned || fresh.DaysLeft != nil {
		t.Errorf("new-box: %+v", fresh)
	}
	for _, s := range r.src.sinces {
		if !s.Equal(now.Add(-Lookback)) {
			t.Errorf("asked for samples since %v", s)
		}
	}
}

func TestServerStatusByNameIDOrHost(t *testing.T) {
	r := newRig(t)
	for _, name := range []string{"Tokyo", "s1", "203.0.113.1"} {
		var st status
		r.callJSON(t, "server_status", map[string]any{"server": name}, &st)
		if st.Server != "tokyo" || st.Latest == nil || st.Latest.CPU != 30 || len(st.Alerts) != 1 {
			t.Errorf("%s: %+v", name, st)
		}
	}
	out, isErr := r.call(t, "server_status", map[string]any{"server": "nowhere"})
	if !isErr || !strings.Contains(out, "tokyo, frankfurt, new-box") {
		t.Errorf("unknown server: %v %s", isErr, out)
	}
}

func TestMetricsHistory(t *testing.T) {
	r := newRig(t)
	var samples []monitoring.Sample
	for i := range 7 * 24 * 60 { // a week, one a minute
		samples = append(samples, sample(now.Add(-time.Duration(i)*time.Minute), float64(i%100), 50))
	}
	slices.Reverse(samples)
	r.src.samples["s1"] = samples

	var h history
	r.callJSON(t, "metrics_history", map[string]any{"server": "tokyo", "since": "168h"}, &h)
	if len(h.Buckets) == 0 || len(h.Buckets) > maxBuckets+1 {
		t.Fatalf("%d buckets", len(h.Buckets))
	}
	b := h.Buckets[len(h.Buckets)/2]
	if b.Samples < 40 || b.CPUMax < b.CPUAvg || b.MemMax != 50 {
		t.Errorf("bucket %+v", b)
	}

	r.callJSON(t, "metrics_history", map[string]any{"server": "tokyo", "since": now.Add(-2 * time.Hour).Format(time.RFC3339), "until": "1h"}, &h)
	total := 0
	for _, b := range h.Buckets {
		total += b.Samples
		if b.Start.Before(now.Add(-2*time.Hour)) || !b.Start.Before(now.Add(-time.Hour)) {
			t.Errorf("bucket outside the range: %v", b.Start)
		}
	}
	if total != 60 {
		t.Errorf("%d samples in an hour of minutes", total)
	}

	for _, bad := range []map[string]any{
		{"server": "tokyo", "since": "$(reboot)"},
		{"server": "tokyo", "since": "-5h"},
		{"server": "tokyo", "since": "400h"},
		{"server": "tokyo", "since": "1h", "until": "2h"},
		{"server": "new-box", "since": "1h"},
	} {
		if out, isErr := r.call(t, "metrics_history", bad); !isErr {
			t.Errorf("%v accepted: %s", bad, out)
		}
	}
}

func TestServerFactsAndRedaction(t *testing.T) {
	r := newRig(t)
	r.src.facts = ops.Facts{
		OS:         "Debian GNU/Linux 12 (bookworm)",
		Services:   []string{"ssh.service"},
		Containers: []ops.Container{{Name: "bot", Image: "x", Status: "token " + botToken + " API_KEY=abc123"}},
	}
	out, isErr := r.call(t, "server_facts", map[string]any{"server": "tokyo " + botToken})
	if !isErr || strings.Contains(out, botToken) {
		t.Errorf("an unknown server's name leaks: %s", out)
	}
	out, isErr = r.call(t, "server_facts", map[string]any{"server": "tokyo"})
	if isErr {
		t.Fatal(out)
	}
	if strings.Contains(out, botToken) || strings.Contains(out, "abc123") {
		t.Errorf("secrets leak: %s", out)
	}
	var f struct {
		Server string
		ops.Facts
	}
	if err := json.Unmarshal([]byte(out), &f); err != nil || f.Server != "tokyo" || f.OS == "" {
		t.Errorf("%+v %v", f, err)
	}
	if !slices.Equal(r.src.factsFor, []string{"s1"}) {
		t.Errorf("facts asked for %v", r.src.factsFor)
	}

	entries, _ := r.log.List(context.Background(), audit.Query{})
	for _, e := range entries {
		if strings.Contains(e.Args, botToken) || strings.Contains(e.Error, botToken) || strings.Contains(e.Server, botToken) {
			t.Errorf("the audit log holds a secret: %+v", e)
		}
	}
}

func TestTooLargeResultIsRefused(t *testing.T) {
	r := newRig(t)
	for i := range 5000 {
		r.src.facts.Services = append(r.src.facts.Services, fmt.Sprintf("unit-%d.service", i))
	}
	out, isErr := r.call(t, "server_facts", map[string]any{"server": "tokyo"})
	if !isErr || !strings.Contains(out, "limit") {
		t.Errorf("%d bytes returned", len(out))
	}
}

func TestRenewalsAndSpend(t *testing.T) {
	r := newRig(t)
	var rn struct {
		Today string
		Plans []renewalView
	}
	r.callJSON(t, "list_renewals", nil, &rn)
	if rn.Today != "2026-11-29" || len(rn.Plans) != 2 || rn.Plans[0].Server != "tokyo" || rn.Plans[0].Urgency != "soon" || rn.Plans[1].Urgency != "calm" {
		t.Errorf("%+v", rn)
	}
	var sp struct {
		Month     string
		ThisMonth []renewal.Amount
		ThisYear  []renewal.Amount
	}
	r.callJSON(t, "spend_summary", nil, &sp)
	want := renewal.Spend(r.src.plans, renewal.Date{Year: 2026, Month: 11, Day: 1}, renewal.Date{Year: 2026, Month: 11, Day: 30})
	if sp.Month != "2026-11" || !slices.Equal(sp.ThisMonth, want) {
		t.Errorf("month %+v, want %+v", sp, want)
	}
}

func TestEveryCallIsAudited(t *testing.T) {
	r := newRig(t)
	r.call(t, "list_servers", nil)
	r.call(t, "server_status", map[string]any{"server": "Tokyo"})
	r.call(t, "server_status", map[string]any{"server": "nowhere"})

	entries, err := r.log.List(context.Background(), audit.Query{})
	if err != nil || len(entries) != 3 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	unknown, status, list := entries[0], entries[1], entries[2]
	if list.Tool != "list_servers" || list.Client != "test-agent" || list.Decision != "read-only" || list.Error != "" || list.Bytes == 0 {
		t.Errorf("list: %+v", list)
	}
	if status.ServerID != "s1" || status.Server != "tokyo" || !strings.Contains(status.Args, "Tokyo") {
		t.Errorf("status: %+v", status)
	}
	if unknown.ServerID != "" || unknown.Server != "nowhere" || unknown.Error == "" {
		t.Errorf("unknown: %+v", unknown)
	}

	var logged []audit.Entry
	r.callJSON(t, "audit_log", map[string]any{"server": "tokyo"}, &logged)
	if len(logged) != 1 || logged[0].Tool != "server_status" {
		t.Errorf("audit_log for tokyo: %+v", logged)
	}
}

type failingLog struct{ audit.Memory }

func (*failingLog) Append(context.Context, audit.Entry) (audit.Entry, error) {
	return audit.Entry{}, errors.New("disk full")
}

func TestResultWithheldWhenTheAuditLogFails(t *testing.T) {
	srv := New(Options{Source: newFake(), Audit: &failingLog{}, Now: func() time.Time { return now }})
	st, ct := mcp.NewInMemoryTransports()
	ss, _ := srv.Connect(context.Background(), st, nil)
	defer ss.Close()
	cs, _ := mcp.NewClient(&mcp.Implementation{Name: "a", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	defer cs.Close()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_servers"})
	if err == nil {
		t.Errorf("result returned without an audit entry: %+v", res)
	}
}

// shortDir is under /tmp: macOS limits socket paths to 104 bytes, which
// t.TempDir() exceeds.
func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("/tmp", "vg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestHostAndBridge(t *testing.T) {
	path := filepath.Join(shortDir(t), "mcp", "mcp.sock")
	if err := Bridge(path, strings.NewReader(""), io.Discard); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("bridge without an app: %v", err)
	}
	srv := New(Options{Source: newFake(), Audit: audit.NewMemory(), Now: func() time.Time { return now }})
	h, err := Listen(path, srv)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm() != 0o700 {
		t.Errorf("socket directory is %v", fi.Mode().Perm())
	}
	if _, err := Listen(path, srv); err == nil {
		t.Error("a second app took over a live socket")
	}

	// The agent talks to the bridge's stdin and stdout.
	agentOut, bridgeIn := io.Pipe()
	bridgeOut, agentIn := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Bridge(path, agentOut, agentIn); agentIn.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil).
		Connect(context.Background(), &mcp.IOTransport{Reader: bridgeOut, Writer: bridgeIn}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_servers"})
	if err != nil || res.IsError {
		t.Fatalf("%+v %v", res, err)
	}

	// Turning MCP off ends the session the agent holds.
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge outlived the app's session")
	}
	if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_servers"}); err == nil {
		t.Error("a call went through after Close")
	}
	cs.Close()

	// A socket left behind by a crash is replaced.
	os.WriteFile(path, nil, 0o600)
	h, err = Listen(path, srv)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	h.Close()
}

// Without the known secrets, a result could carry one: it is withheld.
func TestResultWithheldWhenSecretsCannotBeRead(t *testing.T) {
	r := newRig(t)
	r.src.vaultDown = true
	res, err := r.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_servers"})
	if err == nil {
		t.Errorf("result returned unredacted: %+v", res)
	}
}

func TestAddServerRegistersARecord(t *testing.T) {
	r := newRig(t)
	var got struct {
		ID, Name, Status string
		Imported         bool
	}
	r.callJSON(t, "add_server", map[string]any{
		"name": "osaka", "host": "198.51.100.4", "user": "ubuntu", "provider": "Vultr",
		"expires": "2027-01-31", "cycle": "yearly", "price": "60", "currency": "USD", "renew_url": "https://my.vultr.com/billing",
	}, &got)
	if got.Name != "osaka" || got.Status != NotProvisioned || !got.Imported || got.ID == "" {
		t.Errorf("result %+v", got)
	}
	osaka := got.ID
	if len(r.src.registered) != 1 {
		t.Fatalf("%d registrations", len(r.src.registered))
	}
	reg, plan := r.src.registered[0], r.src.newPlans[0]
	if reg.Host != "198.51.100.4" || reg.User != "ubuntu" || reg.Provider != "Vultr" {
		t.Errorf("registration %+v", reg)
	}
	if plan == nil || plan.ExpiresAt.String() != "2027-01-31" || plan.Cycle != renewal.Yearly || plan.Price != "60" || plan.Currency != "USD" || plan.RenewURL != "https://my.vultr.com/billing" {
		t.Errorf("plan %+v", plan)
	}

	r.callJSON(t, "add_server", map[string]any{"host": "198.51.100.5", "user": "root"}, &got)
	if r.src.newPlans[1] != nil {
		t.Errorf("a plan without an expiry date: %+v", r.src.newPlans[1])
	}
	entries, _ := r.log.List(context.Background(), audit.Query{})
	if len(entries) != 2 || entries[0].Tool != "add_server" || entries[0].Error != "" {
		t.Errorf("audit %+v", entries)
	}
	// The log finds a registration under the server it made.
	mine, _ := r.log.List(context.Background(), audit.Query{ServerID: osaka})
	if len(mine) != 1 || mine[0].Server != "osaka" || mine[0].Decision != "registered" {
		t.Errorf("audit for %s: %+v", osaka, mine)
	}
}

func TestAddServerTakesNoSecretsAndChecksThePlan(t *testing.T) {
	r := newRig(t)
	for _, args := range []map[string]any{
		{"host": "198.51.100.4", "user": "root", "password": "hunter22"},
		{"host": "198.51.100.4", "user": "root", "private_key": "-----BEGIN OPENSSH PRIVATE KEY-----"},
		{"host": "198.51.100.4", "user": "root", "cycle": "yearly"}, // a plan needs its expiry date
		{"host": "198.51.100.4", "user": "root", "expires": "31/01/2027"},
		{"host": "198.51.100.4", "user": "root", "expires": "2027-01-31", "cycle": "weekly"},
		{"host": "198.51.100.4", "user": "root", "expires": "2027-01-31", "price": "sixty"},
		{"name": "osaka", "user": "root"},
	} {
		if out, isErr := r.call(t, "add_server", args); !isErr {
			t.Errorf("%v: accepted: %s", args, out)
		}
	}
	if len(r.src.registered) != 0 {
		t.Errorf("registered %+v", r.src.registered)
	}
}
