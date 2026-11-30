package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// ErrNoAgent means no ssh-agent answers: SSH_AUTH_SOCK is unset or stale.
var ErrNoAgent = errors.New("sshx: no ssh-agent is running for this app")

// ErrAgentEmpty means the ssh-agent holds no keys; ssh-add loads one.
var ErrAgentEmpty = errors.New("sshx: the ssh-agent holds no keys; load yours with ssh-add")

// agentTimeout bounds the talk with the ssh-agent: listing its keys, and
// the signatures of the logins that follow.
var agentTimeout = 2 * time.Minute

// AgentAuth logs in with the keys of the ssh-agent at sock (the value of
// SSH_AUTH_SOCK). The agent signs; the private keys never leave it, and
// the agent is never forwarded to the server. Close the Closer once the
// connections that use it are done. An agent that stops answering fails
// the login after agentTimeout, or when ctx ends.
func AgentAuth(ctx context.Context, sock string) (ssh.AuthMethod, io.Closer, error) {
	if sock == "" {
		return nil, nil, ErrNoAgent
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrNoAgent, err)
	}
	conn.SetDeadline(time.Now().Add(agentTimeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	a := agent.NewClient(conn)
	keys, err := a.List()
	if err != nil {
		stop()
		conn.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrNoAgent, err)
	}
	if len(keys) == 0 {
		stop()
		conn.Close()
		return nil, nil, ErrAgentEmpty
	}
	return ssh.PublicKeysCallback(a.Signers), closer{conn, stop}, nil
}

type closer struct {
	conn net.Conn
	stop func() bool
}

func (c closer) Close() error { c.stop(); return c.conn.Close() }
