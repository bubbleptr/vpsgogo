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
	"time"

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

	auth, closer, err := AgentAuth(context.Background(), serveAgent(t, priv))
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
		if _, _, err := AgentAuth(context.Background(), c.sock); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestAgentThatNeverAnswersGivesUp(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "vga")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "agent.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() { // accepts, never answers
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	old := agentTimeout
	agentTimeout = 200 * time.Millisecond
	defer func() { agentTimeout = old }()

	done := make(chan error, 1)
	go func() {
		_, _, err := AgentAuth(context.Background(), sock)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNoAgent) {
			t.Fatalf("err = %v, want ErrNoAgent", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AgentAuth hangs on an agent that does not answer")
	}

	ctx, cancel := context.WithCancel(context.Background())
	agentTimeout = time.Hour
	go func() {
		_, _, err := AgentAuth(ctx, sock)
		done <- err
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("AgentAuth ignores its context")
	}
}
