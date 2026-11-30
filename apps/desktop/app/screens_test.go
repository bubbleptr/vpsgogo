package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/monitoring"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/egoist/mygo/ui"
)

// scene drives a fresh app over fake data to one screen.
type scene struct {
	name string
	show func(s *shot)
}

// shot is one app under a tester, for a scene to drive.
type shot struct {
	t  *testing.T
	b  *fake.Backend
	r  *async.Manual
	tt *ui.Tester
	w  int
	h  int
}

func (s *shot) flush() { s.r.Flush(); s.tt.Frame() }

func (s *shot) click(label string) {
	s.t.Helper()
	if err := s.tt.Click(label); err != nil {
		s.t.Fatalf("click %q: %v", label, err)
	}
}

// reveal scrolls the page until label shows, as in the 720×480 renders:
// until it is in the top three quarters of the window, clear of what is
// pinned below the scroll area, or the page scrolls no further.
func (s *shot) reveal(label string) {
	for range 20 {
		r, ok := s.tt.Find(label)
		if !ok || r.Y+r.H <= float32(s.h)*3/4 {
			return
		}
		s.tt.Scroll(float32(s.w)/2, float32(s.h)/2, 0, 200)
		if moved, _ := s.tt.Find(label); moved.Y == r.Y {
			return
		}
	}
}

func (s *shot) typeInto(label, text string) { s.click(label); s.tt.Type(text) }

// seeded is a fleet of four: web-1 renews in 4 days, db-1 does not answer,
// vpn-1 has no plan and its disk is nearly full, and osaka was imported by
// the user's agent and has no monitoring yet.
func seeded(b *fake.Backend) {
	for i, srv := range []fleet.Server{
		{ID: "srv-1", Name: "web-1", Host: "203.0.113.7", Port: 22, Provider: "Vultr", HostKeyFP: "SHA256:Qm9vdGluZyB0aGUgc2VydmVyIGtleQ"},
		{ID: "srv-2", Name: "db-1", Host: "198.51.100.20", Port: 2222},
		{ID: "srv-3", Name: "vpn-1", Host: "vpn.example.com", Port: 22},
		{ID: "srv-4", Name: "osaka", Host: "198.51.100.4", Port: 22, User: "root", Provider: "DMIT", Imported: true},
	} {
		srv.CreatedAt = now.Add(-time.Duration(i+1) * 24 * time.Hour)
		b.Seed(srv)
	}
	b.SeedPlan(renewal.Subscription{ServerID: "srv-1", ExpiresAt: renewal.Date{Year: 2026, Month: 12, Day: 5}, Cycle: renewal.Monthly, Price: "5.99", Currency: "USD"})
	b.SeedPlan(renewal.Subscription{ServerID: "srv-4", ExpiresAt: renewal.Date{Year: 2027, Month: 1, Day: 31}, Cycle: renewal.Yearly, Price: "60", Currency: "USD"})
	b.SeedPlan(renewal.Subscription{ServerID: "srv-2", ExpiresAt: renewal.Date{Year: 2027, Month: 3, Day: 18}, Cycle: renewal.Yearly, Price: "48", Currency: "EUR"})
	var hist []monitoring.Sample
	for i := range 60 {
		at := now.Add(-time.Duration(60-i) * time.Minute)
		hist = append(hist, monitoring.Sample{
			Time: at, CPU: 20 + 18*float64(i%7) + float64(i%3)*4, MemUsed: (1 << 30) + uint64(i%12)*(40<<20), MemTotal: 2 << 30,
			NetRx: float64(2000 + 900*(i%5)), NetTx: float64(800 + 300*(i%4)),
			Disks: []monitoring.Disk{{Mount: "/", Used: 11 << 30, Total: 40 << 30}},
		})
	}
	hist = append(hist, monitoring.Sample{Time: now.Add(-20 * time.Second), CPU: 37, MemUsed: 1536 << 20, MemTotal: 2 << 30,
		NetRx: 4096, NetTx: 1024, Disks: []monitoring.Disk{{Mount: "/", Used: 11 << 30, Total: 40 << 30}}})
	b.SetHistory("srv-1", hist...)
	full := hist[len(hist)-1] // vpn-1's disk is past the 85% alert rule
	full.Disks = []monitoring.Disk{{Mount: "/", Used: 37 << 30, Total: 40 << 30}}
	b.SetHistory("srv-3", full)
	b.FailHistory("srv-2", errors.New("ssh: connect: i/o timeout"))
	b.SaveSettings(nil, services.Settings{Timezone: "Asia/Shanghai", RemindHour: 9,
		Channels: []notify.ChannelConfig{{Type: "telegram", Token: "123:abc", ChatID: "42"}}})
}

var scenes = []scene{
	{"dashboard", func(s *shot) {
		for range 2 { // db-1 goes offline after three failed polls
			s.tt.Advance(30 * time.Second)
			s.flush()
		}
	}},
	{"dashboard-empty", nil},
	{"welcome", nil},
	{"welcome-agent", func(s *shot) {
		s.click("Let my agent use VPSGoGo")
		s.flush()
		s.tt.Advance(time.Second)
		s.flush()
		s.reveal("Continue")
	}},
	{"welcome-notify", func(s *shot) { s.click("Skip this step") }},
	{"welcome-server", func(s *shot) {
		s.click("Skip this step")
		s.reveal("Skip this step")
		s.click("Skip this step")
	}},
	{"welcome-imported", func(s *shot) {
		s.click("Skip this step")
		s.reveal("Skip this step")
		s.click("Skip this step")
	}},
	{"dashboard-large-text", func(s *shot) {
		// The desktop's larger text and a pink accent.
		s.tt.SetPreferences(ui.Preferences{TextScale: 1.4, Accent: ui.RGB(219, 39, 119)})
		s.flush()
	}},
	{"wizard", func(s *shot) {
		s.click("Add server")
		s.typeInto("Name", "web-2")
		s.typeInto("Host", "")
		s.click("Connect")
	}},
	{"wizard-plan", func(s *shot) {
		s.click("Add server")
		s.typeInto("Host", "203.0.113.9")
		s.typeInto("Root password", "not-shown")
		s.click("Connect")
		s.flush()
		s.click("Trust this server")
		s.typeInto("Price", "4.50")
	}},
	{"wizard-setup", func(s *shot) {
		s.b.ProvisionFailAt = 4
		s.click("Add server")
		s.typeInto("Host", "203.0.113.9")
		s.click("Connect")
		s.flush()
		s.click("Trust this server")
		s.click("Skip")
		s.flush()
	}},
	{"server", func(s *shot) {
		s.reveal("Open web-1")
		s.click("Open web-1")
		s.flush()
	}},
	{"server-not-set-up", func(s *shot) {
		s.reveal("Open osaka")
		s.click("Open osaka")
		s.flush()
	}},
	{"server-install", func(s *shot) {
		s.reveal("Open osaka")
		s.click("Open osaka")
		s.flush()
		s.click("Install monitoring")
		s.flush()
	}},
	{"install-all", func(s *shot) {
		s.click("Install monitoring on 1 server")
		s.flush()
	}},
	{"server-install-no-key", func(s *shot) {
		s.b.AgentErr = sshx.ErrAgentEmpty
		s.reveal("Open osaka")
		s.click("Open osaka")
		s.flush()
		s.click("Install monitoring")
		s.flush()
	}},
	{"server-remove", func(s *shot) {
		s.reveal("Open web-1")
		s.click("Open web-1")
		s.flush()
		s.reveal("Remove server")
		s.click("Remove server")
	}},
	{"server-delete-plan", func(s *shot) {
		s.reveal("Open web-1")
		s.click("Open web-1")
		s.flush()
		s.reveal("Delete plan")
		s.click("Delete plan")
	}},
	{"server-alert", func(s *shot) {
		s.reveal("Open vpn-1")
		s.click("Open vpn-1")
		s.flush()
	}},
	{"wizard-cycle-open", func(s *shot) {
		s.click("Add server")
		s.typeInto("Host", "203.0.113.9")
		s.click("Connect")
		s.flush()
		s.click("Trust this server")
		s.click("Monthly")
	}},
	{"wizard-date-open", func(s *shot) {
		s.click("Add server")
		s.typeInto("Host", "203.0.113.9")
		s.click("Connect")
		s.flush()
		s.click("Trust this server")
		s.click("12/31/2026")
	}},
	{"wizard-busy", func(s *shot) {
		s.click("Add server")
		s.typeInto("Host", "203.0.113.9")
		s.click("Connect")
		s.flush()
		s.click("Trust this server")
		s.click("Skip") // setup waits for the runner
	}},
	{"server-plan", func(s *shot) {
		s.reveal("Open web-1")
		s.click("Open web-1")
		s.flush()
		s.reveal("Remove server")
	}},
	{"renewals", func(s *shot) { s.click("Renewals") }},
	{"renewals-plans", func(s *shot) {
		s.click("Renewals")
		s.reveal("Mark db-1 renewed")
	}},
	{"settings", func(s *shot) { s.click("Settings") }},
	{"settings-save", func(s *shot) {
		s.click("Settings")
		s.reveal("Save")
	}},
	{"settings-mcp", func(s *shot) {
		s.click("Settings")
		s.reveal("Let my agent use VPSGoGo")
		s.click("Let my agent use VPSGoGo")
		s.tt.Advance(time.Second) // the switch's thumb slides over
		s.flush()
		s.reveal("Copy prompt")
	}},
}

// TestScreens renders every page in light and dark at 2x, and in light in
// a 720×480 window, into the directory $SCREENS names, to look at: the
// gate of docs/SPEC.md §8 M5b. It checks only that the appearances differ;
// fonts differ between machines, so pixels are not compared to a golden.
func TestScreens(t *testing.T) {
	dir := os.Getenv("SCREENS")
	if dir == "" {
		t.Skip("set SCREENS to a directory to render the screens into")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenes {
		t.Run(sc.name, func(t *testing.T) {
			light := render(t, sc, false, 1280, 820)
			dark := render(t, sc, true, 1280, 820)
			if bytes.Equal(light.Pix, dark.Pix) {
				t.Error("light and dark render the same")
			}
			write(t, filepath.Join(dir, sc.name+"-light.png"), light)
			write(t, filepath.Join(dir, sc.name+"-dark.png"), dark)
			write(t, filepath.Join(dir, sc.name+"-720x480.png"), render(t, sc, false, 720, 480))
		})
	}
}

func render(t *testing.T, sc scene, dark bool, w, h int) *image.RGBA {
	s := &shot{t: t, b: fake.New(), r: &async.Manual{}, w: w, h: h}
	switch {
	case strings.HasPrefix(sc.name, "welcome"): // a fresh install
		s.b.NotOnboarded = true
		if sc.name == "welcome-imported" {
			s.b.Seed(fleet.Server{ID: "srv-4", Name: "osaka", Host: "198.51.100.4", Port: 22, User: "root", Imported: true})
		}
	case sc.name != "dashboard-empty":
		seeded(s.b)
	}
	a := New(Options{Backend: s.b, Runner: s.r, Now: func() time.Time { return now },
		Info: services.AppInfo{Version: "0.5.0", OS: "darwin", Arch: "arm64",
			Executable: "/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo"}})
	s.tt = ui.NewTesterWith(a.View, w, h, ui.TesterOptions{Dark: dark})
	s.tt.SetTitleBar(macBar) // as the window, which has no title bar
	s.tt.SetScale(2)
	s.flush()
	s.flush() // the dashboard's first polls
	if sc.show != nil {
		sc.show(s)
	}
	s.tt.Frame()
	return s.tt.Image()
}

func write(t *testing.T, path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
