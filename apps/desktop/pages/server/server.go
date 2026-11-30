// Package server is one server's page: live charts of its samples, its
// renewal plan, and removing it (docs/SPEC.md §4.2, §4.3).
package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/plan"
	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/planform"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/format"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

// Ranges are the spans of history the charts show.
var Ranges = []struct {
	Label string
	Span  time.Duration
}{{"1h", time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}}

// Options are what the page needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Now     func() time.Time
	Today   func() renewal.Date
	// OnRemoved is called once the server is removed.
	OnRemoved func()
}

// Page is the server page's state.
type Page struct {
	o  Options
	id string
	// gen counts Opens and Closes: a result shows only on the page that
	// asked for it, though the store always takes it.
	gen int

	rng     int
	samples []monitoring.Sample
	// histGen and streamGen tell the results of the current loads from
	// those of loads started before the page changed.
	histGen, streamGen int
	cancel             context.CancelFunc
	streamErr          string
	historyErr         string

	form     *planform.Form // the plan being added or edited
	planMsg  string
	planErr  string
	planBusy bool
	// planWarn says a plan change was stored but did not reach the agent;
	// resync retries only the sync.
	planWarn string
	resync   func(ctx context.Context) error
	// deleting and confirming ask before deleting the plan and removing
	// the server.
	deleting   bool
	confirming bool
	removeErr  string
	inst       *install // installing monitoring, once asked
	// shown is whether the page is open, as Open and Close tell.
	shown bool
}

// New returns the page, showing no server until Open.
func New(o Options) *Page { return &Page{o: o} }

// Open shows server id and starts loading its history and its stream.
func (p *Page) Open(id string) {
	p.Close()
	*p = Page{o: p.o, id: id, shown: true, gen: p.gen, histGen: p.histGen + 1, streamGen: p.streamGen + 1}
	if p.monitored() {
		p.loadHistory()
		p.stream()
	}
}

// Close stops the stream; the shell calls it when the user leaves.
func (p *Page) Close() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.gen++
	p.streamGen++
	p.shown = false
}

func (p *Page) loadHistory() {
	p.histGen++
	gen, id, span := p.histGen, p.id, Ranges[p.rng].Span
	since := p.o.Now().Add(-span)
	p.o.Runner.Go(func(post func(func())) {
		samples, err := p.o.Backend.History(context.Background(), id, since)
		post(func() {
			if gen != p.histGen {
				return
			}
			if err != nil {
				p.historyErr = err.Error()
				samples = nil // the range still applies to what was streamed
			} else {
				p.historyErr = ""
			}
			p.samples = mergeLive(samples, p.samples, since)
		})
	})
}

// mergeLive adds to history the current samples it does not hold: those
// taken from since on, after the history's last.
func mergeLive(history, current []monitoring.Sample, since time.Time) []monitoring.Sample {
	out := history
	for _, s := range current {
		if s.Time.Before(since) {
			continue
		}
		if len(history) == 0 || s.Time.After(history[len(history)-1].Time) {
			out = append(out, s)
		}
	}
	return out
}

func (p *Page) stream() {
	p.streamGen++
	gen, id := p.streamGen, p.id
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.streamErr = cancel, ""
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.Stream(ctx, id, func(s monitoring.Sample) {
			post(func() {
				if gen == p.streamGen {
					p.add(s)
				}
			})
		})
		post(func() {
			if gen == p.streamGen && err != nil && ctx.Err() == nil {
				p.streamErr = err.Error()
			}
		})
	})
}

// add appends a streamed sample and drops those older than the range.
func (p *Page) add(s monitoring.Sample) {
	from := s.Time.Add(-Ranges[p.rng].Span)
	i := 0
	for i < len(p.samples) && p.samples[i].Time.Before(from) {
		i++
	}
	p.samples = append(p.samples[i:], s)
}

// View builds the page.
func (p *Page) View(c *ui.Context) {
	srv, ok := p.o.Store.Server(p.id)
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(24).Gap(16).Children(func() {
			if !ok {
				ui.Text(c, "This server is gone.")
				return
			}
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, srv.Name).FontSize(kit.Rem(c, 24)).FontWeight(700)
				kit.Muted(c, format.Where(srv.Provider, srv.Host, srv.Port)).Wrap()
			})
			if srv.User == fleet.OpsUser {
				p.metrics(c)
			} else {
				p.notMonitored(c, srv)
			}
			p.plan(c)
			p.remove(c, srv)
		})
	})
}

// monitored reports whether the server runs gogo-agent, which VPSGoGo
// reads as gogo.
func (p *Page) monitored() bool {
	srv, ok := p.o.Store.Server(p.id)
	return ok && srv.User == fleet.OpsUser
}

func (p *Page) metrics(c *ui.Context) {
	ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Monitoring").FontSize(kit.Rem(c, 17)).FontWeight(700)
		// What the default rules find firing, as the dashboard's card says.
		// In a row of its own, which centers it on the heading: a label
		// aligns itself to the start.
		ui.Row(c).Wrap().Gap(8).Children(func() {
			for _, a := range monitoring.Active(p.samples, monitoring.DefaultRules()) {
				theme.Label(c, theme.Bad, a)
			}
		})
		ui.Spacer(c)
		if ui.Tabs(c, &p.rng, Ranges[0].Label, Ranges[1].Label, Ranges[2].Label).Changed() {
			p.loadHistory()
		}
	})
	if p.streamErr != "" {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Live updates stopped: "+p.streamErr).TextColor(theme.Text(c, theme.Bad)).Shrink(1).Wrap()
			if ui.Button(c, "Reconnect").Clicked() {
				p.stream()
			}
		})
	}
	if p.historyErr != "" {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "History could not load: "+p.historyErr).TextColor(theme.Text(c, theme.Bad)).Shrink(1).Wrap()
			if ui.Button(c, "Reload history").Clicked() {
				p.loadHistory()
			}
		})
	}
	if len(p.samples) == 0 {
		kit.Muted(c, "No samples yet")
		return
	}
	last := p.samples[len(p.samples)-1]
	t := c.Theme()
	percent := chart.NewLinear(0, 100)
	percent.Format = func(v float64) string { return fmt.Sprintf("%.0f%%", v) }
	p.chart(c, fmt.Sprintf("CPU %.0f%%", last.CPU), percent, nil,
		line{t.Accent, true, func(s monitoring.Sample) float64 { return s.CPU }})
	p.chart(c, fmt.Sprintf("Memory %.0f%% · %s / %s", format.Percent(last.MemUsed, last.MemTotal), format.Bytes(last.MemUsed), format.Bytes(last.MemTotal)), percent, nil,
		line{t.Accent, true, func(s monitoring.Sample) float64 { return format.Percent(s.MemUsed, s.MemTotal) }})
	top := 1.0
	for _, s := range p.samples {
		top = max(top, s.NetRx, s.NetTx)
	}
	// The axis counts in the unit the busiest moment needs, so its ticks
	// are round in that unit: 0, 5, 10 KB/s.
	unit, name := 1.0, "B/s"
	for _, u := range []string{"KB/s", "MB/s", "GB/s"} {
		if top < unit*1024 {
			break
		}
		unit, name = unit*1024, u
	}
	rate := chart.NewLinear(0, top/unit).Nice(2)
	rate.Format = func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) + " " + name }
	in := line{t.Accent, false, func(s monitoring.Sample) float64 { return s.NetRx / unit }}
	out := line{t.TextMuted, false, func(s monitoring.Sample) float64 { return s.NetTx / unit }}
	p.chart(c, fmt.Sprintf("Network in %s · out %s", format.Rate(last.NetRx), format.Rate(last.NetTx)), rate, func() {
		ui.Row(c).Gap(12).Children(func() {
			legend(c, in.color, "in")
			legend(c, out.color, "out")
		})
	}, in, out)
	disks(c, last.Disks)
}

// disks is each disk's use in the latest sample: what the disk alert is
// about, which changes too slowly to chart.
func disks(c *ui.Context, ds []monitoring.Disk) {
	if len(ds) == 0 {
		return
	}
	kit.Card(c).Children(func() {
		for _, d := range ds {
			ui.Row(c).Wrap().Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("Disk %s %.0f%%", d.Mount, format.Percent(d.Used, d.Total))).FontWeight(600)
				kit.Muted(c, format.Bytes(d.Used)+" / "+format.Bytes(d.Total))
			})
		}
	})
}

// line is one series of a chart: a figure of each sample, in a color,
// with the area under it filled or not.
type line struct {
	color ui.Color
	area  bool
	of    func(monitoring.Sample) float64
}

// chart draws lines over the samples on y's scale, with its ticks, beside
// the readout, which is the text tests and screen readers get.
func (p *Page) chart(c *ui.Context, readout string, y chart.Linear, key func(), lines ...line) {
	ticks := y.Ticks(2)
	first, last := p.samples[0].Time, p.samples[len(p.samples)-1].Time
	x := chart.NewTime(first, last)
	x.Format = func(t time.Time) string {
		if last.Sub(first) > 36*time.Hour {
			return t.Format("Jan 2")
		}
		return t.Format("15:04")
	}
	xs := make([]float32, len(p.samples))
	for i, s := range p.samples {
		xs[i] = x.At(s.Time)
	}
	if len(xs) == 1 {
		xs[0] = 1
	}
	t := c.Theme()
	kit.Card(c).Gap(16).Children(func() {
		// The readout heads the card, and the plot takes its whole width.
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, readout).FontWeight(600).Wrap()
			if key != nil {
				key()
			}
		})
		{
			axes := chart.Axes{Left: ticks, Label: func(_ chart.Side, tk chart.Tick) {
				kit.Muted(c, tk.Label).FontSize(kit.Rem(c, 11)).NoWrap()
			}}
			if last.After(first) {
				axes.Bottom = x.Ticks(4)
			}
			chart.Plot(c, axes, func(area ui.Element) {
				area.Draw(func(pt *ui.Painter, r ui.Rect) {
					for _, tk := range ticks {
						yy := chart.Y(r, tk.At)
						pt.Line(r.X, yy, r.X+r.W, yy, 1, t.Border)
					}
					for _, l := range lines {
						ys := make([]float32, len(p.samples))
						for i, s := range p.samples {
							ys[i] = min(max(y.At(l.of(s)), 0), 1)
						}
						if l.area {
							pt.FillPath(chart.Area(r, xs, make([]float32, len(xs)), ys, chart.CurveLinear), l.color.Alpha(0.15))
						}
						pt.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 2, l.color)
					}
				})
			}).Label(readout).Height(120).Gap(6)
		}
	})
}

// legend names a series by its color.
func legend(c *ui.Context, color ui.Color, name string) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(10, 10).Radius(3).Background(color)
		kit.Muted(c, name)
	})
}

func (p *Page) plan(c *ui.Context) {
	ui.Text(c, "Renewal plan").FontSize(kit.Rem(c, 17)).FontWeight(700)
	sub, has := p.o.Store.Plan(p.id)
	switch {
	case p.form != nil:
		p.form.View(c)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "Cancel").Clicked() {
				p.form = nil
			}
			if ui.PrimaryButton(c, "Save plan").Disabled(p.planBusy).Clicked() {
				p.savePlan()
			}
		})
	case !has:
		kit.Muted(c, "No plan")
		if ui.Button(c, "Add plan").Clicked() {
			p.form, p.planMsg, p.planErr = planform.New(p.o.Today()), "", ""
		}
	default:
		ui.Text(c, plan.Summary(sub))
		plan.Badge(c, sub, p.o.Today())
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "Edit plan").Clicked() {
				p.form, p.planMsg, p.planErr = planform.Edit(sub), "", ""
			}
			if ui.Button(c, "Mark renewed").Disabled(p.planBusy).Clicked() {
				p.renew()
			}
			// Apart from the others, which it is not one of.
			ui.Spacer(c)
			if kit.DangerButton(c, "Delete plan").Disabled(p.planBusy).Clicked() {
				p.deleting = true
			}
		})
	}
	name := p.id
	if srv, ok := p.o.Store.Server(p.id); ok {
		name = srv.Name
	}
	// Cancel is the default, which Enter clicks: Delete must be chosen.
	if ui.AlertDialog(c, &p.deleting, "Delete "+name+"'s plan?", "VPSGoGo stops reminding you to renew it. You can't undo this.", "Delete", "Cancel") == 0 {
		p.deletePlan()
	}
	if p.planMsg != "" {
		ui.Text(c, p.planMsg).TextColor(theme.Text(c, theme.Good))
	}
	if p.planErr != "" {
		ui.Text(c, p.planErr).TextColor(theme.Text(c, theme.Bad))
	}
	if p.planWarn != "" {
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, p.planWarn).TextColor(theme.Text(c, theme.Warn))
			if ui.Button(c, "Retry sync").Disabled(p.planBusy).Clicked() {
				sync := p.resync
				p.do(func(ctx context.Context) (func(), string, func(context.Context) error, error) {
					return func() {}, "", sync, sync(ctx)
				})
			}
		})
	}
}

// do runs one plan call. A change stored without reaching the agent (a
// *services.SyncError) counts as made: its store update applies, and a
// warning offers sync, which repeats only the sync. Results show only if
// the page still shows this server; the store takes them regardless.
func (p *Page) do(call func(ctx context.Context) (update func(), msg string, sync func(context.Context) error, err error)) {
	p.planBusy, p.planMsg, p.planErr, p.planWarn = true, "", "", ""
	gen := p.gen
	p.o.Runner.Go(func(post func(func())) {
		update, msg, sync, err := call(context.Background())
		post(func() {
			var unsynced *services.SyncError
			if err != nil && !errors.As(err, &unsynced) {
				if gen == p.gen {
					p.planBusy, p.planErr = false, err.Error()
				}
				return
			}
			update()
			if gen != p.gen {
				return
			}
			p.planBusy, p.form, p.planMsg = false, nil, msg
			if unsynced != nil {
				p.planWarn, p.resync = "Saved, but the agent wasn't updated: "+unsynced.Err.Error(), sync
			}
		})
	})
}

func (p *Page) savePlan() {
	s, err := p.form.Plan(p.id)
	if err != nil {
		return // the form shows it
	}
	sync := func(ctx context.Context) error { return p.o.Backend.SavePlan(ctx, s) }
	p.do(func(ctx context.Context) (func(), string, func(context.Context) error, error) {
		return func() { p.o.Store.PutPlan(s) }, "", sync, sync(ctx)
	})
}

func (p *Page) renew() {
	id, b := p.id, p.o.Backend
	p.do(func(ctx context.Context) (func(), string, func(context.Context) error, error) {
		s, err := b.Renew(ctx, id)
		// Saving the renewed plan again syncs it without another cycle.
		sync := func(ctx context.Context) error { return b.SavePlan(ctx, s) }
		return func() { p.o.Store.PutPlan(s) }, "Renewed until " + s.ExpiresAt.String(), sync, err
	})
}

func (p *Page) deletePlan() {
	id, b := p.id, p.o.Backend
	sync := func(ctx context.Context) error { return b.DeletePlan(ctx, id) }
	p.do(func(ctx context.Context) (func(), string, func(context.Context) error, error) {
		return func() { p.o.Store.RemovePlan(id) }, "", sync, sync(ctx)
	})
}

func (p *Page) remove(c *ui.Context, srv fleet.Server) {
	name := srv.Name
	ui.Divider(c)
	// The key the server proved itself with, for checking against the
	// provider's console; rarely needed, so at the end.
	if srv.HostKeyFP != "" {
		kit.Muted(c, "Host key "+srv.HostKeyFP).FontSize(kit.Rem(c, 12)).Wrap()
	}
	if kit.DangerButton(c, "Remove server").AlignSelf(ui.Start).Clicked() {
		p.confirming = true
	}
	if p.removeErr != "" {
		ui.Text(c, p.removeErr).TextColor(theme.Text(c, theme.Bad))
	}
	msg := "VPSGoGo forgets this server, its plan and its SSH key. Once set up, the server allows neither root nor password logins, so without this key nobody can log in over SSH. The server itself keeps running."
	switch {
	case srv.Imported && srv.User == fleet.OpsUser:
		msg = "VPSGoGo forgets this server, its plan and its SSH key. The server keeps running with its own login settings. The gogo user, its sudo rule and gogo-agent stay on it, with your notification tokens, until you remove them."
	case srv.Imported:
		msg = "VPSGoGo forgets this server and its plan. The server keeps running with its own login settings."
	}
	// Cancel is the default, which Enter clicks: Remove must be chosen.
	if ui.AlertDialog(c, &p.confirming, "Remove "+name+"?", msg, "Remove", "Cancel") == 0 {
		id, gen := p.id, p.gen
		p.o.Runner.Go(func(post func(func())) {
			err := p.o.Backend.RemoveServer(context.Background(), id)
			post(func() {
				if err == nil {
					p.o.Store.RemoveServer(id)
				}
				if gen != p.gen {
					return
				}
				if err != nil {
					p.removeErr = err.Error()
					return
				}
				p.Close()
				if p.o.OnRemoved != nil {
					p.o.OnRemoved()
				}
			})
		})
	}
}
