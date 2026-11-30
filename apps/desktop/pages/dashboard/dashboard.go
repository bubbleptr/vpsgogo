// Package dashboard is the app's first page: a card per server with its
// status, its latest figures and its plan's days left (docs/SPEC.md §4.2).
package dashboard

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/plan"
	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/installmonitoring"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/format"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
)

const (
	// PollEvery is how often the page asks each server for its samples.
	PollEvery = 30 * time.Second
	// PollTimeout bounds one poll, so a silent server counts as a failure
	// whatever the backend's own limits.
	PollTimeout = 15 * time.Second
	// OfflineAfter is how many polls in a row must fail before a server
	// shows as offline (docs/SPEC.md §4.2).
	OfflineAfter = 3
)

// Lookback is how far back the page keeps samples for the alert rules,
// and how far back the first poll of a server asks: the CPU rule's span
// and a poll to spare.
var Lookback = monitoring.DefaultRules().CPUFor + PollEvery

// Options are what the page needs. Without a Backend the page shows only
// the app info, as the standalone page of main.go does.
type Options struct {
	Info    services.AppInfo
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Now     func() time.Time
	Today   func() renewal.Date
	OnAdd   func()
	OnOpen  func(id string)
	// OnInstall opens the page that installs monitoring on the imported
	// servers without it.
	OnInstall func()
}

// status is what the polls found out about one server.
type status struct {
	fails    int
	ok       bool // the last poll succeeded
	latest   *monitoring.Sample
	recent   []monitoring.Sample // the samples the alert rules look back over, oldest first
	inFlight bool
	next     time.Time // on the ui clock; zero polls at once
}

// Page is the dashboard's state.
type Page struct {
	o      Options
	status map[string]*status
	stats  grid
	cards  grid
}

// New returns the page over o's backend.
func New(o Options) *Page { return &Page{o: o, status: map[string]*status{}} }

// Opened makes the page poll every server at its next frame, as when the
// user comes back to it.
func (p *Page) Opened() {
	for _, st := range p.status {
		st.next = time.Time{}
	}
}

// View builds the page.
func (p *Page) View(c *ui.Context) {
	ui.Column(c).Fill().Padding(24).Gap(16).Children(func() {
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "VPSGoGo").FontSize(kit.Rem(c, 24)).FontWeight(700).Grow(1)
			if n := p.waiting(); n > 0 && p.o.OnInstall != nil {
				label := "Install monitoring on 1 server"
				if n > 1 {
					label = fmt.Sprintf("Install monitoring on %d servers", n)
				}
				if ui.Button(c, label).Clicked() {
					p.o.OnInstall()
				}
			}
			if p.o.OnAdd != nil && len(p.servers()) > 0 {
				if kit.GlassButton(c, "Add server").Clicked() {
					p.o.OnAdd()
				}
			}
		})
		ui.Scroll(c).Grow(1).Children(func() {
			p.fleet(c)
		})
		kit.Muted(c, fmt.Sprintf("v%s · %s/%s", p.o.Info.Version, p.o.Info.OS, p.o.Info.Arch)).FontSize(kit.Rem(c, 12))
	})
}

// waiting counts the imported servers without monitoring.
func (p *Page) waiting() int {
	n := 0
	for _, srv := range p.servers() {
		if installmonitoring.Waiting(srv) {
			n++
		}
	}
	return n
}

func (p *Page) servers() []fleet.Server {
	if p.o.Store == nil {
		return nil
	}
	return p.o.Store.Servers
}

func (p *Page) fleet(c *ui.Context) {
	if p.o.Store == nil {
		return
	}
	if !p.o.Store.Loaded {
		ui.Text(c, "Loading…")
		return
	}
	servers := p.servers()
	if len(servers) == 0 {
		ui.Column(c).Gap(12).Padding(24, 0).AlignItems(ui.Start).Children(func() {
			ui.Text(c, "No servers yet").FontSize(kit.Rem(c, 18)).FontWeight(700)
			kit.Muted(c, "Paste the IP address and root password of a VPS you bought, and VPSGoGo does the rest.").Wrap()
			if p.o.OnAdd != nil && kit.GlassButton(c, "Add server").Clicked() {
				p.o.OnAdd()
			}
		})
		return
	}
	p.poll(c, servers)
	ui.Column(c).Gap(16).Children(func() {
		p.summary(c, servers)
		p.cards.view(c, 280, len(servers), func(i int) {
			p.card(c.Key(servers[i].ID), servers[i])
		})
	})
}

// poll starts the polls that are due and asks for a frame when the next
// one is.
func (p *Page) poll(c *ui.Context, servers []fleet.Server) {
	if p.o.Backend == nil {
		return
	}
	now := c.Now()
	var soonest time.Time
	for _, s := range servers {
		if s.User != fleet.OpsUser {
			continue // no gogo-agent to ask
		}
		st := p.status[s.ID]
		if st == nil {
			st = &status{}
			p.status[s.ID] = st
		}
		if !st.inFlight && !now.Before(st.next) {
			p.start(s.ID, st)
			st.next = now.Add(PollEvery)
		}
		if soonest.IsZero() || st.next.Before(soonest) {
			soonest = st.next
		}
	}
	if !soonest.IsZero() {
		c.After(soonest.Sub(now))
	}
}

func (p *Page) start(id string, st *status) {
	st.inFlight = true
	// A poll asks for the last minute; the first, with nothing kept yet,
	// as far back as the alert rules look, so an alert shows at once.
	since := p.o.Now().Add(-time.Minute)
	if len(st.recent) == 0 {
		since = p.o.Now().Add(-Lookback)
	}
	b := p.o.Backend
	p.o.Runner.Go(func(post func(func())) {
		ctx, cancel := context.WithTimeout(context.Background(), PollTimeout)
		defer cancel()
		samples, err := b.History(ctx, id, since)
		post(func() {
			st.inFlight = false
			if err != nil {
				st.fails++
				return
			}
			st.fails, st.ok = 0, true
			if len(samples) > 0 {
				last := samples[len(samples)-1]
				st.latest = &last
			}
			st.keep(samples)
		})
	})
}

// state is what a server's card says about it, and in which status color.
func (st *status) state() (theme.Status, string) {
	switch {
	case st.fails >= OfflineAfter:
		return theme.Idle, "offline"
	case st.ok:
		return theme.Good, "online"
	}
	return theme.Idle, "unknown"
}

// firing is the alerts the server's recent samples breach under the
// default rules, as "Disk / 92%". An offline server's samples are too old
// to say.
func (st *status) firing() []string {
	if st.fails >= OfflineAfter {
		return nil
	}
	return monitoring.Active(st.recent, monitoring.DefaultRules())
}

// keep adds a poll's samples to recent, and drops those older than the
// rules look back, from the newest sample's time.
func (st *status) keep(samples []monitoring.Sample) {
	for _, s := range samples {
		if n := len(st.recent); n == 0 || s.Time.After(st.recent[n-1].Time) {
			st.recent = append(st.recent, s)
		}
	}
	if len(st.recent) == 0 {
		return
	}
	cutoff := st.recent[len(st.recent)-1].Time.Add(-Lookback)
	i := 0
	for i < len(st.recent) && st.recent[i].Time.Before(cutoff) {
		i++
	}
	st.recent = st.recent[i:]
}

func (p *Page) statusOf(id string) *status {
	if st := p.status[id]; st != nil {
		return st
	}
	return &status{}
}

// summary is the row of cards over the fleet: servers up and down, alerts
// firing, plans that renew within seven days, and this month's spend.
func (p *Page) summary(c *ui.Context, servers []fleet.Server) {
	var online, offline, unset int
	var firing, due []string
	for _, s := range servers {
		if sub, ok := p.o.Store.Plan(s.ID); ok && sub.Urgency(p.o.Today()) == renewal.Soon {
			due = append(due, s.Name)
		}
		if s.User != fleet.OpsUser {
			unset++
			continue
		}
		st := p.statusOf(s.ID)
		_, label := st.state()
		switch label {
		case "online":
			online++
		case "offline":
			offline++
		}
		if len(st.firing()) > 0 {
			firing = append(firing, s.Name)
		}
	}
	var counts []string
	if online > 0 {
		counts = append(counts, fmt.Sprintf("%d online", online))
	}
	if offline > 0 {
		counts = append(counts, fmt.Sprintf("%d offline", offline))
	}
	if unset > 0 {
		counts = append(counts, fmt.Sprintf("%d not set up", unset))
	}
	if online+offline == 0 && unset < len(servers) {
		counts = append([]string{"Checking…"}, counts...)
	}
	from, to := plan.Month(p.o.Today())
	spend := plan.Amounts(renewal.Spend(p.o.Store.Plans, from, to))

	alerts, alertColor := "None firing", theme.Good
	if len(firing) > 0 {
		alerts, alertColor = fmt.Sprintf("%d firing", len(firing)), theme.Bad
	}
	renew, renewColor := "None", theme.Good
	if len(due) > 0 {
		renew, renewColor = count(len(due), "plan", "plans"), theme.Warn
	}
	if spend == "" {
		spend = "Nothing due"
	}
	stats := []func(){
		func() {
			stat(c, "Servers", count(len(servers), "server", "servers"), strings.Join(counts, " · "), theme.Good, false)
		},
		func() { stat(c, "Alerts", alerts, strings.Join(firing, ", "), alertColor, len(firing) > 0) },
		func() { stat(c, "Renew within 7 days", renew, strings.Join(due, ", "), renewColor, len(due) > 0) },
		func() { stat(c, "Spend this month", spend, "", theme.Good, false) },
	}
	p.stats.view(c, 200, len(stats), func(i int) { stats[i]() })
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// stat is one summary card: what it counts, the figure, and what makes it
// up. The figure takes the status color only when it needs attention.
func stat(c *ui.Context, caption, value, detail string, s theme.Status, attention bool) {
	kit.Card(c).Gap(4).Children(func() {
		kit.Muted(c, caption).FontSize(kit.Rem(c, 12)).FontWeight(600)
		v := ui.Text(c, value).FontSize(kit.Rem(c, 20)).FontWeight(700)
		if attention {
			v.TextColor(theme.Text(c, s))
		}
		if detail != "" {
			kit.Muted(c, detail).Wrap()
		}
	})
}

func (p *Page) card(c *ui.Context, s fleet.Server) {
	st := p.statusOf(s.ID)
	monitored := s.User == fleet.OpsUser
	kit.Card(c).Children(func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.Name).FontSize(kit.Rem(c, 15)).FontWeight(700).Grow(1).Shrink(1)
			switch {
			case !monitored:
				theme.Label(c, theme.Idle, "Not set up")
			default:
				// Each alert by what fired, so the card says where to look.
				for _, a := range st.firing() {
					theme.Label(c, theme.Bad, a)
				}
			}
			if monitored {
				color, label := st.state()
				theme.Label(c, color, label)
			}
		})
		kit.Muted(c, hostLine(s))
		switch {
		case !monitored: // the label says so
		case st.latest == nil:
			kit.Muted(c, "No samples yet")
		default:
			figures(c, *st.latest)
		}
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if sub, ok := p.o.Store.Plan(s.ID); ok {
				plan.Badge(c, sub, p.o.Today())
			} else {
				kit.Muted(c, "No plan")
			}
			ui.Spacer(c)
			if p.o.OnOpen != nil && ui.Button(c, "Open "+s.Name).Clicked() {
				p.o.OnOpen(s.ID)
			}
		})
	})
}

// hostLine is the server's provider and address, with the port only where
// it is not SSH's own.
func hostLine(s fleet.Server) string {
	addr := s.Host
	if s.Port != 0 && s.Port != 22 {
		addr = net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	}
	if s.Provider != "" {
		return s.Provider + " · " + addr
	}
	return addr
}

// grid lays out tiles in equal columns: as many as fit tiles least rem
// wide, and no more than there are tiles. The columns follow the width the
// grid had in the last frame; where that changed, the next frame lays them
// out again.
type grid struct {
	h       ui.Handle
	w       float32 // the width the columns were counted from
	window  float32 // the window's width then
	counted bool    // w is a frame's, not the zero before the first
}

func (g *grid) view(c *ui.Context, least float32, n int, tile func(i int)) {
	const gap = 12
	// The grid's width is the last frame's; a window that has since
	// changed size asks for one more frame to count it again.
	w := g.h.Bounds(c).W
	window, _ := c.Size()
	if !g.counted || w != g.w || window != g.window {
		g.w, g.window, g.counted = w, window, true
		c.AnimationFrame()
	}
	cols := n
	if w > 0 {
		cols = int((w + gap) / (kit.Rem(c, least) + gap))
	}
	ui.Grid(c).Columns(max(min(cols, n), 1)).Gap(gap).Bind(&g.h).Children(func() {
		for i := range n {
			tile(i)
		}
	})
}

func figures(c *ui.Context, s monitoring.Sample) {
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, fmt.Sprintf("CPU %.0f%%", s.CPU))
		if s.MemTotal > 0 {
			ui.Text(c, fmt.Sprintf("Memory %s / %s", format.Bytes(s.MemUsed), format.Bytes(s.MemTotal)))
		}
		if d, ok := rootDisk(s.Disks); ok {
			ui.Text(c, fmt.Sprintf("Disk %s / %s", format.Bytes(d.Used), format.Bytes(d.Total)))
		}
	})
}

// rootDisk returns the disk mounted at /, or the first.
func rootDisk(disks []monitoring.Disk) (monitoring.Disk, bool) {
	for _, d := range disks {
		if d.Mount == "/" {
			return d, true
		}
	}
	if len(disks) > 0 {
		return disks[0], true
	}
	return monitoring.Disk{}, false
}
