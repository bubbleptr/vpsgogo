package welcome

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/agentsetup"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/egoist/mygo/ui"
)

const (
	hookURL    = "https://hooks.example.com/s3cr3t-path"
	executable = "/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo"
)

type rig struct {
	t    *testing.T
	b    *fake.Backend
	r    *async.Manual
	s    *store.Store
	p    *Page
	tt   *ui.Tester
	done []bool // OnDone's addServer, per call
}

// newRig starts the wizard on a fresh install: the settings as the live
// backend reads them before anything was saved.
func newRig(t *testing.T, saved services.Settings) *rig {
	g := &rig{t: t, b: fake.New(), r: &async.Manual{}, s: &store.Store{Loaded: true, Settings: saved}}
	g.b.NotOnboarded = true
	g.p = New(Options{Backend: g.b, Runner: g.r, Store: g.s,
		Info:   services.AppInfo{Version: "0.1.0", Executable: executable},
		OnDone: func(add bool) { g.done = append(g.done, add) }})
	g.p.Open()
	g.tt = ui.NewTester(g.p.View, 1000, 1200)
	return g
}

func (g *rig) click(s string) {
	g.t.Helper()
	if err := g.tt.Click(s); err != nil {
		g.t.Fatalf("click %q: %v; texts %q", s, err, g.tt.Texts())
	}
	g.noSecrets()
}

func (g *rig) typeInto(label, text string) {
	g.t.Helper()
	g.click(label)
	g.tt.Type(text)
	g.noSecrets()
}

func (g *rig) flush() {
	g.r.Flush()
	g.tt.Frame()
	g.noSecrets()
}

func (g *rig) want(texts ...string) {
	g.t.Helper()
	for _, s := range texts {
		if !g.tt.HasText(s) {
			g.t.Fatalf("no %q among %q", s, g.tt.Texts())
		}
	}
}

func (g *rig) noSecrets() {
	g.t.Helper()
	shown := g.tt.Texts()
	for _, a := range g.tt.AccessAll() {
		shown = append(shown, a.Value)
	}
	for _, s := range shown {
		if strings.Contains(s, "s3cr3t") {
			g.t.Fatalf("a secret shows in %q", s)
		}
	}
}

// saves returns the settings each SaveSettings got.
func (g *rig) saves() []services.Settings {
	var out []services.Settings
	for _, c := range g.b.Calls() {
		if c.Method == "SaveSettings" {
			out = append(out, c.Args[0].(services.Settings))
		}
	}
	return out
}

// toNotify skips the agent step, where the wizard starts.
func (g *rig) toNotify() {
	g.t.Helper()
	g.click("Skip this step")
	g.want("Step 2 of 3", "Notifications (optional)")
}

func TestWalkThroughKeepsTheOtherSettings(t *testing.T) {
	saved := services.Settings{Timezone: "Asia/Shanghai", RemindHour: 9}
	g := newRig(t, saved)
	g.want("Step 1 of 3", agentsetup.Disclosure)
	if g.tt.HasText("Webhook URL") {
		t.Fatal("asks for notifications first")
	}
	if g.tt.HasText(agentsetup.Prompt(executable)) {
		t.Fatal("shows the setup prompt before the user agreed")
	}
	g.click(agentsetup.SwitchLabel)
	g.flush()
	want := saved
	want.MCP = true
	if got := g.saves(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("step 1 saved %+v, want %+v", got, want)
	}
	g.want(agentsetup.Prompt(executable), "Copy prompt")
	g.click("Continue")

	g.want("Step 2 of 3", "Notifications (optional)")
	g.typeInto("Webhook URL", hookURL)
	g.click("Send test message")
	g.flush()
	g.want("Test message sent")
	g.click("Continue")
	g.flush()
	want.Channels = []notify.ChannelConfig{{Type: "webhook", URL: hookURL}}
	if got := g.saves(); len(got) != 2 || !reflect.DeepEqual(got[1], want) {
		t.Fatalf("step 2 saved %+v, want %+v", got, want)
	}

	g.want("Step 3 of 3")
	g.click("Add a server")
	g.flush()
	if g.b.Count("FinishOnboarding") != 1 || !reflect.DeepEqual(g.done, []bool{true}) {
		t.Fatalf("FinishOnboarding ×%d, done %v", g.b.Count("FinishOnboarding"), g.done)
	}
	if !reflect.DeepEqual(g.s.Settings, want) {
		t.Fatalf("the store has %+v", g.s.Settings)
	}
}

func TestSkipSetupSavesNothing(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.click("Skip setup")
	g.flush()
	if g.b.Count("SaveSettings") != 0 || g.b.Count("FinishOnboarding") != 1 || !reflect.DeepEqual(g.done, []bool{false}) {
		t.Fatalf("calls %v, done %v", g.b.Calls(), g.done)
	}
}

func TestSkippingEachStepSavesNothing(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.toNotify()
	g.click("Skip this step")
	g.want("Step 3 of 3")
	g.click("Later")
	g.flush()
	if g.b.Count("SaveSettings") != 0 || !reflect.DeepEqual(g.done, []bool{false}) {
		t.Fatalf("calls %v, done %v", g.b.Calls(), g.done)
	}
}

func TestABadChannelStaysOnTheStep(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.toNotify()
	g.typeInto("Webhook URL", "not a url")
	g.click("Continue")
	g.tt.Frame()
	if g.r.Pending() != 0 {
		t.Fatal("saved a channel notify would refuse")
	}
	if !g.tt.HasText("Step 2 of 3") {
		t.Fatal("moved on")
	}
}

func TestContinueWaitsForTheSave(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.toNotify()
	g.typeInto("Webhook URL", hookURL)
	g.click("Continue")
	if a, _ := g.tt.AccessByRole(ui.RoleButton, "Continue"); !a.Disabled {
		t.Fatal("Continue is enabled while saving")
	}
	g.flush()
	g.want("Step 3 of 3")
}

// After quitting mid-wizard, the channel saved last time shows instead of
// a form that would add it again.
func TestAChannelFromBeforeIsKept(t *testing.T) {
	hook := notify.ChannelConfig{Type: "webhook", URL: hookURL}
	g := newRig(t, services.Settings{RemindHour: 9, Channels: []notify.ChannelConfig{hook}})
	g.toNotify()
	g.want("Notifications go to Webhook. Change them in Settings.")
	if _, ok := g.tt.AccessByRole(ui.RoleTextField, "Webhook URL"); ok {
		t.Fatal("offers to add a channel again")
	}
	g.click("Continue")
	g.want("Step 3 of 3")
	if g.b.Count("SaveSettings") != 0 {
		t.Fatal("saved the channels again")
	}
}

// Servers the user's agent registers during the wizard arrive by a refresh
// of the store; the last step then has nothing to add.
func TestServersImportedOnTheWayFinish(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9, MCP: true})
	g.want("Step 1 of 3", agentsetup.Prompt(executable)) // MCP was on already
	g.s.Servers = []fleet.Server{{ID: "a", Name: "tokyo", Imported: true}, {ID: "b", Name: "osaka", Imported: true}}
	g.click("Continue")
	g.click("Skip this step")
	g.want("Step 3 of 3", "Your agent added 2 servers.")
	if _, ok := g.tt.AccessByRole(ui.RoleButton, "Add a server"); ok {
		t.Fatal("asks for a first server although there are two")
	}
	g.click("Finish")
	g.flush()
	if !reflect.DeepEqual(g.done, []bool{false}) {
		t.Fatalf("done %v", g.done)
	}
}

// A failed FinishOnboarding still lets the user in; the wizard is back on
// the next launch.
func TestFinishThatFailsStillLetsTheUserIn(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.b.FinishErr = errors.New("disk full")
	g.click("Skip setup")
	g.flush()
	if !reflect.DeepEqual(g.done, []bool{false}) {
		t.Fatalf("done %v", g.done)
	}
}

// SaveSettings is not a transaction: MCP may be on although the save
// failed. The switch then shows what is stored.
func TestAFailedSaveShowsWhatWasStored(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.b.PartialSaveErr = errors.New("services: store the channels: keychain locked")
	g.click(agentsetup.SwitchLabel)
	g.flush()
	g.flush() // the settings read back
	g.want("services: store the channels: keychain locked", agentsetup.Prompt(executable))
	if a, _ := g.tt.AccessByRole(ui.RoleSwitch, agentsetup.SwitchLabel); !a.Checked || !g.s.Settings.MCP {
		t.Fatalf("the switch shows %v, the store %v; MCP is on", a.Checked, g.s.Settings.MCP)
	}
}
