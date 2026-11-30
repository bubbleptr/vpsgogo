package settings

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/agentsetup"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/egoist/mygo/ui"
)

const (
	hookURL = "https://hooks.example.com/s3cr3t-path"
	botTok  = "123456:bot-token-secret"

	executable = "/Applications/VPS GoGo.app/Contents/MacOS/vpsgogo"
)

type rig struct {
	t  *testing.T
	b  *fake.Backend
	r  *async.Manual
	s  *store.Store
	p  *Page
	tt *ui.Tester
}

func newRig(t *testing.T, saved services.Settings) *rig {
	g := &rig{t: t, b: fake.New(), r: &async.Manual{}, s: &store.Store{Loaded: true, Settings: saved}}
	g.p = New(Options{Backend: g.b, Runner: g.r, Store: g.s,
		Info: services.AppInfo{Version: "0.1.0-test", OS: "darwin", Arch: "arm64", Executable: executable}})
	g.p.Open()
	g.tt = ui.NewTester(g.p.View, 1200, 1400)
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

// noSecrets fails if a secret shows as a text or as a control's value.
func (g *rig) noSecrets() {
	g.t.Helper()
	shown := g.tt.Texts()
	for _, a := range g.tt.AccessAll() {
		shown = append(shown, a.Value)
	}
	for _, s := range shown {
		for _, secret := range []string{hookURL, botTok, "s3cr3t"} {
			if strings.Contains(s, secret) {
				g.t.Fatalf("a secret shows in %q", s)
			}
		}
	}
}

func TestShowsAppInfoAndDefaults(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.want("VPSGoGo v0.1.0-test · darwin/arm64", "No channels yet")
}

func TestWebhookTestAndSave(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.click("Add channel")
	g.want("Webhook")
	g.typeInto("Webhook URL", hookURL)
	g.click("Send test message")
	g.flush()
	g.want("Test message sent")
	if g.b.Count("TestChannel") != 1 {
		t.Fatal("no test was sent")
	}
	g.b.TestChannelErr = errors.New("notify: webhook answered 500")
	g.click("Send test message")
	g.flush()
	g.want("notify: webhook answered 500")

	g.typeInto("Timezone", "Asia/Shanghai")
	g.click("Save")
	g.flush()
	g.want("Settings saved")
	got := g.b.SavedSettings()
	if got.Timezone != "Asia/Shanghai" || got.RemindHour != 9 || len(got.Channels) != 1 ||
		!reflect.DeepEqual(got.Channels[0], notify.ChannelConfig{Type: "webhook", URL: hookURL}) {
		t.Fatalf("saved %+v", got)
	}
	if g.s.Settings.Timezone != "Asia/Shanghai" {
		t.Fatal("the store keeps the old settings")
	}
}

func TestInvalidChannelIsNotTested(t *testing.T) {
	g := newRig(t, services.Settings{})
	g.click("Add channel")
	g.typeInto("Webhook URL", "http://plain.example.com")
	g.click("Send test message")
	g.flush()
	g.want("url must be an https URL")
	if g.b.Count("TestChannel") != 0 {
		t.Fatal("tested a channel that is not valid")
	}
	g.click("Save")
	g.flush()
	if g.b.Count("SaveSettings") != 0 {
		t.Fatal("saved a channel that is not valid")
	}
}

func TestTelegramSecretsStayHidden(t *testing.T) {
	g := newRig(t, services.Settings{})
	g.click("Webhook")
	g.click("Telegram")
	g.click("Add channel")
	g.typeInto("Bot token", botTok)
	g.typeInto("Chat ID", "42")
	g.click("Save")
	g.flush()
	if ch := g.b.SavedSettings().Channels; len(ch) != 1 || ch[0].Token != botTok || ch[0].ChatID != "42" {
		t.Fatalf("saved %+v", ch)
	}
	g.click("Remove channel")
	g.want("No channels yet")
}

func TestSMTPRecipients(t *testing.T) {
	g := newRig(t, services.Settings{})
	g.click("Webhook")
	g.click("Email (SMTP)")
	g.click("Add channel")
	g.typeInto("SMTP host", "smtp.example.com")
	g.typeInto("From address", "gogo@example.com")
	g.typeInto("To addresses", "a@example.com, b@example.com")
	g.click("Save")
	g.flush()
	ch := g.b.SavedSettings().Channels
	if len(ch) != 1 || len(ch[0].To) != 2 || ch[0].To[1] != "b@example.com" || ch[0].Port != 587 {
		t.Fatalf("saved %+v", ch)
	}
}

func TestMCPSwitchShowsTheSetupPromptAndSaves(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	const label = "Let my agent use VPSGoGo"
	prompt := agentsetup.Prompt(executable)
	if a, ok := g.tt.AccessByRole(ui.RoleSwitch, label); !ok || a.Checked {
		t.Fatalf("the switch is not there and off: %+v %v", a, ok)
	}
	if g.tt.HasText(prompt) {
		t.Fatal("shows the setup prompt while off")
	}
	g.click(label)
	if a, _ := g.tt.AccessByRole(ui.RoleSwitch, label); !a.Checked {
		t.Fatal("the switch did not turn on")
	}
	g.want(prompt)
	g.click("Copy prompt")
	g.click("Save")
	g.flush()
	g.want("Settings saved")
	if !g.b.SavedSettings().MCP || !g.s.Settings.MCP {
		t.Fatalf("saved %+v", g.b.SavedSettings())
	}
}

func TestUnknownTimezone(t *testing.T) {
	g := newRig(t, services.Settings{})
	g.typeInto("Timezone", "Mars/Olympus")
	g.click("Save")
	g.want(`Unknown timezone "Mars/Olympus"`)
	if g.r.Pending() != 0 {
		t.Fatal("saved an unknown timezone")
	}
}

func TestPrivateCAIsChecked(t *testing.T) {
	g := newRig(t, services.Settings{})
	g.click("Add channel")
	g.typeInto("Webhook URL", hookURL)
	if g.tt.HasText("Private CA (PEM)") {
		t.Fatal("the private CA shows before Advanced is opened")
	}
	g.click("Advanced")
	g.typeInto("Private CA (PEM)", "not a certificate")
	g.click("Save")
	g.want("ca contains no PEM certificate")
	if g.r.Pending() != 0 {
		t.Fatal("saved a CA that is not PEM")
	}
}

func TestReopeningMidSaveKeepsTheDraft(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.typeInto("Timezone", "Asia/Tokyo")
	g.click("Save")
	g.p.Open() // the user left and came back before the save finished
	g.tt.Frame()
	if a, _ := g.tt.AccessByRole(ui.RoleComboBox, "Timezone"); a.Value != "Asia/Tokyo" {
		t.Fatalf("the draft was rebuilt mid-save: timezone %q", a.Value)
	}
	if a, _ := g.tt.AccessByRole(ui.RoleButton, "Save"); !a.Disabled {
		t.Fatal("Save is enabled while a save is in flight")
	}
	g.flush()
	g.want("Settings saved")
	if g.s.Settings.Timezone != "Asia/Tokyo" {
		t.Fatalf("the store has %q", g.s.Settings.Timezone)
	}
	g.p.Open()
	g.tt.Frame()
	if a, _ := g.tt.AccessByRole(ui.RoleComboBox, "Timezone"); a.Value != "Asia/Tokyo" {
		t.Fatalf("after the save, the draft has %q", a.Value)
	}
}

func TestSaveThatDidNotSyncOffersRetry(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.typeInto("Timezone", "Asia/Tokyo")
	g.b.SyncErr = errors.New("web-1: connection refused")
	g.click("Save")
	g.flush()
	g.want("Saved, but some agents weren't updated: web-1: connection refused")
	if g.s.Settings.Timezone != "Asia/Tokyo" {
		t.Fatal("the store missed settings that were saved")
	}
	g.b.SyncErr = nil
	g.click("Retry sync")
	g.flush()
	g.want("Settings saved")
	if g.tt.HasText("weren't updated") || g.b.Count("SaveSettings") != 2 || g.b.SavedSettings().Timezone != "Asia/Tokyo" {
		t.Fatalf("retry: %+v", g.b.SavedSettings())
	}
}

// A copy macOS moved aside until it is in Applications is gone after a
// restart: no prompt names it. agentsetup.Temporary covers disk images.
func TestNoSetupPromptForATemporaryCopy(t *testing.T) {
	for _, exe := range []string{
		"/private/var/folders/x1/abc/T/AppTranslocation/0A1B/d/VPSGoGo.app/Contents/MacOS/VPSGoGo",
	} {
		g := newRig(t, services.Settings{RemindHour: 9, MCP: true})
		g.p.o.Info.Executable = exe
		g.tt.Frame()
		g.want("Move VPSGoGo to Applications")
		if g.tt.HasText(agentsetup.Prompt(exe)) || g.tt.HasText("Copy prompt") {
			t.Errorf("%s: offers a prompt that names a temporary copy", exe)
		}
	}
}

// Save stays in view on a page longer than the window: the page holds a
// draft until it.
func TestSaveIsInViewOnALongPage(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9, Channels: []notify.ChannelConfig{
		{Type: "webhook", URL: hookURL}, {Type: "webhook", URL: hookURL}, {Type: "webhook", URL: hookURL}}})
	g.tt.SetSize(1000, 600)
	g.tt.Frame()
	r, ok := g.tt.Find("Save")
	if !ok || r.Y+r.H > 600 {
		t.Fatalf("Save at %+v in a 600-high window", r)
	}
}

// What Save answers shows in view, however far down the page the user
// scrolled before saving.
func TestSaveErrorIsInViewAfterScrolling(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9, Channels: []notify.ChannelConfig{
		{Type: "webhook", URL: hookURL}, {Type: "webhook", URL: hookURL}, {Type: "webhook", URL: hookURL}}})
	g.tt.SetSize(1000, 600)
	g.typeInto("Timezone", "Mars/Olympus")
	g.tt.Scroll(500, 400, 0, 2000)
	g.tt.Frame()
	g.click("Save")
	var r ui.Rect
	ok := false
	for _, s := range g.tt.Texts() {
		if strings.HasPrefix(s, `Unknown timezone "Mars/Olympus"`) {
			r, ok = g.tt.Find(s)
		}
	}
	// A text the scroll clips out of view has no width.
	if !ok || r.W == 0 || r.Y < 0 || r.Y+r.H > 600 {
		t.Fatalf("error at %+v (found %v) in a 600-high window; texts %q", r, ok, g.tt.Texts())
	}
}

// A sync warning listing many servers keeps the form and Retry sync in
// reach: the area above the scroll stays short and scrolls itself.
func TestALongSyncWarningLeavesTheFormInReach(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.tt.SetSize(720, 480)
	var errs []error
	for i := range 40 {
		errs = append(errs, fmt.Errorf("srv-%d: dial tcp 198.51.100.%d:22: connection refused", i, i))
	}
	g.b.SyncErr = errors.Join(errs...)
	g.click("Save")
	g.flush()
	for _, s := range []string{"Retry sync", "Timezone"} {
		if r, ok := g.tt.Find(s); !ok || r.W == 0 || r.Y+r.H > 480 {
			t.Errorf("%s at %+v in a 480-high window", s, r)
		}
	}
}

// The reminder hour is chosen among the hours of the day.
func TestRemindHourIsChosenAmongTheHours(t *testing.T) {
	g := newRig(t, services.Settings{RemindHour: 9})
	g.click("09:00")
	g.click("21:00")
	g.click("Save")
	g.flush()
	if h := g.b.SavedSettings().RemindHour; h != 21 {
		t.Fatalf("saved hour %d", h)
	}
}

// Typing a timezone suggests the system's zones.
func TestTimezoneSuggestsZones(t *testing.T) {
	if len(zones()) == 0 {
		t.Skip("this system lists no timezones")
	}
	g := newRig(t, services.Settings{})
	g.typeInto("Timezone", "Asia/Shang")
	g.want("Asia/Shanghai")
}
