package install

import (
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/egoist/mygo/ui"
)

var (
	tokyo  = fleet.Server{ID: "srv-1", Name: "tokyo", Host: "203.0.113.7", Port: 22, User: "kieran", Imported: true}
	osaka  = fleet.Server{ID: "srv-2", Name: "osaka", Host: "198.51.100.4", Port: 2222, User: "root", Imported: true}
	seoul  = fleet.Server{ID: "srv-3", Name: "seoul", Host: "198.51.100.9", Port: 22, User: "ubuntu", Imported: true, HostKeyFP: "SHA256:pinned0before"}
	done   = fleet.Server{ID: "srv-4", Name: "berlin", Host: "192.0.2.4", Port: 22, User: fleet.OpsUser, Imported: true}
	wizard = fleet.Server{ID: "srv-5", Name: "paris", Host: "192.0.2.5", Port: 22, User: "root"}
)

type rig struct {
	t  *testing.T
	b  *fake.Backend
	r  *async.Manual
	s  *store.Store
	p  *Page
	tt *ui.Tester
}

func newRig(t *testing.T, servers ...fleet.Server) *rig {
	g := &rig{t: t, b: fake.New(), r: &async.Manual{}, s: &store.Store{Loaded: true}}
	for _, srv := range servers {
		g.b.Seed(srv)
		g.s.PutServer(srv)
	}
	g.p = New(Options{Backend: g.b, Runner: g.r, Store: g.s})
	g.tt = ui.NewTester(g.p.View, 1200, 1000)
	return g
}

func (g *rig) open()  { g.p.Open(); g.flush() }
func (g *rig) flush() { g.r.Flush(); g.tt.Frame() }

func (g *rig) click(s string) {
	g.t.Helper()
	if err := g.tt.Click(s); err != nil {
		g.t.Fatalf("click %q: %v; texts %q", s, err, g.tt.Texts())
	}
	g.tt.Frame()
}

func (g *rig) want(texts ...string) {
	g.t.Helper()
	for _, s := range texts {
		if !g.tt.HasText(s) {
			g.t.Fatalf("no %q among %q", s, g.tt.Texts())
		}
	}
}

// installs are the servers InstallMonitoring was called for, with the
// fingerprint each was given.
func (g *rig) installs() map[string]string {
	got := map[string]string{}
	for _, c := range g.b.Calls() {
		if c.Method == "InstallMonitoring" {
			got[c.Args[0].(string)] = c.Args[1].(string)
		}
	}
	return got
}

func (g *rig) user(id string) string { srv, _ := g.s.Server(id); return srv.User }

// With no key in the ssh-agent nothing is contacted.
func TestAnEmptySSHAgentProbesNothing(t *testing.T) {
	g := newRig(t, tokyo, osaka)
	g.b.AgentErr = sshx.ErrAgentEmpty
	g.open()
	g.want("Your ssh-agent holds no keys")
	if n := g.b.Count("Probe"); n != 0 {
		t.Fatalf("%d probes with nothing to log in with", n)
	}
	g.b.AgentErr = nil
	g.click("Check again")
	g.flush()
	g.want("tokyo", "osaka")
}

// The page lists the imported servers without monitoring, with whom it logs
// in as and the host key to trust; it installs nothing before the click,
// only what stays chosen, and with the fingerprint shown.
func TestInstallsWhatTheUserTrusted(t *testing.T) {
	g := newRig(t, tokyo, osaka, seoul, done, wizard)
	g.open()
	g.want("kieran@203.0.113.7:22", "root@198.51.100.4:2222", g.b.Fingerprint, "not the SHA256:pinned0before you confirmed before")
	for _, gone := range []string{"berlin", "paris"} {
		if g.tt.HasText(gone) {
			t.Errorf("lists %s, which needs no install here", gone)
		}
	}
	if len(g.installs()) != 0 {
		t.Fatal("installed before the user trusted anything")
	}
	g.click("osaka") // leave osaka out
	g.click("Trust and install on 1 server")
	g.flush()
	got := g.installs()
	if len(got) != 1 || got[tokyo.ID] != g.b.Fingerprint {
		t.Fatalf("installs %v, want tokyo with %s", got, g.b.Fingerprint)
	}
	if g.user(tokyo.ID) != fleet.OpsUser || g.user(osaka.ID) != "root" || g.user(seoul.ID) != "ubuntu" {
		t.Fatalf("users after: tokyo %s, osaka %s, seoul %s", g.user(tokyo.ID), g.user(osaka.ID), g.user(seoul.ID))
	}
}

// A server that fails does not stop the others, and a retry runs only it.
func TestAFailureLeavesTheRestToInstall(t *testing.T) {
	g := newRig(t, tokyo, osaka)
	g.b.InstallErr = errors.New("systemctl: gogo-agent failed to start") // the first install only
	g.open()
	g.click("Trust and install on 2 servers")
	g.flush()
	if g.user(osaka.ID) != fleet.OpsUser {
		t.Fatal("osaka was not installed after tokyo failed")
	}
	g.want("gogo-agent failed to start")
	if g.tt.HasText("Trust and install on") {
		t.Fatal("offers both Trust and install and Retry failed for the same server")
	}
	g.click("Retry failed")
	g.flush()
	if g.user(tokyo.ID) != fleet.OpsUser {
		t.Fatal("the retry did not install tokyo")
	}
	if n := g.b.Count("InstallMonitoring"); n != 3 {
		t.Fatalf("%d installs, want 3: the retry ran osaka again", n)
	}
}

// TestScreens renders the page with a server installed, one failed with
// what to fix and one whose key changed, into $SCREENS when it is set.
// What to fix shows; the raw error behind it waits under Details.
func TestRawErrorWaitsUnderDetails(t *testing.T) {
	g := newRig(t, tokyo)
	failure := fmt.Errorf("%w (kieran): exit status 1", provisioning.ErrNoSudo)
	g.b.InstallErr = failure
	g.open()
	g.click("Trust and install on 1 server")
	g.flush()
	raw := failure.Error()
	if g.tt.HasText(raw) {
		t.Fatalf("the raw error %q shows before Details", raw)
	}
	g.click("Details")
	g.want(raw)
}

func TestScreens(t *testing.T) {
	dir := os.Getenv("SCREENS")
	if dir == "" {
		t.Skip("SCREENS is not set")
	}
	g := newRig(t, tokyo, osaka, seoul)
	g.b.InstallErr = fmt.Errorf("%w (kieran): exit status 1", provisioning.ErrNoSudo)
	g.open()
	g.click("Trust and install on 2 servers")
	g.flush()
	for _, size := range []struct{ w, h int }{{1200, 800}, {720, 480}} {
		g.tt.SetSize(size.w, size.h)
		g.tt.Frame()
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("install-mixed-%dx%d.png", size.w, size.h)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, g.tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
