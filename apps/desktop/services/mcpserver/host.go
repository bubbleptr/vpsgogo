package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ErrNotRunning means no app is listening on the socket: VPSGoGo is not
// open, or MCP is off in its settings.
var ErrNotRunning = errors.New("VPSGoGo is not running, or MCP is off in its settings")

// SocketPath is where the app listens and the bridge connects. It does not
// depend on the app's name, which differs between `mygo dev` and a build.
func SocketPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "VPSGoGo", "mcp", "mcp.sock"), nil
}

// Host serves an MCP server on a unix socket, one session per connection.
type Host struct {
	srv    *mcp.Server
	ln     net.Listener
	path   string
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	sessions map[*mcp.ServerSession]bool
	wg       sync.WaitGroup
}

// Listen starts serving srv at path. The socket's directory is made private
// to the user (0700). A socket left by a crashed app is replaced; one that
// answers means another app serves it, and Listen fails.
func Listen(path string, srv *mcp.Server) (*Host, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("mcpserver: another VPSGoGo serves %s", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &Host{srv: srv, ln: ln, path: path, ctx: ctx, cancel: cancel, sessions: map[*mcp.ServerSession]bool{}}
	h.wg.Go(h.accept)
	return h, nil
}

func (h *Host) accept() {
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return // closed
		}
		h.wg.Go(func() { h.serve(conn) })
	}
}

func (h *Host) serve(conn net.Conn) {
	ss, err := h.srv.Connect(h.ctx, &mcp.IOTransport{Reader: conn, Writer: conn}, nil)
	if err != nil {
		conn.Close()
		return
	}
	h.mu.Lock()
	if h.sessions == nil { // closed meanwhile
		h.mu.Unlock()
		ss.Close()
		return
	}
	h.sessions[ss] = true
	h.mu.Unlock()
	ss.Wait()
	h.mu.Lock()
	delete(h.sessions, ss)
	h.mu.Unlock()
}

// Close stops listening, ends every session and removes the socket.
func (h *Host) Close() error {
	err := h.ln.Close()
	h.cancel()
	h.mu.Lock()
	sessions := h.sessions
	h.sessions = nil
	h.mu.Unlock()
	for ss := range sessions {
		ss.Close()
	}
	h.wg.Wait()
	os.Remove(h.path)
	return err
}

// Bridge connects stdin and stdout of an agent's `vpsgogo mcp` process to
// the app's socket at path, byte for byte, until either side ends.
func Bridge(path string, in io.Reader, out io.Writer) error {
	c, err := net.Dial("unix", path)
	if err != nil {
		return ErrNotRunning
	}
	defer c.Close()
	go func() {
		io.Copy(c, in)
		c.(*net.UnixConn).CloseWrite() // the agent is done: let the app end the session
	}()
	_, err = io.Copy(out, c)
	return err
}
