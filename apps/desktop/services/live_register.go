package services

import (
	"context"
	"errors"

	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"golang.org/x/crypto/ssh"

	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
)

// OnChange sets f, which is called after the user's agent changed the
// fleet (docs/SPEC.md §4.1.1) so the app reloads it. Set it before
// StartMCP; f is called from the MCP server's goroutines.
func (l *Live) OnChange(f func()) { l.onChange = f }

// Register stores an imported server, and plan with it when not nil. A
// plan that would not be stored keeps the server from being stored too.
func (l *Live) Register(ctx context.Context, r fleet.Registration, plan *renewal.Subscription) (fleet.Server, error) {
	if plan != nil {
		p := *plan
		p.ServerID = "new" // checked before there is an ID
		if err := p.Validate(); err != nil {
			return fleet.Server{}, err
		}
	}
	s, err := l.fleet.Register(ctx, r)
	if err != nil {
		return fleet.Server{}, err
	}
	if plan != nil {
		p := *plan
		p.ServerID = s.ID
		if err := l.plans.Put(ctx, p); err != nil {
			return fleet.Server{}, errors.Join(err, l.fleet.Delete(ctx, s.ID))
		}
	}
	if l.onChange != nil {
		l.onChange()
	}
	return s, nil
}

// InstallMonitoring pins the host key the user confirmed, then installs
// gogo and gogo-agent on imported server id without hardening it
// (docs/SPEC.md §4.1.1), logging in through the user's ssh-agent.
func (l *Live) InstallMonitoring(ctx context.Context, id, fingerprint string, progress func(provisioning.StepResult)) error {
	defer l.locks.lock(id)() // it uploads agent.json and notify.json too
	if err := l.fleet.PinHostKey(ctx, id, fingerprint); err != nil {
		return err
	}
	srv, err := l.fleet.Get(ctx, id)
	if err != nil {
		return err
	}
	var auth ssh.AuthMethod
	if srv.User != provisioning.OpsUser { // a rerun logs in as gogo
		a, closer, err := sshx.AgentAuth(ctx, l.sshAuthSock)
		if err != nil {
			return err
		}
		defer closer.Close()
		auth = a
	}
	config, err := l.agentConfig(ctx, srv)
	if err != nil {
		return err
	}
	notifyJSON, err := l.notifyConfig()
	if err != nil {
		return err
	}
	p := l.provisioner()
	p.Progress = progress
	p.Agent = &provisioning.AgentInstall{Binary: l.agentBinary, Config: config, Notify: notifyJSON}
	return p.InstallMonitoring(ctx, id, auth)
}
