// Package addserver is the add-server wizard: where the server is, its
// host key, an optional renewal plan, then setup (docs/SPEC.md §1.1, §4.1).
// It logs in with the root password only; private-key root login is not
// offered yet.
package addserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/planform"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
)

// Options are what the wizard needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Today   func() renewal.Date
	// OnOpen opens the server set up.
	OnOpen func(id string)
}

type step int

const (
	stepServer step = iota
	stepFingerprint
	stepPlan
	stepSetup
)

// target is where a server is.
type target struct {
	host string
	port int
}

// Page is the wizard's state.
type Page struct {
	o    Options
	step step
	// gen counts Resets: a task's result applies only to the wizard that
	// started it.
	gen int

	name, host, provider string
	port                 float64
	// password is the root password: it is never shown, and is dropped
	// once setup succeeds or the wizard is left.
	password string

	busy bool
	err  string
	// hostErr and portErr say what is wrong with the field, under it.
	hostErr, portErr string
	fingerprint      string
	// probed is the host:port fingerprint belongs to; setup adds that
	// server, whatever the fields say since.
	probed target

	plan     *planform.Form
	withPlan bool

	server    *fleet.Server // stored by AddServer
	planSaved bool
	progress  []provisioning.StepResult
	done      bool
}

// New returns the wizard at its first step.
func New(o Options) *Page {
	p := &Page{o: o}
	p.Reset()
	return p
}

// Reset starts the wizard over and forgets the password.
func (p *Page) Reset() {
	*p = Page{o: p.o, gen: p.gen + 1, port: 22}
}

// View builds the current step.
func (p *Page) View(c *ui.Context) {
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(24).Gap(16).MaxWidth(640).Children(func() {
			ui.Text(c, "Add a server").FontSize(kit.Rem(c, 24)).FontWeight(700)
			switch p.step {
			case stepServer:
				p.serverStep(c)
			case stepFingerprint:
				p.fingerprintStep(c)
			case stepPlan:
				p.planStep(c)
			case stepSetup:
				p.setupStep(c)
			}
			if p.err != "" {
				ui.Text(c, p.err).TextColor(theme.Text(c, theme.Bad)).Wrap()
			}
		})
	})
}

func (p *Page) serverStep(c *ui.Context) {
	ui.Form(c, func() {
		ui.Field(c, "Name", func() { ui.TextInput(c, &p.name).Placeholder("Optional") })
		// The target stays as probed until the probe returns.
		ui.Field(c, "Host", func() { ui.TextInput(c, &p.host).Placeholder("IP address or host name").Disabled(p.busy) }).Error(p.hostErr)
		ui.Field(c, "Port", func() { ui.NumberInput(c, &p.port, 0, 999999, 1).Disabled(p.busy) }).Error(p.portErr)
		ui.Field(c, "Provider", func() { ui.TextInput(c, &p.provider).Placeholder("Optional") })
		ui.Field(c, "Root password", func() { ui.TextInput(c, &p.password).Password() })
	})
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		if kit.GlassButton(c, "Connect").Disabled(p.busy).Clicked() {
			p.connect()
		}
		if p.busy {
			kit.Muted(c, "Connecting…")
		}
	})
}

func (p *Page) connect() {
	host := strings.TrimSpace(p.host)
	p.err, p.hostErr, p.portErr = "", "", ""
	if host == "" {
		p.hostErr = "Enter the server's IP address or host name."
	}
	if p.port < 1 || p.port > 65535 || p.port != float64(int(p.port)) {
		p.portErr = "The port must be between 1 and 65535."
	}
	if p.hostErr != "" || p.portErr != "" {
		return
	}
	p.err, p.busy = "", true
	t, gen := target{host, int(p.port)}, p.gen
	p.o.Runner.Go(func(post func(func())) {
		fp, err := p.o.Backend.Probe(context.Background(), t.host, t.port)
		post(func() {
			if gen != p.gen {
				return
			}
			p.busy = false
			if (target{strings.TrimSpace(p.host), int(p.port)}) != t {
				p.err = "The host or port changed while connecting. Connect again."
				return
			}
			if err != nil {
				p.err = err.Error()
				return
			}
			p.fingerprint, p.probed, p.step = fp, t, stepFingerprint
		})
	})
}

func (p *Page) fingerprintStep(c *ui.Context) {
	ui.Text(c, "Check the server's host key fingerprint").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Muted(c, "Your provider shows it in the server's console. Trust it only if it matches.").Wrap()
	kit.Card(c).Children(func() {
		ui.Text(c, p.fingerprint).FontWeight(600).Wrap()
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, "Back").Clicked() {
			p.step = stepServer
		}
		if kit.GlassButton(c, "Trust this server").Clicked() {
			if p.plan == nil {
				p.plan = planform.New(p.o.Today())
			}
			p.step = stepPlan
		}
	})
}

func (p *Page) planStep(c *ui.Context) {
	ui.Text(c, "Renewal plan").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Muted(c, "VPSGoGo reminds you before it expires. You can add it later.").Wrap()
	p.plan.View(c)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, "Back").Clicked() {
			p.step = stepFingerprint
		}
		// Back goes one way; Skip and Continue, together, the other.
		ui.Spacer(c)
		if ui.Button(c, "Skip").Clicked() {
			p.withPlan = false
			p.startSetup()
		}
		// The server has no ID until setup stores it, so the plan is
		// checked under a stand-in.
		if kit.GlassButton(c, "Continue").Clicked() {
			if _, err := p.plan.Plan("new"); err == nil {
				p.withPlan = true
				p.startSetup()
			}
		}
	})
}

// startSetup runs setup from its first unfinished stage: AddServer, then
// SavePlan, then Provision. A retry never adds the server again.
func (p *Page) startSetup() {
	p.step, p.busy, p.done, p.err, p.progress = stepSetup, true, false, "", nil
	srv, gen := p.server, p.gen
	var plan *renewal.Subscription
	if p.withPlan && !p.planSaved {
		s, err := p.plan.Plan("new")
		if err != nil {
			p.step, p.busy = stepPlan, false
			return
		}
		plan = &s
	}
	n := fleet.NewServer{Name: strings.TrimSpace(p.name), Host: p.probed.host, Port: p.probed.port, Provider: strings.TrimSpace(p.provider)}
	fp, password := p.fingerprint, p.password
	b := p.o.Backend
	p.o.Runner.Go(func(post func(func())) {
		ctx := context.Background()
		// The store learns of what was stored even if the user left; the
		// wizard only of its own setup.
		mine := func(f func()) func() {
			return func() {
				if gen == p.gen {
					f()
				}
			}
		}
		fail := func(err error) { post(mine(func() { p.busy, p.err = false, err.Error() })) }
		if srv == nil {
			s, err := b.AddServer(ctx, n, fp)
			if err != nil {
				fail(err)
				return
			}
			srv = &s
			post(func() { p.o.Store.PutServer(s); mine(func() { p.server = &s })() })
		}
		if plan != nil {
			plan.ServerID = srv.ID
			// A plan stored but not synced is saved: Provision writes the
			// agent's config next, plan included.
			if err := b.SavePlan(ctx, *plan); err != nil && !errors.As(err, new(*services.SyncError)) {
				fail(err)
				return
			}
			saved := *plan
			post(func() { p.o.Store.PutPlan(saved); mine(func() { p.planSaved = true })() })
		}
		err := b.Provision(ctx, srv.ID, password, func(r provisioning.StepResult) {
			post(mine(func() { p.progress = append(p.progress, r) }))
		})
		if err != nil {
			fail(err)
			return
		}
		// Provision switched the login user to gogo.
		done := *srv
		done.User = fleet.OpsUser
		post(func() {
			p.o.Store.PutServer(done)
			mine(func() { p.busy, p.done, p.password, p.server = false, true, "", &done })()
		})
	})
}

func (p *Page) setupStep(c *ui.Context) {
	ui.Text(c, "Setting up").FontSize(kit.Rem(c, 17)).FontWeight(700)
	if p.busy {
		ui.Progress(c, -1).Label("Setup in progress")
	}
	ui.Column(c).Gap(4).Children(func() {
		for i, r := range p.progress {
			line, s := r.Step+": done", theme.Good
			if r.Error != "" {
				line, s = r.Step+": failed", theme.Bad
			}
			ui.Text(c.Key(i), line).TextColor(theme.Text(c, s))
		}
	})
	switch {
	case p.done:
		name := ""
		if p.server != nil {
			name = p.server.Name
		}
		ui.Text(c, "Server ready").FontSize(kit.Rem(c, 17)).FontWeight(700).TextColor(theme.Text(c, theme.Good))
		ui.Text(c, fmt.Sprintf("%s is hardened and reports to VPSGoGo.", name)).Wrap()
		if kit.GlassButton(c, "Open server").Clicked() && p.server != nil && p.o.OnOpen != nil {
			p.o.OnOpen(p.server.ID)
		}
	case !p.busy && p.err != "":
		if ui.PrimaryButton(c, "Retry").AlignSelf(ui.Start).Clicked() {
			p.startSetup()
		}
	}
}
