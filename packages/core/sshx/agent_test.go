package sshx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// serveAgent runs an ssh-agent holding keys and returns its socket.
func serveAgent(t *testing.T, keys ...ed25519.PrivateKey) string {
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
	for _, k := range keys {
		if err := ring.Add(agent.AddedKey{PrivateKey: k}); err != nil {
			t.Fatal(err)
		}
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

func TestAgentKeyLogsIn(t *testing.T) {
	s := newTestServer(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	s.authorize(signer.PublicKey())

	auth, closer, err := AgentAuth(serveAgent(t, priv))
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	c, err := Dial(context.Background(), Target{Host: s.host, Port: s.port, User: "ubuntu"}, auth, s.fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestAgentProblemsAreTold(t *testing.T) {
	for _, c := range []struct {
		name string
		sock string
		want error
	}{
		{"no SSH_AUTH_SOCK", "", ErrNoAgent},
		{"agent gone", "/tmp/vga-none/agent.sock", ErrNoAgent},
		{"no keys loaded", serveAgent(t), ErrAgentEmpty},
	} {
		if _, _, err := AgentAuth(c.sock); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}
