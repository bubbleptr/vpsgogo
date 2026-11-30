// Package install is the page that installs monitoring on every imported
// server that has none yet, after the user trusted each host key
// (docs/SPEC.md §4.1.1). It runs the same steps as a server's own page.
package install

import (
	"context"
	"fmt"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/installmonitoring"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/egoist/mygo/ui"
)

// Options are what the page needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	// OnCancel leaves the page.
	OnCancel func()
	// OnInstalled tells of a server monitoring was just installed on, so a
	// page showing it can start its metrics.
	OnInstalled func(id string)
}

type state int

const (
	idle state = iota
	running
	installed
	failed
)

// row is one server to install on.
type row struct {
	srv      fleet.Server
	probing  bool
	fp       string // the host key, for the user to trust
	probeErr string
	chosen   bool
	state    state
	steps    []provisioning.StepResult
	err      error
}

// Page is the page's state.
type Page struct {
	o        Options
	gen      int // a new Open drops what the last one still had coming
	checking bool
	agentErr error
	rows     []*row
	busy     bool // installs are running
}

// New returns the page; Open fills it.
func New(o Options) *Page { return &Page{o: o} }

// Open lists the servers waiting for monitoring, checks the ssh-agent and
// reads each server's host key. It installs nothing.
func (p *Page) Open() {
	if p.busy {
		return // the installs under way stay on the page
	}
	p.gen++
	p.rows, p.agentErr, p.checking = nil, nil, true
	for _, srv := range p.o.Store.Servers {
		if installmonitoring.Waiting(srv) {
			p.rows = append(p.rows, &row{srv: srv, probing: true})
		}
	}
	gen, rows := p.gen, p.rows
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.CheckSSHAgent(context.Background())
		post(func() {
			if gen != p.gen {
				return
			}
			p.checking, p.agentErr = false, err
			if err == nil {
				for _, r := range rows {
					p.probe(gen, r)
				}
			}
		})
	})
}

func (p *Page) probe(gen int, r *row) {
	srv := r.srv
	p.o.Runner.Go(func(post func(func())) {
		fp, err := p.o.Backend.Probe(context.Background(), srv.Host, srv.Port)
		post(func() {
			if gen != p.gen {
				return
			}
			r.probing = false
			switch {
			case err != nil:
				r.probeErr = err.Error()
			case srv.HostKeyFP != "" && fp != srv.HostKeyFP:
				r.probeErr = fmt.Sprintf("The host key is now %s, not the %s you confirmed before. It was reinstalled, or someone is in the middle.", fp, srv.HostKeyFP)
			default:
				r.fp, r.chosen = fp, true
			}
		})
	})
}

// install runs the installs of rows one after another, each with the host
// key the user trusted. One that fails leaves the rest to go on. The
// store learns of each server installed even if the page was left.
func (p *Page) install(rows []*row) {
	if len(rows) == 0 {
		return
	}
	p.busy = true
	for _, r := range rows {
		r.state, r.steps, r.err = idle, nil, nil
	}
	p.o.Runner.Go(func(post func(func())) {
		for _, r := range rows {
			id, fp := r.srv.ID, r.fp
			post(func() { r.state = running })
			err := p.o.Backend.InstallMonitoring(context.Background(), id, fp, func(s provisioning.StepResult) {
				post(func() { r.steps = append(r.steps, s) })
			})
			post(func() {
				if err != nil {
					r.state, r.err = failed, err
					return
				}
				r.state, r.chosen = installed, false
				if srv, ok := p.o.Store.Server(id); ok {
					srv.User, srv.HostKeyFP = fleet.OpsUser, fp
					p.o.Store.PutServer(srv)
				}
				if p.o.OnInstalled != nil {
					p.o.OnInstalled(id)
				}
			})
		}
		post(func() { p.busy = false })
	})
}

// chosen are the servers the user picked that have not been tried yet.
func (p *Page) chosen() []*row {
	var out []*row
	for _, r := range p.rows {
		if r.chosen && r.fp != "" && r.state == idle {
			out = append(out, r)
		}
	}
	return out
}

// failed are the picked servers whose install failed, for Retry failed.
func (p *Page) failed() []*row {
	var out []*row
	for _, r := range p.rows {
		if r.state == failed && r.chosen {
			out = append(out, r)
		}
	}
	return out
}

// View builds the page.
func (p *Page) View(c *ui.Context) {
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(24).Gap(16).MaxWidth(760).Children(func() {
			ui.Text(c, "Install monitoring").FontSize(kit.Rem(c, 24)).FontWeight(700)
			switch {
			case p.checking:
				kit.Muted(c, "Checking your ssh-agent…")
			case p.agentErr != nil:
				check, cancel := installmonitoring.AgentHelp(c, p.agentErr, "each server's login user", "these servers")
				if check {
					p.Open()
				}
				if cancel && p.o.OnCancel != nil {
					p.o.OnCancel()
				}
			case len(p.rows) == 0:
				kit.Muted(c, "Every server you imported has monitoring.")
			default:
				p.list(c)
			}
		})
	})
}

func (p *Page) list(c *ui.Context) {
	kit.Muted(c, "Check each host key against your provider's console, or ssh-keyscan on a machine you trust, and leave out any that doesn't match. "+
		"VPSGoGo logs in as the user shown with the keys in your ssh-agent, adds a gogo user with password-less sudo and a key that VPSGoGo keeps, and installs gogo-agent. "+
		"It leaves SSH, the firewall and updates as they are. Your notification channels' tokens are copied to each server so it can alert you.").Wrap()
	for _, r := range p.rows {
		kit.Card(c.Key(r.srv.ID)).Children(func() { p.row(c, r) })
	}
	ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		if n := len(p.chosen()); n > 0 && !p.busy {
			if kit.GlassButton(c, "Trust and install on "+servers(n)).Clicked() {
				p.install(p.chosen())
			}
		}
		if f := p.failed(); len(f) > 0 && !p.busy {
			if ui.Button(c, "Retry failed").Clicked() {
				p.install(f)
			}
		}
		if p.busy {
			ui.Progress(c, -1).Label("Installing monitoring")
		}
	})
}

func (p *Page) row(c *ui.Context, r *row) {
	where := fmt.Sprintf("%s@%s:%d", r.srv.User, r.srv.Host, r.srv.Port)
	switch {
	case r.state == installed:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, r.srv.Name).FontWeight(600)
			theme.Label(c, theme.Good, "Installed")
		})
	case r.fp == "":
		ui.Text(c, r.srv.Name).FontWeight(600)
	default:
		ui.Checkbox(c, &r.chosen, r.srv.Name).Disabled(p.busy)
	}
	kit.Muted(c, where)
	switch {
	case r.probing:
		kit.Muted(c, "Connecting…")
	case r.probeErr != "":
		ui.Text(c, r.probeErr).TextColor(theme.Text(c, theme.Bad)).Wrap()
	case r.state != installed:
		ui.Text(c, r.fp).Font("monospace").Wrap().Selectable()
	}
	switch r.state {
	case running:
		step := "Connecting"
		if n := len(r.steps); n > 0 {
			step = "Done: " + r.steps[n-1].Step
		}
		kit.Muted(c, step+"…")
	case failed:
		if fix := installmonitoring.Fix(r.err, r.srv); fix != "" {
			ui.Text(c, fix).TextColor(theme.Text(c, theme.Bad)).Wrap()
			kit.Muted(c, r.err.Error()).FontSize(kit.Rem(c, 12)).Wrap().Selectable()
		} else {
			ui.Text(c, r.err.Error()).TextColor(theme.Text(c, theme.Bad)).Wrap()
		}
	}
}

func servers(n int) string {
	if n == 1 {
		return "1 server"
	}
	return fmt.Sprintf("%d servers", n)
}
