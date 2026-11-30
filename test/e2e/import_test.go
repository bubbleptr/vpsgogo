//go:build vm

package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/bubbleptr/vpsgogo/packages/core/vault"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// sshAgent serves an ssh-agent holding key, as the user's on their Mac.
func sshAgent(t *testing.T, key ed25519.PrivateKey) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "vga") // socket paths are short on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "agent.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go agent.ServeAgent(ring, c)
		}
	}()
	return sock
}

// untouched is what installing monitoring must leave as it was.
const untouched = `sshd -T | sort; echo ---; (ufw status 2>&1 || true); echo ---;
dpkg-query -W -f='${db:Status-Status}\n' fail2ban unattended-upgrades ufw 2>&1 || true; echo ---;
ls /etc/ssh/sshd_config.d/ /etc/apt/apt.conf.d/ 2>&1`

// TestInstallMonitoringOnExistingVPS imports a server in use, as the user's
// agent would, and installs monitoring through the user's ssh-agent as a
// sudo user (docs/SPEC.md §4.1.1, M6b).
func TestInstallMonitoringOnExistingVPS(t *testing.T) {
	ctx := context.Background()
	port, password, _ := freshVM(t)

	// The user logs in as deploy, with password-less sudo and a key in
	// their ssh-agent.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	mustVM(t, "useradd -m -s /bin/bash deploy && install -d -m 700 -o deploy -g deploy /home/deploy/.ssh && "+
		"echo '"+line+"' > /home/deploy/.ssh/authorized_keys && chown deploy:deploy /home/deploy/.ssh/authorized_keys && "+
		"echo 'deploy ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/deploy && chmod 440 /etc/sudoers.d/deploy")
	before := mustVM(t, untouched)

	l, err := services.OpenLive(ctx, services.LiveOptions{
		DataDir: t.TempDir(), Vault: vault.NewMemory(), AgentBinary: buildAgent(t), SSHAuthSock: sshAgent(t, priv),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	srv, err := l.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Name: "existing", Host: "127.0.0.1", Port: port}, User: "deploy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := sshx.Probe(ctx, "127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}

	var steps []string
	if err := l.InstallMonitoring(ctx, srv.ID, fp, func(r provisioning.StepResult) { steps = append(steps, r.Step) }); err != nil {
		t.Fatalf("InstallMonitoring: %v\n%s", err, mustVM(t, "journalctl -u gogo-agent --no-pager | tail -20"))
	}
	if strings.Join(steps, ",") != "detect,packages,user,agent" {
		t.Errorf("steps %v", steps)
	}
	if out := mustVM(t, "systemctl is-active gogo-agent"); out != "active" {
		t.Errorf("gogo-agent is %q", out)
	}
	if after := mustVM(t, untouched); after != before {
		t.Errorf("the server changed beyond gogo and gogo-agent:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	stored := fleet.Server{Host: "127.0.0.1", Port: port, HostKeyFP: fp}
	if err := dialOK(ctx, stored, "root", sshx.Password(password)); err != nil {
		t.Errorf("root password login stopped working: %v", err)
	}
	samples, err := l.History(ctx, srv.ID, time.Now().Add(-time.Hour))
	if err != nil || len(samples) == 0 {
		t.Fatalf("History: %d samples, %v", len(samples), err)
	}

	// What `vpsgogo facts` reads, on a server without ufw or fail2ban.
	if f, err := l.Facts(ctx, srv.ID); err != nil || f.OS == "" {
		t.Fatalf("Facts: %+v, %v", f, err)
	}

	// Again: as gogo now, and it still hardens nothing.
	if err := l.InstallMonitoring(ctx, srv.ID, fp, func(provisioning.StepResult) {}); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if after := mustVM(t, untouched); after != before {
		t.Errorf("the rerun changed the server:\n%s", after)
	}
}
