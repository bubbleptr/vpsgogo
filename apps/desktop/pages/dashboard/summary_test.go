package dashboard

import (
	"errors"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
)

var db = fleet.Server{ID: "srv-2", Name: "db-1", Host: "198.51.100.20", Port: 22, User: fleet.OpsUser}

func (g *rig) goOffline(id string) {
	g.b.FailHistory(id, errors.New("ssh: connect: i/o timeout"))
	g.flush()
	for range OfflineAfter - 1 {
		g.tt.Advance(PollEvery)
		g.flush()
	}
}

// The servers card counts the fleet as it is: a removed server no longer
// counts as offline.
func TestSummaryCountsOnlyTheFleet(t *testing.T) {
	g := newRig(t, web, db)
	g.goOffline("srv-2")
	g.want("1 online · 1 offline")

	g.s.RemoveServer("srv-2") // as the server page does
	g.tt.Frame()
	g.want("1 online")
	if g.tt.HasText("offline") || g.tt.HasText("Offline") {
		t.Fatalf("a removed server still counts: %q", g.tt.Texts())
	}
}

// A server whose latest samples breach the default rules counts as an
// alert firing, and its card names what fired.
func TestSummaryCountsAlertsFiring(t *testing.T) {
	g := newRig(t, web, db)
	g.b.SetHistory("srv-1", monitoring.Sample{Time: now.Add(-10 * time.Second), CPU: 5, MemUsed: 95, MemTotal: 100})
	g.b.SetHistory("srv-2", monitoring.Sample{Time: now.Add(-10 * time.Second), CPU: 5, MemUsed: 10, MemTotal: 100})
	g.flush()
	g.want("1 firing", "Memory 95%")
}

// CPU fires only after it stays high for the rule's five minutes, which
// takes more polls than one minute of samples holds.
func TestSummaryKeepsSamplesAcrossPollsForCPU(t *testing.T) {
	g := newRig(t, web)
	at := now
	for i := 0; i <= 11; i++ { // 5.5 minutes of polls at 30 s
		g.b.SetHistory("srv-1", monitoring.Sample{Time: at.Add(-time.Second), CPU: 97})
		g.flush()
		if i < 10 && g.tt.HasText("1 firing") {
			t.Fatalf("fires after %v of high CPU", time.Duration(i)*PollEvery)
		}
		g.tt.Advance(PollEvery)
		at = at.Add(PollEvery)
	}
	g.want("1 firing", "CPU 97% for")
}

func TestSummaryNoAlertsAndNothingDue(t *testing.T) {
	g := newRig(t, web)
	g.flush()
	g.want("None firing", "Nothing due")
}

// Plans that renew within seven days and this month's spend, per currency.
func TestSummaryShowsRenewalsDueAndSpend(t *testing.T) {
	g := newRig(t, web, db)
	g.s.PutPlan(renewal.Subscription{ServerID: "srv-1", ExpiresAt: renewal.Date{Year: 2026, Month: 12, Day: 6}, Cycle: renewal.Monthly, Price: "5.99", Currency: "USD"})
	g.s.PutPlan(renewal.Subscription{ServerID: "srv-2", ExpiresAt: renewal.Date{Year: 2026, Month: 12, Day: 20}, Cycle: renewal.Yearly, Price: "48", Currency: "EUR"})
	g.tt.Frame()
	g.want("1 plan", "web-1", "48 EUR · 5.99 USD")
}

// Offline is grey, as no data is: red stays for alerts (docs/SPEC.md §9.2).
func TestOfflineIsGreyNotRed(t *testing.T) {
	for _, c := range []struct {
		st    status
		label string
		want  theme.Status
	}{
		{status{fails: OfflineAfter}, "Offline", theme.Idle},
		{status{}, "Unknown", theme.Idle},
		{status{ok: true}, "Online", theme.Good},
	} {
		s, label := c.st.state()
		if s != c.want || label != c.label {
			t.Errorf("%+v: %q in %v, want %q in %v", c.st, label, s, c.label, c.want)
		}
	}
}

// A server whose CPU has been high for a while shows its alert on the
// first load: the first poll looks back as far as the CPU rule does.
func TestSummaryShowsALongCPUAlertOnFirstLoad(t *testing.T) {
	g := newRig(t, web)
	var hist []monitoring.Sample
	for at := now.Add(-10 * time.Minute); !at.After(now); at = at.Add(10 * time.Second) {
		hist = append(hist, monitoring.Sample{Time: at, CPU: 95})
	}
	g.b.SetHistory("srv-1", hist...)
	g.flush()
	g.want("1 firing", "CPU 95% for")
}
