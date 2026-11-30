package sshx

import (
	"errors"
	"fmt"
	"io"
	"net"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// ErrNoAgent means no ssh-agent answers: SSH_AUTH_SOCK is unset or stale.
var ErrNoAgent = errors.New("sshx: no ssh-agent is running for this app")

// ErrAgentEmpty means the ssh-agent holds no keys; ssh-add loads one.
var ErrAgentEmpty = errors.New("sshx: the ssh-agent holds no keys; load yours with ssh-add")

// AgentAuth logs in with the keys of the ssh-agent at sock (the value of
// SSH_AUTH_SOCK). The agent signs; the private keys never leave it, and
// the agent is never forwarded to the server. Close the Closer once the
// connections that use it are done.
func AgentAuth(sock string) (ssh.AuthMethod, io.Closer, error) {
	if sock == "" {
		return nil, nil, ErrNoAgent
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrNoAgent, err)
	}
	a := agent.NewClient(conn)
	keys, err := a.List()
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrNoAgent, err)
	}
	if len(keys) == 0 {
		conn.Close()
		return nil, nil, ErrAgentEmpty
	}
	return ssh.PublicKeysCallback(a.Signers), conn, nil
}
