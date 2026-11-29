package services

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/bubbleptr/vpsgogo/packages/core/vault"
)

// reachable reports whether an agent's bridge gets through to the app.
func reachable(path string) bool {
	return !errors.Is(mcpserver.Bridge(path, strings.NewReader(""), io.Discard), mcpserver.ErrNotRunning)
}

func TestMCPFollowsTheSetting(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "vg") // socket paths are short on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "mcp", "mcp.sock")
	dir, v := t.TempDir(), vault.NewMemory()
	open := func() *Live {
		l, err := OpenLive(context.Background(), LiveOptions{
			DataDir: dir, Vault: v, MCPSocket: sock,
			AgentBinary: func(string) ([]byte, error) { return nil, nil },
			Dial:        noDial(t),
		})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	ctx := context.Background()

	l := open()
	if err := l.StartMCP(); err != nil || reachable(sock) {
		t.Fatalf("MCP is on before the user turned it on (%v)", err)
	}
	if err := l.SaveSettings(ctx, Settings{RemindHour: 9, MCP: true}); err != nil {
		t.Fatal(err)
	}
	if !reachable(sock) {
		t.Fatal("turning MCP on did not start the server")
	}
	if err := l.SaveSettings(ctx, Settings{RemindHour: 9, MCP: true}); err != nil {
		t.Fatalf("saving again with MCP on: %v", err)
	}
	l.Close()
	if reachable(sock) {
		t.Fatal("the server outlived the app")
	}

	// At the next launch it comes back on, until the user turns it off.
	l = open()
	defer l.Close()
	if err := l.StartMCP(); err != nil || !reachable(sock) {
		t.Fatalf("not back on at launch: %v", err)
	}
	if err := l.SaveSettings(ctx, Settings{RemindHour: 9}); err != nil {
		t.Fatal(err)
	}
	if reachable(sock) {
		t.Fatal("turning MCP off left the server on")
	}
}

func TestSecretsCoverChannelTokensAndURLs(t *testing.T) {
	l := openLive(t, t.TempDir(), vault.NewMemory(), noDial(t))
	err := l.SaveSettings(context.Background(), Settings{RemindHour: 9, Channels: []notify.ChannelConfig{
		{Type: "telegram", Token: "123456:bot-token", ChatID: "42"},
		{Type: "webhook", URL: "https://hooks.example/secret-path"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(l.Secrets(context.Background()), " ")
	for _, want := range []string{"123456:bot-token", "https://hooks.example/secret-path"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not redacted", want)
		}
	}
}
