// Package renewals is the renewal calendar: the month's expiry days, every
// plan by days left, and what falls due this month and this year
// (docs/SPEC.md §4.3).
package renewals

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/plan"
	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/icons"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
)

// Options are what the page needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Today   func() renewal.Date
}

// Page is the renewals page's state.
type Page struct {
	o Options
	// month is the first day of the month the calendar shows; zero shows
	// today's.
	month renewal.Date
	msg   string
	err   string
	busy  bool
	// warn says a renewal was stored but did not reach syncID's agent.
	warn   string
	syncID string
}

// New returns the page.
func New(o Options) *Page { return &Page{o: o} }

// View builds the page.
func (p *Page) View(c *ui.Context) {
	today := p.o.Today()
	if p.month.IsZero() {
		p.month = renewal.Date{Year: today.Year, Month: today.Month, Day: 1}
	}
	plans := slices.Clone(p.o.Store.Plans)
	slices.SortStableFunc(plans, func(a, b renewal.Subscription) int { return a.DaysLeft(today) - b.DaysLeft(today) })
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(24).Gap(16).Children(func() {
			ui.Text(c, "Renewals").FontSize(kit.Rem(c, 24)).FontWeight(700)
			p.spend(c, plans, today)
			kit.Card(c).AlignSelf(ui.Start).Children(func() {
				p.calendar(c, plans, today)
			})
			p.list(c, plans, today)
		})
	})
}

func (p *Page) spend(c *ui.Context, plans []renewal.Subscription, today renewal.Date) {
	monthStart, monthEnd := plan.Month(today)
	yearStart := renewal.Date{Year: today.Year, Month: time.January, Day: 1}
	yearEnd := renewal.Date{Year: today.Year, Month: time.December, Day: 31}
	// As the dashboard's figures.
	ui.Row(c).Wrap().Gap(12).Children(func() {
		for _, s := range []struct{ caption, value string }{
			{"Spend this month", amounts(renewal.Spend(plans, monthStart, monthEnd))},
			{"Spend this year", amounts(renewal.Spend(plans, yearStart, yearEnd))},
		} {
			ui.Box(c.Key(s.caption)).Width(220).Grow(1).Children(func() {
				kit.Stat(c, s.caption, s.value, "")
			})
		}
	})
}

func amounts(as []renewal.Amount) string {
	if s := plan.Amounts(as); s != "" {
		return s
	}
	return "Nothing due"
}

func (p *Page) calendar(c *ui.Context, plans []renewal.Subscription, today renewal.Date) {
	first := time.Date(p.month.Year, p.month.Month, 1, 0, 0, 0, 0, time.UTC)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, first.Format("January 2006")).FontSize(kit.Rem(c, 17)).FontWeight(700).Grow(1)
		// Arrows, named for assistive technology and tests, so they do not
		// outweigh the month they move.
		if ui.Button(c, "").Label("Previous month").Children(func() { ui.Icon(c, icons.ChevronLeft).Width(kit.Rem(c, 16)).Height(kit.Rem(c, 16)) }).Clicked() {
			p.month = renewal.DateOf(first.AddDate(0, -1, 0))
		}
		if ui.Button(c, "").Label("Next month").Children(func() { ui.Icon(c, icons.ChevronRight).Width(kit.Rem(c, 16)).Height(kit.Rem(c, 16)) }).Clicked() {
			p.month = renewal.DateOf(first.AddDate(0, 1, 0))
		}
	})
	expiring := map[renewal.Date][]renewal.Subscription{}
	for _, s := range plans {
		expiring[s.ExpiresAt] = append(expiring[s.ExpiresAt], s)
	}
	const cell = 48
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(4).Children(func() {
			for _, wd := range []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"} {
				kit.Muted(c, wd).FontSize(kit.Rem(c, 12)).Width(cell).TextAlign(ui.Center)
			}
		})
		start := first.AddDate(0, 0, -int(first.Weekday()))
		for week := range 6 {
			ui.Row(c.Key(week)).Gap(4).Children(func() {
				for wd := range 7 {
					day := start.AddDate(0, 0, week*7+wd)
					p.day(c.Key(wd), day, expiring[renewal.DateOf(day)], today)
				}
			})
		}
	})
}

func (p *Page) day(c *ui.Context, day time.Time, subs []renewal.Subscription, today renewal.Date) {
	box := ui.Column(c).Width(48).Height(44).Radius(8).Padding(4).AlignItems(ui.Center).Justify(ui.Center)
	d := renewal.DateOf(day)
	inMonth := day.Month() == p.month.Month
	t := c.Theme()
	text := t.Text
	name := "" // whose plan renews on the day
	if len(subs) > 0 && inMonth {
		// A plan that renews in time marks its day in the accent; one due
		// soon or too late in its status's color.
		fill, urgency := t.Accent, renewal.Calm
		text = t.AccentText
		for _, s := range subs {
			urgency = max(urgency, s.Urgency(today))
		}
		switch urgency {
		case renewal.Overdue:
			fill, text = theme.Fill(c, theme.Bad)
		case renewal.Soon:
			fill, text = theme.Fill(c, theme.Warn)
		}
		color := fill
		names := make([]string, len(subs))
		for i, s := range subs {
			names[i] = p.o.Store.Name(s.ServerID)
		}
		box.Background(color).Label(fmt.Sprintf("%s: %s expires", day.Format("January 2, 2006"), strings.Join(names, ", ")))
		// The day says whose plan it is, not only its color: the first
		// server's name, and how many more.
		name = names[0]
		if len(names) > 1 {
			name += fmt.Sprintf(" +%d", len(names)-1)
		}
	}
	isToday := d == today
	if isToday {
		// Today is found, not shouted: a light fill where no plan marks it.
		if name == "" {
			box.Background(t.SurfaceHover)
		} else {
			box.Border(1, t.Text)
		}
	}
	box.Children(func() {
		if !inMonth {
			text = t.TextMuted
		}
		n := ui.Text(c, fmt.Sprint(day.Day())).TextColor(text)
		if isToday {
			n.FontWeight(700)
		}
		if name != "" {
			ui.Text(c, name).FontSize(kit.Rem(c, 11)).TextColor(text).SingleLine().MaxWidth(40)
		}
	})
}

func (p *Page) list(c *ui.Context, plans []renewal.Subscription, today renewal.Date) {
	ui.Text(c, "Plans").FontSize(kit.Rem(c, 17)).FontWeight(700)
	if len(plans) == 0 {
		kit.Muted(c, "No plans yet")
	}
	if p.msg != "" {
		kit.Status(c, theme.Good, p.msg)
	}
	if p.err != "" {
		kit.Status(c, theme.Bad, p.err)
	}
	if p.warn != "" {
		ui.Row(c).Gap(12).Children(func() {
			kit.Status(c, theme.Warn, p.warn)
			if ui.Button(c, "Retry sync").Disabled(p.busy).Clicked() {
				p.retrySync()
			}
		})
	}
	for _, s := range plans {
		name := p.o.Store.Name(s.ServerID)
		kit.Card(c.Key(s.ServerID)).Children(func() {
			ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Width(240).Children(func() {
					ui.Text(c, name).FontWeight(700)
					kit.Muted(c, plan.Summary(s)).Wrap()
				})
				plan.Badge(c, s, today)
				if ui.Button(c, "Mark renewed").Label("Mark " + name + " renewed").Disabled(p.busy).Clicked() {
					p.renew(s.ServerID, name)
				}
			})
		})
	}
}

func (p *Page) renew(id, name string) {
	p.busy, p.msg, p.err, p.warn = true, "", "", ""
	p.o.Runner.Go(func(post func(func())) {
		s, err := p.o.Backend.Renew(context.Background(), id)
		post(func() {
			p.busy = false
			// A renewal that did not sync was stored all the same: show it,
			// or renewing again would add another cycle.
			var unsynced *services.SyncError
			if err != nil && !errors.As(err, &unsynced) {
				p.err = err.Error()
				return
			}
			p.o.Store.PutPlan(s)
			p.msg = fmt.Sprintf("%s renewed until %s", name, s.ExpiresAt)
			if unsynced != nil {
				p.warn, p.syncID = "Saved, but the agent wasn't updated: "+unsynced.Err.Error(), id
			}
		})
	})
}

// retrySync saves the stored plan again, which syncs it without renewing.
func (p *Page) retrySync() {
	s, ok := p.o.Store.Plan(p.syncID)
	if !ok {
		p.warn = ""
		return
	}
	p.busy, p.err = true, ""
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.SavePlan(context.Background(), s)
		post(func() {
			p.busy = false
			var unsynced *services.SyncError
			switch {
			case errors.As(err, &unsynced):
				p.warn = "Saved, but the agent wasn't updated: " + unsynced.Err.Error()
			case err != nil:
				p.err = err.Error()
			default:
				p.warn = ""
			}
		})
	})
}
