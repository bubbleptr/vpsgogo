// Package settings is the settings page: the user's timezone and reminder
// hour, notification channels with a test message each, and the switch for
// the MCP server with a prompt that has the user's agent set itself up
// (docs/SPEC.md §4.3, §4.4, §4.5). Secrets go in password inputs and are
// never shown as text.
package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/egoist/mygo/ui"
)

// Types are the channel types, as notify names them.
var Types = []string{"webhook", "telegram", "ntfy", "smtp"}

var titles = map[string]string{"webhook": "Webhook", "telegram": "Telegram", "ntfy": "ntfy", "smtp": "Email (SMTP)"}

// Options are what the page needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Info    services.AppInfo
}

// channel is one channel being edited.
type channel struct {
	cfg    notify.ChannelConfig
	port   float64 // smtp
	to     string  // smtp: comma-separated
	result string
	failed bool
}

func (ch *channel) config() notify.ChannelConfig {
	cfg := ch.cfg
	if cfg.Type == "smtp" {
		cfg.Port = int(ch.port)
		cfg.To = nil
		for _, a := range strings.Split(ch.to, ",") {
			if a = strings.TrimSpace(a); a != "" {
				cfg.To = append(cfg.To, a)
			}
		}
	}
	return cfg
}

// SetupGuide is what the setup prompt sends the agent to read.
const SetupGuide = "https://raw.githubusercontent.com/bubbleptr/vpsgogo/main/docs/agent-setup.md"

// Page is the settings page's state: a draft of the settings until Save.
type Page struct {
	o        Options
	timezone string
	hour     float64
	channels []*channel
	mcp      bool
	newType  string
	msg      string
	err      string
	busy     bool // a save is in flight
	warn     string
	unsynced services.Settings // what Retry sync sends again
	// gen counts drafts: a save's result shows only on the draft it saved.
	gen int
}

// New returns the page; Open fills it from the store.
func New(o Options) *Page { return &Page{o: o, newType: Types[0]} }

// Open starts a draft of the stored settings.
// While a save is in flight it keeps the draft being saved, which the
// store does not hold yet.
func (p *Page) Open() {
	if p.busy {
		return
	}
	s := p.o.Store.Settings
	*p = Page{o: p.o, gen: p.gen + 1, newType: Types[0], timezone: s.Timezone, hour: float64(s.RemindHour), mcp: s.MCP}
	for _, cfg := range s.Channels {
		ch := &channel{cfg: cfg, port: float64(cfg.Port), to: strings.Join(cfg.To, ", ")}
		if cfg.Type == "smtp" && cfg.Port == 0 {
			ch.port = 587
		}
		p.channels = append(p.channels, ch)
	}
}

// View builds the page.
func (p *Page) View(c *ui.Context) {
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(24).Gap(16).MaxWidth(760).Children(func() {
			ui.Text(c, "Preferences").FontSize(kit.Rem(c, 24)).FontWeight(700)
			kit.Card(c).Children(func() {
				ui.Form(c, func() {
					ui.Field(c, "Timezone", func() { ui.TextInput(c, &p.timezone).Placeholder("System") }).
						Description("Such as Asia/Shanghai. Renewal dates and reminders follow it.")
					ui.Field(c, "Remind at hour", func() { ui.NumberInput(c, &p.hour, 0, 23, 1) })
				})
			})
			p.channelsView(c)
			p.mcpView(c)
			ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
				if kit.GlassButton(c, "Save").Disabled(p.busy).Clicked() {
					p.save()
				}
				if p.msg != "" {
					ui.Text(c, p.msg).TextColor(theme.Text(c, theme.Good))
				}
				if p.warn != "" {
					ui.Text(c, p.warn).TextColor(theme.Text(c, theme.Warn))
					if ui.Button(c, "Retry sync").Disabled(p.busy).Clicked() {
						p.send(p.unsynced)
					}
				}
				if p.err != "" {
					ui.Text(c, p.err).TextColor(theme.Text(c, theme.Bad))
				}
			})
			ui.Divider(c)
			kit.Muted(c, fmt.Sprintf("VPSGoGo v%s · %s/%s", p.o.Info.Version, p.o.Info.OS, p.o.Info.Arch)).FontSize(kit.Rem(c, 12))
		})
	})
}

func (p *Page) channelsView(c *ui.Context) {
	ui.Text(c, "Notification channels").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Muted(c, "Make a bot or webhook just for VPSGoGo: a copy of its token is kept on each server.").Wrap()
	if len(p.channels) == 0 {
		kit.Muted(c, "No channels yet")
	}
	remove := -1
	for i, ch := range p.channels {
		// Labels stay unique when there are several channels.
		n := ""
		if i > 0 {
			n = fmt.Sprintf(" #%d", i+1)
		}
		kit.Card(c.Key(ch)).Children(func() {
			ui.Text(c, titles[ch.cfg.Type]+n).FontWeight(700)
			ui.Form(c, func() { fields(c, ch, n) })
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Button(c, "Send test message"+n).Clicked() {
					p.test(ch)
				}
				if ui.Button(c, "Remove channel"+n).Clicked() {
					remove = i
				}
				if ch.result != "" {
					s := theme.Good
					if ch.failed {
						s = theme.Bad
					}
					ui.Text(c, ch.result).TextColor(theme.Text(c, s)).Wrap()
				}
			})
		})
	}
	if remove >= 0 {
		p.channels = slices.Delete(p.channels, remove, remove+1)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Select(c, &p.newType, Types).Label("Channel type")
		if ui.Button(c, "Add channel").Clicked() {
			ch := &channel{cfg: notify.ChannelConfig{Type: p.newType}}
			if p.newType == "smtp" {
				ch.port = 587
			}
			p.channels = append(p.channels, ch)
		}
	})
}

// fields builds a channel's inputs; n tells apart those of several.
func fields(c *ui.Context, ch *channel, n string) {
	secret := func(label string, v *string) {
		ui.Field(c, label+n, func() { ui.TextInput(c, v).Password() })
	}
	plain := func(label string, v *string) {
		ui.Field(c, label+n, func() { ui.TextInput(c, v) })
	}
	switch ch.cfg.Type {
	case "webhook":
		secret("Webhook URL", &ch.cfg.URL) // its path is often the secret
	case "telegram":
		secret("Bot token", &ch.cfg.Token)
		plain("Chat ID", &ch.cfg.ChatID)
	case "ntfy":
		secret("ntfy URL", &ch.cfg.URL)
		secret("ntfy token", &ch.cfg.Token)
	case "smtp":
		plain("SMTP host", &ch.cfg.Host)
		ui.Field(c, "SMTP port"+n, func() { ui.NumberInput(c, &ch.port, 1, 65535, 1) })
		plain("SMTP username", &ch.cfg.Username)
		secret("SMTP password", &ch.cfg.Password)
		plain("From address", &ch.cfg.From)
		plain("To addresses", &ch.to)
	}
	ui.Field(c, "Private CA (PEM)"+n, func() { ui.TextArea(c, &ch.cfg.CA) }).
		Description("Only for a self-hosted endpoint whose certificate your own CA signed.")
}

func (p *Page) test(ch *channel) {
	cfg := ch.config()
	ch.result, ch.failed = "Sending…", false
	if err := (notify.Config{Channels: []notify.ChannelConfig{cfg}}).Validate(); err != nil {
		ch.result, ch.failed = err.Error(), true
		return
	}
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.TestChannel(context.Background(), cfg)
		post(func() {
			if err != nil {
				ch.result, ch.failed = err.Error(), true
				return
			}
			ch.result = "Test message sent"
		})
	})
}

func (p *Page) mcpView(c *ui.Context) {
	ui.Text(c, "Agents (MCP)").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Card(c).Children(func() {
		ui.Form(c, func() {
			ui.Field(c, "Let my agent use VPSGoGo", func() { ui.Switch(c, &p.mcp) }).
				Description("Your agent sees what its tools return, such as server status and command output, and may send it to its model provider. VPSGoGo removes secrets first. It can also add servers to VPSGoGo, but never changes a server.")
		})
		if !p.mcp {
			return
		}
		exe := p.o.Info.Executable
		if exe == "" {
			kit.Muted(c, "The setup prompt is unavailable: VPSGoGo could not find its own executable.").Wrap()
			return
		}
		if Temporary(exe) {
			kit.Muted(c, "Move VPSGoGo to Applications and open it from there to set up your agent. This copy runs from a temporary place that is gone after a restart.").Wrap()
			return
		}
		prompt := SetupPrompt(exe)
		ui.Divider(c)
		ui.Text(c, "Set up your agent").FontWeight(600)
		kit.Muted(c, "Paste this into Claude Code, Codex, Antigravity, Cursor or any other agent. It reads the setup guide, then adds VPSGoGo and the vpsgogo command, asking you before it changes anything.").Wrap()
		ui.Text(c, prompt).Selectable().Wrap()
		ui.Row(c).Children(func() {
			if ui.Button(c, "Copy prompt").Clicked() {
				c.WriteClipboard(prompt)
			}
		})
	})
}

// SetupPrompt is what the user gives their agent: the guide to follow and
// the one thing it cannot know, where this app's executable is.
func SetupPrompt(exe string) string {
	return "Set up VPSGoGo for me. It is an app on this computer that manages my VPS servers and lets agents like you read them.\n\n" +
		"Follow the steps in " + SetupGuide + "\n\n" +
		"VPSGoGo's executable on this computer is:\n" + shellQuote(exe) + "\n\n" +
		"Ask me before you change any configuration file, and tell me what you set up when you are done."
}

// Temporary reports whether exe runs from where it will not stay: a
// mounted disk image, which is read-only, or the copy macOS runs until the
// app is moved (App Translocation). An app on another drive under
// /Volumes stays.
func Temporary(exe string) bool {
	return strings.Contains(exe, "/AppTranslocation/") ||
		strings.HasPrefix(exe, "/Volumes/") && readOnlyVolume(exe)
}

// readOnlyVolume is isReadOnlyVolume; tests replace it.
var readOnlyVolume = isReadOnlyVolume

// shellQuote quotes a path for the shell, whatever characters it holds.
func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func (p *Page) save() {
	p.msg, p.err = "", ""
	tz := strings.TrimSpace(p.timezone)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			p.err = fmt.Sprintf("Unknown timezone %q", tz)
			return
		}
	}
	s := services.Settings{Timezone: tz, RemindHour: int(p.hour), MCP: p.mcp}
	for _, ch := range p.channels {
		s.Channels = append(s.Channels, ch.config())
	}
	if err := (notify.Config{Channels: s.Channels}).Validate(); err != nil {
		p.err = err.Error()
		return
	}
	p.send(s)
}

// send saves s. Settings stored without reaching every agent (a
// *services.SyncError) count as saved, with a warning whose Retry sync
// sends the same settings again.
func (p *Page) send(s services.Settings) {
	p.busy, p.msg, p.err, p.warn = true, "", "", ""
	gen := p.gen
	p.o.Runner.Go(func(post func(func())) {
		err := p.o.Backend.SaveSettings(context.Background(), s)
		post(func() {
			var unsynced *services.SyncError
			saved := err == nil || errors.As(err, &unsynced)
			if saved {
				p.o.Store.Settings = s
			}
			if gen != p.gen {
				return
			}
			p.busy = false
			switch {
			case !saved:
				p.err = err.Error()
			case unsynced != nil:
				p.warn, p.unsynced = "Saved, but some agents weren't updated: "+unsynced.Err.Error(), s
			default:
				p.msg = "Settings saved"
			}
		})
	})
}
