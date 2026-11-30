package provisioning

import (
	"context"
	"errors"
	"fmt"

	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"golang.org/x/crypto/ssh"
)

// ErrNoSudo means the user an imported server logs in as is neither root
// nor allowed password-less sudo, which installing monitoring needs.
var ErrNoSudo = errors.New("provisioning: the login user needs password-less sudo")

// ErrLoginRefused means the server refused the login as its own user with
// the keys VPSGoGo was given: the user's ssh-agent holds none it accepts.
var ErrLoginRefused = errors.New("provisioning: the server refused the login")

// monitoringPackages is all InstallMonitoring may install: gogo's sudo.
var monitoringPackages = []string{"sudo"}

// InstallMonitoring puts gogo and gogo-agent on an imported server
// (docs/SPEC.md §4.1.1), and nothing else: sshd, the firewall, fail2ban and
// updates stay as the user left them. It logs in as the server's user with
// auth, which must be root or have password-less sudo; once installed, as
// gogo with its stored key. Only a healthy agent switches the server to
// gogo, so a failed run is retried the same way. Agent must be set.
func (p *Provisioner) InstallMonitoring(ctx context.Context, id string, auth ssh.AuthMethod) error {
	if p.Agent == nil {
		return errors.New("provisioning: no gogo-agent to install")
	}
	log := p.log()
	srv, err := p.Fleet.Get(ctx, id)
	switch {
	case err != nil:
		return err
	case !srv.Imported:
		return fmt.Errorf("provisioning: %s was not imported; it is set up by the add-server wizard", srv.Name)
	case srv.HostKeyFP == "":
		return fmt.Errorf("provisioning: confirm %s's host key first", srv.Name)
	}
	step := func(name string, f func() (bool, error)) error {
		changed, err := f()
		r := StepResult{Step: name, Changed: changed}
		if err != nil {
			r.Error = err.Error()
			err = fmt.Errorf("provisioning: step %s: %w", name, err)
		}
		fmt.Fprintf(log, "## step %s changed=%v err=%v\n", name, changed, err)
		if p.Progress != nil {
			p.Progress(r)
		}
		return err
	}

	line, opsAuth, err := p.opsKey(id)
	if err != nil {
		return err
	}
	installed := srv.User == OpsUser
	if installed {
		auth = opsAuth
	}
	first, err := p.dial(ctx, srv, srv.User, auth)
	if sshx.IsAuthError(err) {
		return fmt.Errorf("%w as %s: %v", ErrLoginRefused, srv.User, err)
	}
	if err != nil {
		return fmt.Errorf("provisioning: connect as %s: %w", srv.User, err)
	}
	defer func() { first.Close() }()
	h := &remote{s: first, root: srv.User == "root", log: log}
	if !h.root {
		if _, err := h.run(ctx, "true"); err != nil {
			return fmt.Errorf("%w (%s): %v", ErrNoSudo, srv.User, err)
		}
	}

	if err := step("detect", func() (bool, error) {
		out, err := h.run(ctx, "cat /etc/os-release")
		if err != nil {
			return false, err
		}
		return false, ParseOSRelease(out).supported()
	}); err != nil {
		return err
	}
	if err := step("packages", func() (bool, error) { return ensurePackages(ctx, h, monitoringPackages) }); err != nil {
		return err
	}
	if err := step("user", func() (bool, error) { return ensureOpsUser(ctx, h, line) }); err != nil {
		return err
	}
	ops, err := p.settled(ctx, srv, OpsUser, opsAuth)
	if err != nil {
		return fmt.Errorf("provisioning: %s cannot log in with its key: %w", OpsUser, err)
	}
	defer ops.Close()
	h = &remote{s: ops, log: log}
	if _, err := h.run(ctx, "true"); err != nil {
		return fmt.Errorf("provisioning: %s cannot sudo: %w", OpsUser, err)
	}
	healthy := p.agentHealthy(srv, opsAuth)
	if err := step("agent", func() (bool, error) { return ensureAgent(ctx, h, *p.Agent, healthy) }); err != nil {
		return err
	}
	if installed {
		return nil
	}
	return p.Fleet.SetUser(ctx, id, OpsUser)
}
