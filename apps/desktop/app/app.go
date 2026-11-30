// Package app is the desktop app's shell: it loads the fleet, plans and
// settings, and moves between the pages.
package app

import (
	"context"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/addserver"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/dashboard"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/install"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/renewals"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/server"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/settings"
	"github.com/bubbleptr/vpsgogo/apps/desktop/pages/welcome"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/icons"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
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
	routeInstall
)

// App is the shell's state.
type App struct {
	o     Options
	store store.Store
	route route
	// serverID is the server routeServer shows.
	serverID string
	loading  bool
	loadErr  string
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
	install   *install.Page
}

// New returns the app and starts loading its data.
func New(o Options) *App {
	if o.Now == nil {
		o.Now = time.Now
	}
	a := &App{o: o}
	a.dashboard = dashboard.New(dashboard.Options{
		Backend: o.Backend, Runner: o.Runner, Store: &a.store,
		Now: o.Now, Today: a.today,
		OnAdd:     func() { a.navigate(routeAdd) },
		OnOpen:    a.openServer,
		OnInstall: func() { a.navigate(routeInstall) },
	})
	a.add = addserver.New(addserver.Options{
		Backend: o.Backend, Runner: o.Runner, Store: &a.store, Today: a.today,
		OnOpen: a.openServer,
	})
	a.server = server.New(server.Options{
		Backend: o.Backend, Runner: o.Runner, Store: &a.store, Now: o.Now, Today: a.today,
		OnRemoved: func() { a.navigate(routeDashboard) },
	})
	a.install = install.New(install.Options{Backend: o.Backend, Runner: o.Runner, Store: &a.store,
		OnCancel:    func() { a.navigate(routeDashboard) },
		OnInstalled: func(id string) { a.server.Installed(id) }})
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
	case routeInstall:
		if a.route != routeInstall {
			a.install.Open()
		}
	}
	a.route = r
}

func (a *App) openServer(id string) {
	a.navigate(routeServer)
	a.serverID = id
	a.server.Open(id)
}

// navIDs are the sidebar's pages; adding a server selects none.
var navIDs = map[route]string{routeDashboard: "dashboard", routeRenewals: "renewals", routeSettings: "settings"}

// serverItem is the sidebar's item for server id, under Servers.
const serverItem = "server:"

// selectedItem is the sidebar item of what the window shows.
func (a *App) selectedItem() string {
	if a.route == routeServer {
		return serverItem + a.serverID
	}
	return navIDs[a.route]
}

// choose shows the sidebar item id, which the user chose.
func (a *App) choose(id string) {
	if srv, ok := strings.CutPrefix(id, serverItem); ok {
		a.openServer(srv)
		return
	}
	for r, nav := range navIDs {
		if nav == id {
			a.navigate(r)
		}
	}
}

// View builds the window's content: the sidebar, and the page beside it.
// The window has no title bar: the window controls sit over the view, the
// sidebar starts under them, and the band above the page drags the window.
func (a *App) View(c *ui.Context) {
	t := c.Theme()
	bar := c.TitleBar()
	// The sidebar's material shows where the view draws no background.
	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Background(ui.Transparent)
	}
	if a.welcoming && a.store.Loaded {
		ui.Column(c).Fill().Background(t.Background).Children(func() {
			dragBand(c, bar)
			ui.Column(c).Grow(1).MinHeight(0).Children(func() { a.welcome.View(c) })
		})
		return
	}
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		side := ui.Column(c).Width(200).Shrink(0)
		if !vibrant {
			side.Background(t.Surface)
		}
		side.Children(func() {
			ui.Box(c).Height(bar.Bottom).Shrink(0).DragWindow()
			selected := a.selectedItem()
			nav := ui.Sidebar(c, &selected, func() {
				ui.SidebarItem(c, "dashboard", icons.Dashboard, "Dashboard")
				ui.SidebarItem(c, "renewals", icons.Calendar, "Renewals")
				ui.SidebarItem(c, "settings", icons.Settings, "Settings")
				if len(a.store.Servers) > 0 {
					ui.SidebarSection(c, "Servers", nil, func() {
						for _, srv := range a.store.Servers {
							ui.SidebarItem(c.Key(srv.ID), serverItem+srv.ID, icons.Server, srv.Name)
						}
					})
				}
			}).Grow(1).Label("Pages")
			if vibrant {
				nav.Background(ui.Transparent)
			}
			if nav.Changed() {
				a.choose(selected)
			}
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Background(t.Background).Children(func() {
			dragBand(c, bar)
			ui.Column(c).Grow(1).MinHeight(0).Children(func() {
				switch {
				case a.loadErr != "":
					ui.Column(c).Padding(32).Gap(12).Children(func() {
						ui.Text(c, "VPSGoGo could not load your servers").FontWeight(700)
						kit.Status(c, theme.Bad, a.loadErr)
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
	})
}

// dragBand is the strip above a page that moves the window, in place of
// a title bar: as tall as the window controls, less the page's own top
// padding, so that the heading sits just under them. It is empty in full
// screen, where the controls hide.
func dragBand(c *ui.Context, bar ui.TitleBar) {
	if h := bar.Bottom - pageTopPadding; h > 0 {
		ui.Box(c).Height(h).Shrink(0).DragWindow()
	}
}

// pageTopPadding is the part of a page's top padding (24) that may sit
// beside the window controls.
const pageTopPadding = 16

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
	case routeInstall:
		a.install.View(c)
	}
}
