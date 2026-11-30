package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/egoist/mygo/ui"
)

var now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

var web = fleet.Server{ID: "srv-1", Name: "web-1", Host: "203.0.113.7", Port: 22, User: fleet.OpsUser}

type rig struct {
	t       *testing.T
	b       *fake.Backend
	r       *async.Manual
	s       *store.Store
	p       *Page
	tt      *ui.Tester
	removed int
}

func newRig(t *testing.T, plans ...renewal.Subscription) *rig {
	g := &rig{t: t, b: fake.New(), r: &async.Manual{}, s: &store.Store{Loaded: true, Servers: []fleet.Server{web}}}
	g.b.Seed(web)
	for _, s := range plans {
		g.b.SeedPlan(s)
		g.s.PutPlan(s)
	}
	g.p = New(Options{
		Backend: g.b, Runner: g.r, Store: g.s,
		Now:       func() time.Time { return now },
		Today:     func() renewal.Date { return renewal.DateOf(now) },
		OnRemoved: func() { g.removed++ },
	})
	g.tt = ui.NewTester(g.p.View, 1200, 1000)
	return g
}

func (g *rig) open() {
	g.p.Open("srv-1")
	g.flush()
}

func (g *rig) flush() {
	g.r.Flush()
	g.tt.Frame()
}

func (g *rig) click(s string) {
	g.t.Helper()
	if err := g.tt.Click(s); err != nil {
		g.t.Fatalf("click %q: %v; texts %q", s, err, g.tt.Texts())
	}
}

func (g *rig) want(texts ...string) {
	g.t.Helper()
	for _, s := range texts {
		if !g.tt.HasText(s) {
			g.t.Fatalf("no %q among %q", s, g.tt.Texts())
		}
	}
}

func (g *rig) lastSince() time.Time {
	var since time.Time
	for _, c := range g.b.Calls() {
		if c.Method == "History" {
			since = c.Args[1].(time.Time)
		}
	}
	return since
}

var monthly = renewal.Subscription{ServerID: "srv-1", ExpiresAt: renewal.Date{Year: 2026, Month: 12, Day: 15}, Cycle: renewal.Monthly, Price: "5.99", Currency: "USD"}

func TestNoSamples(t *testing.T) {
	g := newRig(t)
	g.open()
	g.want("web-1", "No samples yet")
}

func TestStreamedSampleUpdatesReadouts(t *testing.T) {
	g := newRig(t)
	g.b.SetHistory("srv-1", monitoring.Sample{Time: now.Add(-time.Minute), CPU: 5, MemUsed: 1 << 30, MemTotal: 4 << 30})
	g.b.Push("srv-1", monitoring.Sample{Time: now, CPU: 42, MemUsed: 2 << 30, MemTotal: 4 << 30, NetRx: 2048, NetTx: 1024})
	g.open()
	g.want("CPU 42%", "Memory 50% · 2.0 GB / 4.0 GB", "Network in 2.0 KB/s · out 1.0 KB/s")
	if want := now.Add(-time.Hour); !g.lastSince().Equal(want) {
		t.Fatalf("since %v, want %v", g.lastSince(), want)
	}
}

// The page says which alert fires, and shows the disks it may be about.
func TestFiringAlertAndDisksShow(t *testing.T) {
	g := newRig(t)
	g.b.SetHistory("srv-1", monitoring.Sample{Time: now.Add(-time.Minute), CPU: 5, MemUsed: 95, MemTotal: 100,
		Disks: []monitoring.Disk{{Mount: "/", Used: 11 << 30, Total: 40 << 30}}})
	g.open()
	if _, ok := g.tt.Find("Memory 95%"); !ok {
		t.Fatalf("no alert label among %q", g.tt.Texts())
	}
	g.want("Disk / 28%", "11.0 GB / 40.0 GB")
}

func TestRangeTabsReloadHistory(t *testing.T) {
	g := newRig(t)
	g.open()
	g.click("24h")
	g.flush()
	if want := now.Add(-24 * time.Hour); !g.lastSince().Equal(want) {
		t.Fatalf("24h: since %v", g.lastSince())
	}
	g.click("7d")
	g.flush()
	if want := now.Add(-7 * 24 * time.Hour); !g.lastSince().Equal(want) {
		t.Fatalf("7d: since %v", g.lastSince())
	}
}

func TestStreamErrorOffersReconnect(t *testing.T) {
	g := newRig(t)
	g.b.FailStream("srv-1", errors.New("ssh: connection lost"))
	g.open()
	g.want("Live updates stopped: ssh: connection lost")
	g.b.Push("srv-1", monitoring.Sample{Time: now, CPU: 77})
	g.click("Reconnect")
	g.flush()
	g.want("CPU 77%")
	if g.tt.HasText("Live updates stopped") {
		t.Fatal("the error stays after reconnecting")
	}
	if n := g.b.Count("Stream"); n != 2 {
		t.Fatalf("Stream ran %d times", n)
	}
}

func TestCloseCancelsTheStream(t *testing.T) {
	g := newRig(t)
	g.b.Push("srv-1", monitoring.Sample{Time: now, CPU: 99})
	g.p.Open("srv-1")
	g.p.Close()
	g.flush()
	if len(g.p.samples) != 0 {
		t.Fatalf("a closed page took samples: %+v", g.p.samples)
	}
}

func TestAddPlanThenEdit(t *testing.T) {
	g := newRig(t)
	g.open()
	g.want("No plan")
	g.click("Add plan")
	g.click("Price")
	g.tt.Type("abc")
	g.click("Save plan")
	g.want(`renewal: price "abc" is not a number such as 5.99`)
	if g.b.Count("SavePlan") != 0 {
		t.Fatal("saved an invalid plan")
	}
	g.click("Price")
	g.tt.Key(ui.Super, ui.KeyA)
	g.tt.Type("4.50")
	g.click("Save plan")
	g.flush()
	g.want("Expires 2026-12-31 · monthly · 4.50 USD", "30 days left")
	if p, ok := g.b.Plan("srv-1"); !ok || p.Price != "4.50" {
		t.Fatalf("stored %+v", p)
	}
}

func TestMarkRenewed(t *testing.T) {
	g := newRig(t, monthly)
	g.open()
	g.want("Expires 2026-12-15 · monthly · 5.99 USD", "14 days left")
	g.click("Mark renewed")
	g.flush()
	g.want("Renewed until 2027-01-15", "Expires 2027-01-15")
	if p, _ := g.s.Plan("srv-1"); p.ExpiresAt != (renewal.Date{Year: 2027, Month: 1, Day: 15}) {
		t.Fatalf("store has %v", p.ExpiresAt)
	}
}

func TestOneTimePlanRenewRefused(t *testing.T) {
	once := monthly
	once.Cycle = renewal.Once
	g := newRig(t, once)
	g.open()
	g.click("Mark renewed")
	g.flush()
	g.want(renewal.ErrOneTime.Error())
}

func TestDeletePlanAsksFirst(t *testing.T) {
	g := newRig(t, monthly)
	g.open()
	g.click("Delete plan")
	g.want("Delete web-1's plan?")
	g.click("Cancel")
	g.flush()
	if _, ok := g.b.Plan("srv-1"); !ok || g.b.Count("DeletePlan") != 0 {
		t.Fatal("deleted after Cancel")
	}
	g.click("Delete plan")
	g.click("Delete")
	g.flush()
	g.want("No plan")
	if _, ok := g.b.Plan("srv-1"); ok {
		t.Fatal("the backend kept the plan")
	}
}

func TestRemoveServerAsksFirst(t *testing.T) {
	g := newRig(t)
	g.open()
	g.click("Remove server")
	g.want("Remove web-1?")
	g.click("Cancel")
	g.flush()
	if g.b.Count("RemoveServer") != 0 {
		t.Fatal("removed after Cancel")
	}
	g.click("Remove server")
	g.click("Remove")
	g.flush()
	if g.b.Count("RemoveServer") != 1 || g.removed != 1 || len(g.s.Servers) != 0 {
		t.Fatalf("removed %d, callback %d, store %+v", g.b.Count("RemoveServer"), g.removed, g.s.Servers)
	}
}

func TestResultsAfterLeavingUpdateOnlyTheStore(t *testing.T) {
	g := newRig(t, monthly)
	g.open()
	g.click("Mark renewed")
	g.click("Remove server")
	g.click("Remove")
	g.p.Close() // the user left before either finished
	g.flush()
	if g.removed != 0 {
		t.Fatal("a removal that finished after leaving moved the user")
	}
	if len(g.s.Servers) != 0 {
		t.Fatal("the store kept the removed server")
	}
	if g.p.planMsg != "" {
		t.Fatalf("a renewal after leaving set %q", g.p.planMsg)
	}
}

func TestShrinkingTheRangeDropsOlderSamples(t *testing.T) {
	g := newRig(t)
	g.b.SetHistory("srv-1", monitoring.Sample{Time: now.Add(-3 * 24 * time.Hour), CPU: 66})
	g.open()
	g.click("7d")
	g.flush()
	g.want("CPU 66%")
	g.click("1h")
	g.flush()
	g.want("No samples yet")
	if g.tt.HasText("CPU 66%") {
		t.Fatal("1h shows a sample three days old")
	}
}

func TestHistoryErrorOffersReload(t *testing.T) {
	g := newRig(t)
	g.b.FailHistory("srv-1", errors.New("ssh: handshake failed"))
	g.open()
	g.want("History could not load: ssh: handshake failed")
	if g.tt.HasText("Live updates stopped") {
		t.Fatal("a history error shows as a stream error")
	}
	g.b.FailHistory("srv-1", nil)
	g.b.SetHistory("srv-1", monitoring.Sample{Time: now.Add(-time.Minute), CPU: 31})
	g.click("Reload history")
	g.flush()
	g.want("CPU 31%")
	if g.tt.HasText("History could not load") {
		t.Fatal("the error stays after reloading")
	}
}

func TestRenewThatDidNotSyncKeepsTheNewDate(t *testing.T) {
	g := newRig(t, monthly)
	g.open()
	g.b.SyncErr = errors.New("web-1: connection refused")
	g.click("Mark renewed")
	g.flush()
	g.want("Renewed until 2027-01-15", "Expires 2027-01-15",
		"Saved, but the agent wasn't updated: web-1: connection refused")

	g.b.SyncErr = nil
	g.click("Retry sync")
	g.flush()
	if g.tt.HasText("wasn't updated") {
		t.Fatal("the warning stays after a sync that worked")
	}
	if r, s := g.b.Count("Renew"), g.b.Count("SavePlan"); r != 1 || s != 1 {
		t.Fatalf("Renew ran %d times, SavePlan %d", r, s)
	}
	if p, _ := g.b.Plan("srv-1"); p.ExpiresAt != (renewal.Date{Year: 2027, Month: 1, Day: 15}) {
		t.Fatalf("stored expiry %v", p.ExpiresAt)
	}
}

func TestDeleteThatDidNotSyncRetriesTheDelete(t *testing.T) {
	g := newRig(t, monthly)
	g.open()
	g.b.SyncErr = errors.New("web-1: connection refused")
	g.click("Delete plan")
	g.click("Delete")
	g.flush()
	g.want("No plan", "Saved, but the agent wasn't updated")
	g.b.SyncErr = nil
	g.click("Retry sync")
	g.flush()
	if g.b.Count("DeletePlan") != 2 || g.b.Count("SavePlan") != 0 {
		t.Fatalf("calls %+v", g.b.Calls())
	}
	if g.tt.HasText("wasn't updated") {
		t.Fatal("the warning stays")
	}
}

func TestServerWithoutMonitoringLoadsNoMetrics(t *testing.T) {
	g := newRig(t, monthly)
	osaka := fleet.Server{ID: "srv-1", Name: "osaka", Host: "198.51.100.4", Port: 22, User: "root", Imported: true}
	g.s.Servers = []fleet.Server{osaka}
	g.open()
	g.want("osaka", "198.51.100.4", "Not set up yet, so there are no metrics.", "Expires 2026-12-15 · monthly · 5.99 USD")
	if n := g.b.Count("History") + g.b.Count("Stream"); n != 0 {
		t.Fatalf("%d metric calls for a server without gogo-agent", n)
	}
}

// importedRig opens a server the user's agent registered.
func importedRig(t *testing.T) *rig {
	g := newRig(t)
	osaka := fleet.Server{ID: "srv-1", Name: "osaka", Host: "198.51.100.4", Port: 22, User: "ubuntu", Imported: true}
	g.s.Servers = []fleet.Server{osaka}
	g.b.RemoveServer(context.Background(), "srv-1")
	g.b.Seed(osaka)
	g.open()
	return g
}

func TestInstallMonitoringOnAnImportedServer(t *testing.T) {
	g := importedRig(t)
	g.click("Install monitoring")
	g.flush()
	g.want(g.b.Fingerprint, "as ubuntu", "leaves SSH, the firewall and updates as they are", "notification channels")
	g.click("Trust and install")
	g.flush()
	srv, _ := g.s.Server("srv-1")
	if srv.User != fleet.OpsUser || srv.HostKeyFP != g.b.Fingerprint {
		t.Fatalf("store %+v after the install", srv)
	}
	if g.b.Count("History") == 0 || g.b.Count("Stream") == 0 {
		t.Fatal("metrics did not start after the install")
	}
	g.want("No samples yet")
}

func TestFailedInstallOffersRetry(t *testing.T) {
	g := importedRig(t)
	g.b.InstallErr = errors.New("systemctl: gogo-agent failed to start")
	g.click("Install monitoring")
	g.flush()
	g.click("Trust and install")
	g.flush()
	g.want("agent: failed", "gogo-agent failed to start")
	g.click("Retry install")
	g.flush()
	if srv, _ := g.s.Server("srv-1"); srv.User != fleet.OpsUser {
		t.Fatalf("retry did not install: %+v", srv)
	}
}

// With no key in the ssh-agent, the install stops before it connects,
// says what to do, and goes on once the key is loaded.
func TestInstallWaitsForAKeyInTheSSHAgent(t *testing.T) {
	g := importedRig(t)
	g.b.AgentErr = sshx.ErrAgentEmpty
	g.click("Install monitoring")
	g.flush()
	g.want("Your ssh-agent holds no keys", "ssh-add")
	if g.b.Count("Probe") != 0 {
		t.Fatal("connected to the server with nothing to log in with")
	}
	g.b.AgentErr = nil
	g.click("Check again")
	g.flush()
	g.want(g.b.Fingerprint)
}

// A login the server refuses, or a user without password-less sudo, is
// told as what to fix, and the install can be retried.
func TestFailedInstallSaysWhatToFix(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"refused", fmt.Errorf("%w as ubuntu: ssh: unable to authenticate", provisioning.ErrLoginRefused),
			"None of the keys in your ssh-agent logs in as ubuntu@198.51.100.4"},
		{"no sudo", fmt.Errorf("%w: exit status 1", provisioning.ErrNoSudo),
			"ubuntu needs password-less sudo"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := importedRig(t)
			g.b.InstallErr = c.err
			g.click("Install monitoring")
			g.flush()
			g.click("Trust and install")
			g.flush()
			g.want(c.want, "Retry install")
		})
	}
	// gogo refused after the user's login worked: no keys of the user's
	// to load, so the error shows as it is.
	g := importedRig(t)
	g.b.InstallErr = errors.New("provisioning: gogo cannot log in with its key: ssh: unable to authenticate")
	g.click("Install monitoring")
	g.flush()
	g.click("Trust and install")
	g.flush()
	g.want("gogo cannot log in with its key")
	if g.tt.HasText("ssh-add") {
		t.Fatal("tells the user to load a key for a login their keys don't make")
	}
}

func TestOnlyImportedServersOfferTheInstall(t *testing.T) {
	g := newRig(t)
	unfinished := fleet.Server{ID: "srv-1", Name: "web-1", Host: "203.0.113.7", Port: 22, User: "root", HostKeyFP: "SHA256:x"}
	g.s.Servers = []fleet.Server{unfinished}
	g.open()
	if g.tt.HasText("Install monitoring") {
		t.Fatal("offers a monitoring-only install for a server the wizard did not finish")
	}
}

func TestRemovingAnImportedServerSaysItsLoginsStay(t *testing.T) {
	g := importedRig(t)
	g.click("Remove server")
	g.want("The server keeps running with its own login settings.")
}

func TestInstallThatFinishesAfterLeavingAndComingBackStartsMetrics(t *testing.T) {
	g := importedRig(t)
	g.click("Install monitoring")
	g.flush()
	g.click("Trust and install") // still running
	g.p.Close()
	g.p.Open("srv-1")
	g.flush()
	if srv, _ := g.s.Server("srv-1"); srv.User != fleet.OpsUser {
		t.Fatalf("store %+v", srv)
	}
	if g.b.Count("History") == 0 || g.b.Count("Stream") == 0 {
		t.Fatal("the reopened page shows no metrics for the installed server")
	}
}

func TestInstallThatFinishesAfterLeavingStartsNothing(t *testing.T) {
	g := importedRig(t)
	g.click("Install monitoring")
	g.flush()
	g.click("Trust and install")
	g.p.Close()
	g.flush()
	if n := g.b.Count("History") + g.b.Count("Stream"); n != 0 {
		t.Fatalf("%d metric calls for a page that is closed", n)
	}
}

// The heading's subtitle is where the server is, as the dashboard says
// it: no default port, and no host key, which is kept for the end.
func TestSubtitleIsTheAddress(t *testing.T) {
	g := newRig(t)
	srv := web
	srv.Provider, srv.HostKeyFP = "Vultr", "SHA256:abc"
	g.s.Servers = []fleet.Server{srv}
	g.open()
	g.want("Vultr · 203.0.113.7", "Host key SHA256:abc")
	for _, s := range g.tt.Texts() {
		if strings.HasSuffix(s, ":22") || strings.Contains(s, "203.0.113.7 · SHA256") {
			t.Fatalf("subtitle %q", s)
		}
	}
}
