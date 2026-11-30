package provisioning

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/bubbleptr/vpsgogo/packages/core/vault"
	"golang.org/x/crypto/ssh"
)

// existingServer answers like a server already in use: every command
// works, except those failing names.
type existingServer struct {
	mu      sync.Mutex
	cmds    []string
	users   []string // who logged in, in order
	failing string   // a command containing this exits 1
	noSudo  bool     // sudo asks for a password
	refuse  string   // sshd refuses this user's login
}

type existingSession struct {
	s    *existingServer
	user string
}

func (e existingSession) Exec(_ context.Context, cmd string) (sshx.ExecResult, error) {
	s := e.s
	s.mu.Lock()
	s.cmds = append(s.cmds, cmd)
	s.mu.Unlock()
	switch {
	case s.noSudo && strings.HasPrefix(cmd, "sudo -n"):
		return sshx.ExecResult{Code: 1, Stderr: "sudo: a password is required"}, nil
	case s.failing != "" && strings.Contains(cmd, s.failing):
		return sshx.ExecResult{Code: 1, Stderr: "fake failure"}, nil
	case strings.Contains(cmd, "os-release"):
		return sshx.ExecResult{Stdout: "ID=debian\nVERSION_ID=\"12\"\n"}, nil
	case strings.Contains(cmd, "dpkg-query"):
		return sshx.ExecResult{Stdout: "installed\n"}, nil
	case strings.Contains(cmd, "uname -m"):
		return sshx.ExecResult{Stdout: "x86_64\n"}, nil
	case strings.Contains(cmd, "then sha256sum"): // FileSHA256: no such file
		return sshx.ExecResult{Code: 3}, nil
	case strings.Contains(cmd, "is-enabled gogo-agent"):
		return sshx.ExecResult{Stdout: "enabled\nactive\n"}, nil
	case strings.Contains(cmd, "gogo-agent query"):
		return sshx.ExecResult{Stdout: `[{"time":"2026-11-30T00:00:00Z"}]`}, nil
	}
	return sshx.ExecResult{}, nil
}
func (e existingSession) ExecInput(ctx context.Context, cmd string, _ io.Reader) (sshx.ExecResult, error) {
	return e.Exec(ctx, cmd)
}
func (existingSession) Close() error { return nil }

func (s *existingServer) dial(_ context.Context, _ fleet.Server, user string, _ ssh.AuthMethod) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users = append(s.users, user)
	if user == s.refuse {
		return nil, errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey], no supported methods remain")
	}
	return existingSession{s: s, user: user}, nil
}

// hardening is what InstallMonitoring must never touch.
var hardening = []string{"sshd_config.d", "sshd -T", "reload ssh", "ufw", "fail2ban", "unattended", "20auto-upgrades"}

func (s *existingServer) hardened(t *testing.T) {
	t.Helper()
	for _, c := range s.cmds {
		for _, h := range hardening {
			if strings.Contains(c, h) {
				t.Errorf("ran %q on a server VPSGoGo must not harden", c)
			}
		}
	}
}

func importedFleet(t *testing.T, user, fp string) (*fleet.Service, fleet.Server) {
	t.Helper()
	ctx := context.Background()
	repo, err := fleet.OpenSQLite(ctx, filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	fl := fleet.NewService(repo, vault.NewMemory())
	srv, err := fl.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Host: "203.0.113.7"}, User: user})
	if err != nil {
		t.Fatal(err)
	}
	if fp != "" {
		if err := fl.PinHostKey(ctx, srv.ID, fp); err != nil {
			t.Fatal(err)
		}
	}
	return fl, srv
}

var install = &AgentInstall{Binary: func(string) ([]byte, error) { return []byte("bin"), nil }, Config: []byte("{}")}

func TestInstallMonitoringSkipsHardening(t *testing.T) {
	ctx := context.Background()
	fl, srv := importedFleet(t, "ubuntu", "SHA256:x")
	s := &existingServer{}
	var steps []string
	p := &Provisioner{Fleet: fl, Dial: s.dial, Agent: install, Progress: func(r StepResult) { steps = append(steps, r.Step) }}
	if err := p.InstallMonitoring(ctx, srv.ID, ssh.Password("unused")); err != nil {
		t.Fatal(err)
	}
	s.hardened(t)
	if got, _ := fl.Get(ctx, srv.ID); got.User != OpsUser || !got.Imported {
		t.Errorf("after install: %+v", got)
	}
	if strings.Join(steps, ",") != "detect,packages,user,agent" {
		t.Errorf("steps %v", steps)
	}
	if s.users[0] != "ubuntu" || s.users[1] != OpsUser {
		t.Errorf("logged in as %v", s.users)
	}

	// Again: as gogo with its key, and it still hardens nothing.
	s2 := &existingServer{}
	p.Dial = s2.dial
	if err := p.InstallMonitoring(ctx, srv.ID, nil); err != nil {
		t.Fatal(err)
	}
	s2.hardened(t)
	if s2.users[0] != OpsUser {
		t.Errorf("rerun logged in as %v", s2.users)
	}
}

func TestFailedInstallLeavesTheServerUnmonitored(t *testing.T) {
	ctx := context.Background()
	fl, srv := importedFleet(t, "root", "SHA256:x")
	s := &existingServer{failing: "uname -m"} // the agent step fails
	p := &Provisioner{Fleet: fl, Dial: s.dial, Agent: install}
	if err := p.InstallMonitoring(ctx, srv.ID, ssh.Password("unused")); err == nil {
		t.Fatal("no error")
	}
	if got, _ := fl.Get(ctx, srv.ID); got.User != "root" {
		t.Fatalf("user %q after a failed install: the retry would log in as gogo", got.User)
	}
	s.hardened(t)
	// Full provisioning still refuses it.
	if err := p.Run(ctx, srv.ID, "pw"); err == nil {
		t.Fatal("Run hardened an imported server after a failed install")
	}
}

func TestInstallMonitoringRefuses(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		srv  func(t *testing.T) (*fleet.Service, fleet.Server)
		s    *existingServer
		says string
	}{
		{"host key not confirmed", func(t *testing.T) (*fleet.Service, fleet.Server) { return importedFleet(t, "root", "") }, &existingServer{}, "host key"},
		{"no password-less sudo", func(t *testing.T) (*fleet.Service, fleet.Server) { return importedFleet(t, "ubuntu", "SHA256:x") }, &existingServer{noSudo: true}, "sudo"},
		{"added in the app", func(t *testing.T) (*fleet.Service, fleet.Server) {
			fl, _ := importedFleet(t, "root", "")
			srv, err := fl.Add(ctx, fleet.NewServer{Host: "203.0.113.9"}, "SHA256:y")
			if err != nil {
				t.Fatal(err)
			}
			return fl, srv
		}, &existingServer{}, "imported"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fl, srv := c.srv(t)
			p := &Provisioner{Fleet: fl, Dial: c.s.dial, Agent: install}
			err := p.InstallMonitoring(ctx, srv.ID, ssh.Password("unused"))
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("err = %v, want one about %q", err, c.says)
			}
			if got, _ := fl.Get(ctx, srv.ID); got.User == OpsUser {
				t.Error("switched to gogo")
			}
		})
	}
}

// Only a refused login as the server's own user is the user's keys to fix:
// a refused gogo login is the server's sshd keeping gogo out.
func TestRefusedLoginNamesWhoseKeys(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		refuse string
		yours  bool
	}{{"ubuntu", true}, {OpsUser, false}} {
		t.Run(c.refuse, func(t *testing.T) {
			fl, srv := importedFleet(t, "ubuntu", "SHA256:x")
			p := &Provisioner{Fleet: fl, Dial: (&existingServer{refuse: c.refuse}).dial, Agent: install}
			err := p.InstallMonitoring(ctx, srv.ID, ssh.Password("unused"))
			if err == nil || errors.Is(err, ErrLoginRefused) != c.yours {
				t.Fatalf("err = %v, ErrLoginRefused %v, want %v", err, errors.Is(err, ErrLoginRefused), c.yours)
			}
		})
	}
}

// Root commands find useradd, visudo and the like in /usr/sbin even where
// sudo keeps the login user's PATH, which on Debian lacks the sbin
// directories: they set their own.
func TestRootCommandsSetAPathWithSbin(t *testing.T) {
	ctx := context.Background()
	fl, srv := importedFleet(t, "ubuntu", "SHA256:x")
	s := &existingServer{}
	p := &Provisioner{Fleet: fl, Dial: s.dial, Agent: install}
	if err := p.InstallMonitoring(ctx, srv.ID, ssh.Password("unused")); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.cmds {
		if strings.Contains(c, "useradd") && !strings.Contains(c, "/usr/sbin") {
			t.Fatalf("the user step runs without /usr/sbin on its PATH: %q", c)
		}
	}
}
