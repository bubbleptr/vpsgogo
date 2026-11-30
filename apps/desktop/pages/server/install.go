package server

import (
	"context"
	"fmt"

	"github.com/bubbleptr/vpsgogo/apps/desktop/features/installmonitoring"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/egoist/mygo/ui"
)

// install is installing monitoring on an imported server (docs/SPEC.md
// §4.1.1): the host key to confirm, then the steps.
type install struct {
	fingerprint string // probed, for the user to confirm
	// agentErr is why the ssh-agent can't log in yet, found before the
	// server is contacted.
	agentErr  error
	confirmed bool
	busy      bool
	err       string
	failure   error // the install's error, err as it was returned
	progress  []provisioning.StepResult
}

// notMonitored is the monitoring section of a server without gogo-agent.
func (p *Page) notMonitored(c *ui.Context, srv fleet.Server) {
	ui.Text(c, "Monitoring").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Muted(c, "Not set up yet, so there are no metrics.").Wrap()
	if !srv.Imported {
		return // the add-server wizard sets those up
	}
	in := p.inst
	switch {
	case in == nil:
		if kit.GlassButton(c, "Install monitoring").AlignSelf(ui.Start).Clicked() {
			p.probe(srv)
		}
	case in.agentErr != nil:
		check, cancel := installmonitoring.AgentHelp(c, in.agentErr, srv.User, srv.Name)
		if cancel {
			p.inst = nil
		}
		if check {
			p.probe(srv)
		}
	case in.fingerprint == "":
		if in.busy {
			kit.Muted(c, "Connecting…")
		}
	case !in.confirmed:
		p.confirmInstall(c, srv)
	default:
		p.installProgress(c, srv)
	}
	if in != nil && in.err != "" && in.fingerprint == "" { // the probe failed
		ui.Text(c, in.err).TextColor(theme.Text(c, theme.Bad)).Wrap()
		if !in.busy && ui.Button(c, "Try again").AlignSelf(ui.Start).Clicked() {
			p.probe(srv)
		}
	}
}

// probe checks the ssh-agent, which nothing works without, and then reads
// the server's host key for the user to confirm.
func (p *Page) probe(srv fleet.Server) {
	in := &install{busy: true}
	p.inst = in
	gen := p.gen
	p.o.Runner.Go(func(post func(func())) {
		ctx := context.Background()
		if err := p.o.Backend.CheckSSHAgent(ctx); err != nil {
			post(func() {
				if gen == p.gen {
					in.busy, in.agentErr = false, err
				}
			})
			return
		}
		fp, err := p.o.Backend.Probe(ctx, srv.Host, srv.Port)
		post(func() {
			if gen != p.gen {
				return
			}
			in.busy = false
			switch {
			case err != nil:
				in.err = err.Error()
			case srv.HostKeyFP != "" && fp != srv.HostKeyFP:
				in.err = fmt.Sprintf("The server's host key is now %s, not the %s you confirmed before. It was reinstalled, or someone is in the middle.", fp, srv.HostKeyFP)
			default:
				in.fingerprint = fp
			}
		})
	})
}

func (p *Page) confirmInstall(c *ui.Context, srv fleet.Server) {
	in := p.inst
	ui.Text(c, "Check the server's host key fingerprint").FontWeight(600)
	kit.Muted(c, "Your provider shows it in the server's console, and ssh-keyscan on a machine you trust prints it. Trust it only if it matches.").Wrap()
	kit.Card(c).Children(func() {
		ui.Text(c, in.fingerprint).FontWeight(600).Wrap()
	})
	ui.Text(c, fmt.Sprintf("VPSGoGo logs in as %s with the keys in your ssh-agent. It adds a gogo user with password-less sudo and a key that VPSGoGo keeps, and installs gogo-agent. It leaves SSH, the firewall and updates as they are. Your notification channels' tokens are copied to the server so it can alert you.", srv.User)).Wrap()
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c, "Cancel").Clicked() {
			p.inst = nil
		}
		if kit.GlassButton(c, "Trust and install").Clicked() {
			in.confirmed = true
			p.runInstall(srv.ID)
		}
	})
}

func (p *Page) runInstall(id string) {
	in := p.inst
	in.busy, in.err, in.progress = true, "", nil
	fp := in.fingerprint
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.InstallMonitoring(context.Background(), id, fp, func(r provisioning.StepResult) {
			post(func() { in.progress = append(in.progress, r) })
		})
		post(func() {
			in.busy = false
			if err != nil {
				in.err, in.failure = err.Error(), err
				return
			}
			if srv, ok := p.o.Store.Server(id); ok {
				srv.User, srv.HostKeyFP = fleet.OpsUser, fp
				p.o.Store.PutServer(srv)
			}
			p.Installed(id)
		})
	})
}

func (p *Page) installProgress(c *ui.Context, srv fleet.Server) {
	in := p.inst
	if in.busy {
		ui.Progress(c, -1).Label("Installing monitoring")
	}
	ui.Column(c).Gap(4).Children(func() {
		for i, r := range in.progress {
			line, s := r.Step+": done", theme.Good
			if r.Error != "" {
				line, s = r.Step+": failed", theme.Bad
			}
			ui.Text(c.Key(i), line).TextColor(theme.Text(c, s))
		}
	})
	if !in.busy && in.err != "" {
		if fix := installmonitoring.Fix(in.failure, srv); fix != "" {
			ui.Text(c, fix).TextColor(theme.Text(c, theme.Bad)).Wrap()
			kit.Muted(c, in.err).FontSize(kit.Rem(c, 12)).Wrap().Selectable()
		} else {
			ui.Text(c, in.err).TextColor(theme.Text(c, theme.Bad)).Wrap()
		}
		if ui.PrimaryButton(c, "Retry install").AlignSelf(ui.Start).Clicked() {
			p.runInstall(srv.ID)
		}
	}
}

// Installed starts the metrics of server id, which monitoring was just
// installed on, if the page shows it: after its own install, which the page
// may have been left and opened again since, or after the batch install.
func (p *Page) Installed(id string) {
	if p.shown && p.id == id && p.cancel == nil {
		p.inst = nil
		p.loadHistory()
		p.stream()
	}
}
