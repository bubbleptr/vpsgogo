package services

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/bubbleptr/vpsgogo/packages/core/vault"
	"golang.org/x/crypto/ssh"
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
	secrets, err := l.Secrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(secrets, " ")
	for _, want := range []string{"123456:bot-token", "https://hooks.example/secret-path"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not redacted", want)
		}
	}
}

// Another app holding the socket must not stop the channels from syncing.
func TestSaveSettingsSyncsWhenMCPCannotStart(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "vg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "mcp", "mcp.sock")
	other, err := mcpserver.Listen(sock, mcpserver.New(mcpserver.Options{Source: nil, Audit: nil}))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	var dials atomic.Int32
	l, err := OpenLive(context.Background(), LiveOptions{
		DataDir: t.TempDir(), Vault: vault.NewMemory(), MCPSocket: sock,
		AgentBinary: func(string) ([]byte, error) { return nil, nil },
		Dial: func(context.Context, fleet.Server, string, ssh.AuthMethod) (provisioning.Session, error) {
			dials.Add(1)
			return nil, sshx.ErrHostKeyMismatch // final: no retries
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	provisioned(t, l, addServer(t, l, "tokyo"))
	if err := l.FinishOnboarding(context.Background()); err != nil {
		t.Fatal(err)
	}

	err = l.SaveSettings(context.Background(), Settings{RemindHour: 9, MCP: true})
	if err == nil || !strings.Contains(err.Error(), "MCP") {
		t.Errorf("error %v does not mention MCP", err)
	}
	if dials.Load() == 0 {
		t.Error("the failed MCP start skipped the sync")
	}
	if s, _ := l.Settings(context.Background()); s.MCP {
		t.Error("MCP is stored as on although it did not start")
	}
	if st, _ := l.storedSettings(); !st.Onboarded {
		t.Error("the failed MCP start undid finishing onboarding")
	}
}

func TestOpenLiveDropsTheOldAPIKey(t *testing.T) {
	v := vault.NewMemory()
	v.Set(oldAPIKeyKey, []byte("sk-old"))
	openLive(t, t.TempDir(), v, noDial(t))
	if _, err := v.Get(oldAPIKeyKey); !errors.Is(err, vault.ErrNotFound) {
		t.Errorf("the old key is still in the vault: %v", err)
	}
}

// failingVault cannot store: the keychain is locked.
type failingVault struct{ *vault.Memory }

func (failingVault) Set(string, []byte) error { return errors.New("keychain locked") }

// Turning MCP off must stop the server even when saving the channels fails.
func TestTurningMCPOffStopsTheServerWhenTheKeychainFails(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "vg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "mcp", "mcp.sock")
	v := &failingVault{vault.NewMemory()}
	l, err := OpenLive(context.Background(), LiveOptions{
		DataDir: t.TempDir(), Vault: v, MCPSocket: sock,
		AgentBinary: func(string) ([]byte, error) { return nil, nil },
		Dial:        noDial(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.SaveSettings(context.Background(), Settings{RemindHour: 9, MCP: true}); err != nil {
		t.Fatal(err) // no channels: nothing to store
	}
	if !reachable(sock) {
		t.Fatal("MCP did not start")
	}
	ch := []notify.ChannelConfig{{Type: "ntfy", URL: "https://ntfy.sh/x"}}
	if err := l.SaveSettings(context.Background(), Settings{RemindHour: 9, Channels: ch}); err == nil {
		t.Fatal("the keychain failure was not reported")
	}
	if reachable(sock) {
		t.Error("settings say MCP is off, but agents still reach it")
	}
}
