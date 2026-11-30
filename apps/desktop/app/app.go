// Package app is the desktop app's shell: it loads the fleet, plans and
// settings, and moves between the pages.
package app

import (
	"context"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/addserver"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/dashboard"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/renewals"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/server"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/settings"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/welcome"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
)

// Options are what the app runs on.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Info    services.AppInfo
	Now     func() time.Time // calendar "today"; default time.Now
}

type route int

const (
	routeDashboard route = iota
	routeRenewals
	routeSettings
	routeServer
	routeAdd
)

// App is the shell's state.
type App struct {
	o       Options
	store   store.Store
	route   route
	loading bool
	loadErr string
	// stale is set by a refresh that came before the first load landed;
	// the load may hold an older fleet, so it refreshes again.
	stale bool
	// welcoming shows the first-run wizard instead of the pages. The first
	// load decides it, and only the wizard ends it: servers the user's
	// agent imports during the wizard do not.
	welcoming bool

	dashboard *dashboard.Page
	add       *addserver.Page
	server    *server.Page
	renewals  *renewals.Page
	settings  *settings.Page
	welcome   *welcome.Page
}

// New returns the app and starts loading its data.
func New(o Options) *App {
	if o.Now == nil {
		o.Now = time.Now
	}
	a := &App{o: o}
	a.dashboard = dashboard.New(dashboard.Options{
		Info: o.Info, Backend: o.Backend, Runner: o.Runner, Store: &a.store,
		Now: o.Now, Today: a.today,
		OnAdd:  func() { a.navigate(routeAdd) },
		OnOpen: a.openServer,
	})
	a.add = addserver.New(addserver.Options{
		Backend: o.Backend, Runner: o.Runner, Store: &a.store, Today: a.today,
		OnOpen: a.openServer,
	})
	a.server = server.New(server.Options{
		Backend: o.Backend, Runner: o.Runner, Store: &a.store, Now: o.Now, Today: a.today,
		OnRemoved: func() { a.navigate(routeDashboard) },
	})
	a.renewals = renewals.New(renewals.Options{Backend: o.Backend, Runner: o.Runner, Store: &a.store, Today: a.today})
	a.settings = settings.New(settings.Options{Backend: o.Backend, Runner: o.Runner, Store: &a.store, Info: o.Info})
	a.welcome = welcome.New(welcome.Options{Backend: o.Backend, Runner: o.Runner, Store: &a.store, Info: o.Info,
		OnDone: func(add bool) {
			a.welcoming = false
			if add {
				a.navigate(routeAdd)
			} else {
				a.navigate(routeDashboard)
			}
		}})
	a.load()
	return a
}

// today is the date in the user's timezone, or the system's.
func (a *App) today() renewal.Date {
	now := a.o.Now()
	if tz := a.store.Settings.Timezone; tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			now = now.In(loc)
		}
	}
	return renewal.DateOf(now)
}

func (a *App) load() {
	a.loading, a.loadErr = true, ""
	b := a.o.Backend
	a.o.Runner.Go(func(post func(func())) {
		ctx := context.Background()
		servers, err := b.Servers(ctx)
		if err != nil {
			post(func() { a.loading, a.loadErr = false, err.Error() })
			return
		}
		plans, err := b.Plans(ctx)
		if err != nil {
			post(func() { a.loading, a.loadErr = false, err.Error() })
			return
		}
		s, err := b.Settings(ctx)
		if err != nil {
			post(func() { a.loading, a.loadErr = false, err.Error() })
			return
		}
		onboarded, err := b.Onboarded(ctx)
		if err != nil {
			post(func() { a.loading, a.loadErr = false, err.Error() })
			return
		}
		post(func() {
			a.loading = false
			a.store = store.Store{Loaded: true, Servers: servers, Plans: plans, Settings: s}
			if !onboarded && !a.welcoming {
				a.welcoming = true
				a.welcome.Open()
			}
			if a.stale {
				a.stale = false
				a.Refresh()
			}
			if a.route == routeSettings {
				a.settings.Open() // its draft was taken from nothing
			}
		})
	})
}

// Refresh reloads the fleet and its plans, as after the user's agent
// registered a server. It may be called from any goroutine.
func (a *App) Refresh() {
	b := a.o.Backend
	a.o.Runner.Go(func(post func(func())) {
		ctx := context.Background()
		servers, err := b.Servers(ctx)
		if err != nil {
			return // the next refresh or restart catches up
		}
		plans, err := b.Plans(ctx)
		if err != nil {
			return
		}
		post(func() {
			if !a.store.Loaded {
				a.stale = true
				return
			}
			a.store.Servers, a.store.Plans = servers, plans
		})
	})
}

// navigate leaves the current page and shows r.
func (a *App) navigate(r route) {
	switch a.route {
	case routeServer:
		if r != routeServer {
			a.server.Close()
		}
	case routeAdd:
		if r != routeAdd {
			a.add.Reset() // forgets the root password
		}
	}
	switch r {
	case routeDashboard:
		a.dashboard.Opened()
	case routeSettings:
		if a.route != routeSettings {
			a.settings.Open()
		}
	}
	a.route = r
}

func (a *App) openServer(id string) {
	a.navigate(routeServer)
	a.server.Open(id)
}

// navIDs are the sidebar's items; a server's page and the wizard select
// none, so that choosing Dashboard from them is a change.
var navIDs = map[route]string{routeDashboard: "dashboard", routeRenewals: "renewals", routeSettings: "settings"}

// View builds the window's content: the sidebar, and the page beside it.
func (a *App) View(c *ui.Context) {
	if a.welcoming && a.store.Loaded {
		a.welcome.View(c)
		return
	}
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		selected := navIDs[a.route]
		nav := ui.Sidebar(c, &selected, func() {
			ui.SidebarItem(c, "dashboard", nil, "Dashboard")
			ui.SidebarItem(c, "renewals", nil, "Renewals")
			ui.SidebarItem(c, "settings", nil, "Settings")
		}).Width(200)
		if nav.Changed() {
			for r, id := range navIDs {
				if id == selected {
					a.navigate(r)
				}
			}
		}
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			switch {
			case a.loadErr != "":
				ui.Column(c).Padding(32).Gap(12).Children(func() {
					ui.Text(c, "VPSGoGo could not load your servers").FontWeight(700)
					ui.Text(c, a.loadErr).TextColor(theme.Text(c, theme.Bad))
					if ui.Button(c, "Try again").Clicked() {
						a.load()
					}
				})
			case !a.store.Loaded:
				ui.Text(c, "Loading…").Padding(32)
			default:
				a.page(c)
			}
		})
	})
}

func (a *App) page(c *ui.Context) {
	switch a.route {
	case routeDashboard:
		a.dashboard.View(c)
	case routeRenewals:
		a.renewals.View(c)
	case routeSettings:
		a.settings.View(c)
	case routeServer:
		a.server.View(c)
	case routeAdd:
		a.add.View(c)
	}
}
