package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bubbleptr/vpsgogo/packages/core/audit"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/ops"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// StatusTimeout bounds asking one server for its samples, as the
// dashboard's poll does.
var StatusTimeout = 15 * time.Second

// Lookback is how far back status looks for alerts: the CPU rule's span
// and a minute to spare.
var Lookback = monitoring.DefaultRules().CPUFor + time.Minute

// MaxHistory is the longest span metrics_history covers: the agent keeps
// seven days.
const MaxHistory = 7 * 24 * time.Hour

// maxBuckets bounds the points metrics_history returns: hourly over the
// seven days the server keeps, which stays well under MaxResult.
const maxBuckets = 168

// The server statuses, as the dashboard names them.
const (
	Online         = "online"
	Offline        = "offline"
	NotProvisioned = "not provisioned"
)

// alertsNote goes with every list of alerts.
const alertsNote = "Alerts cover CPU, memory and disk, as the dashboard shows them; unit and HTTPS probe alerts are sent by gogo-agent itself and are not listed."

type tools struct{ o Options }

type noArgs struct{}

type serverArgs struct {
	Server string `json:"server" jsonschema:"the server's name, ID or address"`
}

type historyArgs struct {
	Server string `json:"server" jsonschema:"the server's name, ID or address"`
	Since  string `json:"since" jsonschema:"start of the range: an RFC 3339 time, or a duration back from now such as 24h; at most 7 days back"`
	Until  string `json:"until,omitempty" jsonschema:"end of the range, same forms as since; default now"`
}

type auditArgs struct {
	Server string `json:"server,omitempty" jsonschema:"only calls about this server"`
	Since  string `json:"since,omitempty" jsonschema:"only calls after this: an RFC 3339 time, or a duration back from now such as 24h"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many entries, newest first; default 100, at most 1000"`
}

type addArgs struct {
	Name     string `json:"name,omitempty" jsonschema:"what to call the server; default its address. Must differ from other servers' names and addresses"`
	Host     string `json:"host" jsonschema:"the server's IP address or host name"`
	Port     int    `json:"port,omitempty" jsonschema:"its SSH port; default 22"`
	User     string `json:"user" jsonschema:"who the user logs in as over SSH: root, or a user with password-less sudo. Installing monitoring later logs in as this user, so ask the user or read it from their notes or ~/.ssh/config; don't guess"`
	Provider string `json:"provider,omitempty" jsonschema:"who the server is rented from, such as Vultr"`
	Expires  string `json:"expires,omitempty" jsonschema:"when the current period ends, as YYYY-MM-DD; with cycle, this adds a renewal plan"`
	Cycle    string `json:"cycle,omitempty" jsonschema:"how often it renews: monthly, quarterly, yearly or once; needed with expires"`
	Price    string `json:"price,omitempty" jsonschema:"what one period costs, a decimal such as 5.99"`
	Currency string `json:"currency,omitempty" jsonschema:"the price's ISO 4217 code, such as USD"`
	RenewURL string `json:"renew_url,omitempty" jsonschema:"the https page where the user renews it"`
}

func readOnly(title string) *mcp.ToolAnnotations {
	no := false
	return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &no}
}

func (t *tools) register(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_servers",
		Description: "Lists the user's servers with their status (online, offline, not provisioned), current alerts, CPU, memory and disk use, and days until renewal. A server counts as offline as soon as one attempt to reach it fails; the dashboard waits for three. " + alertsNote,
		Annotations: readOnly("List servers"),
	}, handler(t.listServers))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "server_status",
		Description: "The latest sample of one server (CPU, memory, swap, disks, network, load, uptime, connections) and its current alerts. " + alertsNote,
		Annotations: readOnly("Server status"),
	}, handler(t.serverStatus))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "metrics_history",
		Description: fmt.Sprintf("One server's metrics over a time range, in at most %d buckets, each with averages and maxima. The server keeps 7 days.", maxBuckets),
		Annotations: readOnly("Metrics history"),
	}, handler(t.metricsHistory))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "server_facts",
		Description: "What is on one server now: OS, architecture, kernel, memory, disks, listening ports with their processes, running systemd services, Docker containers and ufw firewall rules.",
		Annotations: readOnly("Server facts"),
	}, handler(t.serverFacts))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_renewals",
		Description: "Every server's renewal plan: expiry date, cycle, price, renewal link and days left, in the user's timezone.",
		Annotations: readOnly("List renewals"),
	}, handler(t.listRenewals))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "spend_summary",
		Description: "What the renewal plans cost this month and this year, per currency.",
		Annotations: readOnly("Spend summary"),
	}, handler(t.spendSummary))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "audit_log",
		Description: "VPSGoGo's log of the tool calls agents made, newest first.",
		Annotations: readOnly("Audit log"),
	}, handler(t.auditLog))
	no := false
	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_server",
		Description: "Registers an existing server in VPSGoGo, with its renewal plan if known. It only stores a record: it does not connect to the server and takes no password or key. Confirm each server with the user first. The server shows as not provisioned until the user installs monitoring in the VPSGoGo app.",
		Annotations: &mcp.ToolAnnotations{Title: "Add server", DestructiveHint: &no, OpenWorldHint: &no},
	}, handler(t.addServer))
}

func (t *tools) addServer(ctx context.Context, a addArgs) (any, error) {
	var plan *renewal.Subscription
	if a.Expires != "" || a.Cycle != "" || a.Price != "" || a.Currency != "" || a.RenewURL != "" {
		if a.Expires == "" || a.Cycle == "" {
			return nil, errors.New("a renewal plan needs both expires (YYYY-MM-DD) and cycle (monthly, quarterly, yearly or once); leave all plan fields out to add the server without one")
		}
		exp, err := renewal.ParseDate(a.Expires)
		if err != nil {
			return nil, fmt.Errorf("expires %q is not a date such as 2027-01-31", a.Expires)
		}
		plan = &renewal.Subscription{ServerID: "new", ExpiresAt: exp, Cycle: renewal.Cycle(a.Cycle),
			Price: a.Price, Currency: a.Currency, RenewURL: a.RenewURL}
		if err := plan.Validate(); err != nil {
			return nil, err
		}
	}
	s, err := t.o.Source.Register(ctx, fleet.Registration{
		NewServer: fleet.NewServer{Name: a.Name, Host: a.Host, Port: a.Port, Provider: a.Provider},
		User:      a.User,
	}, plan)
	if err != nil {
		return nil, err
	}
	return struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		User     string `json:"user"`
		Status   string `json:"status"`
		Imported bool   `json:"imported"`
		Next     string `json:"next"`
	}{s.ID, s.Name, s.Host, s.Port, s.User, NotProvisioned, true,
		"Renewal reminders and costs work now. For metrics, the user opens the server in VPSGoGo and installs monitoring there; agents cannot."}, nil
}

// handler turns f's value into JSON text; guard redacts and bounds it.
func handler[In any](f func(context.Context, In) (any, error)) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		v, err := f(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
	}
}

// find returns the server named by its ID, name or host, ignoring case.
func (t *tools) find(ctx context.Context, name string) (fleet.Server, error) {
	servers, err := t.o.Source.Servers(ctx)
	if err != nil {
		return fleet.Server{}, err
	}
	name = strings.TrimSpace(name)
	for _, s := range servers {
		if s.ID == name {
			return s, nil
		}
	}
	var names []string
	for _, s := range servers {
		if strings.EqualFold(s.Name, name) || strings.EqualFold(s.Host, name) {
			return s, nil
		}
		names = append(names, s.Name)
	}
	if len(names) == 0 {
		return fleet.Server{}, fmt.Errorf("no server %q: VPSGoGo has no servers yet", name)
	}
	return fleet.Server{}, fmt.Errorf("no server %q; the servers are: %s", name, strings.Join(names, ", "))
}

func provisioned(s fleet.Server) bool { return s.User == provisioning.OpsUser }

type serverSummary struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Host       string   `json:"host"`
	Status     string   `json:"status"`
	Imported   bool     `json:"imported,omitempty"` // registered by an agent; VPSGoGo never hardens it
	Error      string   `json:"error,omitempty"`
	Alerts     []string `json:"alerts"`
	CPU        *float64 `json:"cpuPercent,omitempty"`
	Memory     *float64 `json:"memoryPercent,omitempty"`
	Disk       *float64 `json:"diskPercent,omitempty"` // the fullest mount
	ExpiresAt  string   `json:"expiresAt,omitempty"`
	DaysLeft   *int     `json:"daysLeft,omitempty"`
	RenewalDue bool     `json:"renewalDue,omitempty"` // within renewal.SoonDays, or overdue
}

func (t *tools) listServers(ctx context.Context, _ noArgs) (any, error) {
	servers, err := t.o.Source.Servers(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := t.o.Source.Plans(ctx)
	if err != nil {
		return nil, err
	}
	today := t.o.Source.Today()
	out := make([]serverSummary, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		out[i] = serverSummary{ID: s.ID, Name: s.Name, Host: s.Host, Imported: s.Imported}
		if j := slices.IndexFunc(plans, func(p renewal.Subscription) bool { return p.ServerID == s.ID }); j >= 0 {
			p := plans[j]
			left := p.DaysLeft(today)
			out[i].ExpiresAt, out[i].DaysLeft = p.ExpiresAt.String(), &left
			out[i].RenewalDue = p.Urgency(today) != renewal.Calm
		}
		wg.Go(func() {
			st := t.status(ctx, s)
			o := &out[i]
			o.Status, o.Error, o.Alerts = st.Status, st.Error, st.Alerts
			if st.Latest != nil {
				o.CPU = round(st.Latest.CPU)
				o.Memory = pct(st.Latest.MemUsed, st.Latest.MemTotal)
				o.Disk = fullest(st.Latest.Disks)
			}
		})
	}
	wg.Wait()
	return out, nil
}

type status struct {
	Server string             `json:"server"`
	Status string             `json:"status"`
	Error  string             `json:"error,omitempty"`
	Alerts []string           `json:"alerts"`
	Note   string             `json:"note"`
	Latest *monitoring.Sample `json:"latest,omitempty"`
}

// status asks the server for its recent samples, as one dashboard poll.
func (t *tools) status(ctx context.Context, s fleet.Server) status {
	st := status{Server: s.Name, Alerts: []string{}, Note: alertsNote}
	if !provisioned(s) {
		st.Status = NotProvisioned
		return st
	}
	ctx, cancel := context.WithTimeout(ctx, StatusTimeout)
	defer cancel()
	samples, err := t.o.Source.History(ctx, s.ID, t.o.Now().Add(-Lookback))
	if err != nil {
		st.Status, st.Error = Offline, err.Error()
		return st
	}
	st.Status = Online
	if len(samples) > 0 {
		st.Latest = &samples[len(samples)-1]
		if a := monitoring.Active(samples, monitoring.DefaultRules()); a != nil {
			st.Alerts = a
		}
	}
	return st
}

func (t *tools) serverStatus(ctx context.Context, a serverArgs) (any, error) {
	s, err := t.find(ctx, a.Server)
	if err != nil {
		return nil, err
	}
	return t.status(ctx, s), nil
}

type bucket struct {
	Start     time.Time `json:"start"`
	Samples   int       `json:"samples"`
	CPUAvg    float64   `json:"cpuAvg"`
	CPUMax    float64   `json:"cpuMax"`
	MemAvg    float64   `json:"memoryPercentAvg"`
	MemMax    float64   `json:"memoryPercentMax"`
	DiskMax   float64   `json:"diskPercentMax"` // the fullest mount
	Load1Avg  float64   `json:"load1Avg"`
	NetRxAvg  float64   `json:"netRxBytesPerSecAvg"`
	NetTxAvg  float64   `json:"netTxBytesPerSecAvg"`
	TCPMax    int       `json:"tcpConnsMax"`
	UptimeEnd float64   `json:"uptimeSeconds"` // at the bucket's last sample
}

type history struct {
	Server  string    `json:"server"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Step    string    `json:"bucket"`
	Buckets []bucket  `json:"buckets"`
	Note    string    `json:"note,omitempty"`
}

func (t *tools) metricsHistory(ctx context.Context, a historyArgs) (any, error) {
	now := t.o.Now()
	from, err := parseTime(a.Since, now)
	if err != nil {
		return nil, fmt.Errorf("since: %w", err)
	}
	to := now
	if a.Until != "" {
		if to, err = parseTime(a.Until, now); err != nil {
			return nil, fmt.Errorf("until: %w", err)
		}
	}
	switch {
	case !from.Before(to):
		return nil, fmt.Errorf("since (%s) must be before until (%s)", from.Format(time.RFC3339), to.Format(time.RFC3339))
	case now.Sub(from) > MaxHistory+time.Hour:
		return nil, fmt.Errorf("since is more than 7 days back; the server keeps 7 days")
	}
	s, err := t.find(ctx, a.Server)
	if err != nil {
		return nil, err
	}
	if !provisioned(s) {
		return nil, fmt.Errorf("%s is not provisioned yet: it has no metrics", s.Name)
	}
	// History returns samples strictly after its since; the range starts at from.
	samples, err := t.o.Source.History(ctx, s.ID, from.Add(-time.Nanosecond))
	if err != nil {
		return nil, err
	}
	step := to.Sub(from) / maxBuckets
	step = max(step.Round(time.Second), 10*time.Second)
	h := history{Server: s.Name, From: from, To: to, Step: step.String(), Buckets: buckets(samples, from, to, step)}
	if len(h.Buckets) == 0 {
		h.Note = "no samples in this range"
	}
	return h, nil
}

// buckets groups the samples in [from, to) into spans of step.
func buckets(samples []monitoring.Sample, from, to time.Time, step time.Duration) []bucket {
	out := []bucket{}
	var b *bucket
	var memSum float64
	for _, s := range samples {
		if s.Time.Before(from) || !s.Time.Before(to) {
			continue
		}
		start := from.Add(s.Time.Sub(from) / step * step)
		if b == nil || !b.Start.Equal(start) {
			if b != nil {
				out = append(out, finish(*b, memSum))
			}
			b, memSum = &bucket{Start: start}, 0
		}
		b.Samples++
		b.CPUAvg += s.CPU
		b.CPUMax = math.Max(b.CPUMax, s.CPU)
		if m := pct(s.MemUsed, s.MemTotal); m != nil {
			memSum += *m
			b.MemMax = math.Max(b.MemMax, *m)
		}
		if d := fullest(s.Disks); d != nil {
			b.DiskMax = math.Max(b.DiskMax, *d)
		}
		b.Load1Avg += s.Load1
		b.NetRxAvg += s.NetRx
		b.NetTxAvg += s.NetTx
		b.TCPMax = max(b.TCPMax, s.TCPConns)
		b.UptimeEnd = s.Uptime
	}
	if b != nil {
		out = append(out, finish(*b, memSum))
	}
	return out
}

func finish(b bucket, memSum float64) bucket {
	n := float64(b.Samples)
	r := func(v float64) float64 { return math.Round(v*10) / 10 }
	b.CPUAvg, b.CPUMax = r(b.CPUAvg/n), r(b.CPUMax)
	b.MemAvg, b.MemMax, b.DiskMax = r(memSum/n), r(b.MemMax), r(b.DiskMax)
	b.Load1Avg = math.Round(b.Load1Avg/n*100) / 100
	b.NetRxAvg, b.NetTxAvg = math.Round(b.NetRxAvg/n), math.Round(b.NetTxAvg/n)
	return b
}

// parseTime reads an RFC 3339 time or a duration back from now.
func parseTime(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%q is neither an RFC 3339 time nor a duration such as 24h", s)
}

func (t *tools) serverFacts(ctx context.Context, a serverArgs) (any, error) {
	s, err := t.find(ctx, a.Server)
	if err != nil {
		return nil, err
	}
	if !provisioned(s) {
		return nil, fmt.Errorf("%s is not provisioned yet: VPSGoGo cannot log in to it", s.Name)
	}
	f, err := t.o.Source.Facts(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	return struct {
		Server string `json:"server"`
		ops.Facts
	}{s.Name, f}, nil
}

type renewalView struct {
	Server    string `json:"server"`
	ExpiresAt string `json:"expiresAt"`
	DaysLeft  int    `json:"daysLeft"`
	Urgency   string `json:"urgency"` // calm, soon or overdue
	Cycle     string `json:"cycle"`
	Price     string `json:"price,omitempty"`
	Currency  string `json:"currency,omitempty"`
	RenewURL  string `json:"renewUrl,omitempty"`
}

func (t *tools) listRenewals(ctx context.Context, _ noArgs) (any, error) {
	plans, err := t.o.Source.Plans(ctx)
	if err != nil {
		return nil, err
	}
	servers, err := t.o.Source.Servers(ctx)
	if err != nil {
		return nil, err
	}
	name := map[string]string{}
	for _, s := range servers {
		name[s.ID] = s.Name
	}
	today := t.o.Source.Today()
	out := []renewalView{}
	for _, p := range plans {
		out = append(out, renewalView{
			Server: name[p.ServerID], ExpiresAt: p.ExpiresAt.String(), DaysLeft: p.DaysLeft(today),
			Urgency: urgency(p.Urgency(today)), Cycle: string(p.Cycle),
			Price: p.Price, Currency: p.Currency, RenewURL: p.RenewURL,
		})
	}
	slices.SortFunc(out, func(a, b renewalView) int { return a.DaysLeft - b.DaysLeft })
	return struct {
		Today    string        `json:"today"`
		SoonDays int           `json:"soonDays"`
		Plans    []renewalView `json:"plans"`
	}{today.String(), renewal.SoonDays, out}, nil
}

func urgency(u renewal.Urgency) string {
	switch u {
	case renewal.Overdue:
		return "overdue"
	case renewal.Soon:
		return "soon"
	}
	return "calm"
}

func (t *tools) spendSummary(ctx context.Context, _ noArgs) (any, error) {
	plans, err := t.o.Source.Plans(ctx)
	if err != nil {
		return nil, err
	}
	today := t.o.Source.Today()
	monthEnd := renewal.Date{Year: today.Year, Month: today.Month, Day: 1}.AddDays(40)
	monthEnd = renewal.Date{Year: monthEnd.Year, Month: monthEnd.Month, Day: 1}.AddDays(-1)
	month := renewal.Spend(plans, renewal.Date{Year: today.Year, Month: today.Month, Day: 1}, monthEnd)
	year := renewal.Spend(plans, renewal.Date{Year: today.Year, Month: 1, Day: 1}, renewal.Date{Year: today.Year, Month: 12, Day: 31})
	return struct {
		Month string           `json:"month"`
		Year  int              `json:"year"`
		Spent []renewal.Amount `json:"thisMonth"`
		Total []renewal.Amount `json:"thisYear"`
		Note  string           `json:"note"`
	}{fmt.Sprintf("%d-%02d", today.Year, today.Month), today.Year, nonNil(month), nonNil(year),
		"Renewals falling due in the period, per currency; amounts are not converted."}, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (t *tools) auditLog(ctx context.Context, a auditArgs) (any, error) {
	q := audit.Query{Limit: a.Limit}
	if a.Since != "" {
		since, err := parseTime(a.Since, t.o.Now())
		if err != nil {
			return nil, fmt.Errorf("since: %w", err)
		}
		q.Since = since
	}
	if a.Server != "" {
		s, err := t.find(ctx, a.Server)
		if err != nil {
			return nil, err
		}
		q.ServerID = s.ID
	}
	entries, err := t.o.Audit.List(ctx, q)
	if err != nil {
		return nil, err
	}
	return nonNil(entries), nil
}

func round(v float64) *float64 { v = math.Round(v*10) / 10; return &v }

func pct(used, total uint64) *float64 {
	if total == 0 {
		return nil
	}
	return round(float64(used) / float64(total) * 100)
}

// fullest is the use of the fullest disk, in percent.
func fullest(disks []monitoring.Disk) *float64 {
	var best *float64
	for _, d := range disks {
		if p := pct(d.Used, d.Total); p != nil && (best == nil || *p > *best) {
			best = p
		}
	}
	return best
}
