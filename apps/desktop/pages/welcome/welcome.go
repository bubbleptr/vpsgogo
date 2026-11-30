// Package welcome is the first-run wizard (docs/SPEC.md §6): the user's
// own agent, an optional notification channel, then the first server. Each
// step can be skipped, and so can the whole wizard. A step's save changes
// only what the step is about.
package welcome

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bubbleptr/vpsgogo/apps/desktop/entities/store"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/agentsetup"
	"github.com/bubbleptr/vpsgogo/apps/desktop/features/channelform"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/egoist/mygo/ui"
)

// Options are what the wizard needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Info    services.AppInfo
	// OnDone is called once the user finished or skipped the wizard;
	// addServer is whether they chose to add a server now.
	OnDone func(addServer bool)
}

type step int

const (
	stepAgent step = iota
	stepNotify
	stepServer
	steps
)

// Page is the wizard's state.
type Page struct {
	o       Options
	step    step
	newType string
	channel *channelform.Channel
	mcp     bool
	busy    bool // a save is in flight
	err     string
}

// New returns the wizard; Open starts it from the store.
func New(o Options) *Page { return &Page{o: o} }

// Open starts the wizard at its first step, from the stored settings.
func (p *Page) Open() {
	*p = Page{o: p.o, newType: channelform.Types[0], mcp: p.o.Store.Settings.MCP}
	p.channel = channelform.Edit(notify.ChannelConfig{Type: p.newType})
}

// View builds the wizard, which fills the window.
func (p *Page) View(c *ui.Context) {
	ui.Scroll(c).Fill().Children(func() {
		// A column in the middle of the window, which the wizard fills.
		ui.Column(c).Padding(32).Gap(16).MaxWidth(680).AlignSelf(ui.Center).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Welcome to VPSGoGo").FontSize(kit.Rem(c, 24)).FontWeight(700).Grow(1)
				if ui.Button(c, "Skip setup").Disabled(p.busy).Clicked() {
					p.finish(false)
				}
			})
			kit.Muted(c, fmt.Sprintf("Step %d of %d", p.step+1, steps))
			switch p.step {
			case stepAgent:
				p.agentView(c)
			case stepNotify:
				p.notifyView(c)
			case stepServer:
				p.serverView(c)
			}
			if p.err != "" {
				ui.Text(c, p.err).TextColor(theme.Text(c, theme.Bad)).Wrap()
			}
		})
	})
}

func (p *Page) heading(c *ui.Context, title, about string) {
	ui.Text(c, title).FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Muted(c, about).Wrap()
}

func (p *Page) notifyView(c *ui.Context) {
	p.heading(c, "Notifications (optional)", "Where VPSGoGo tells you a server is down or a renewal is due. You can set this up later in Settings. Make a bot or webhook just for VPSGoGo: a copy of its token is kept on each server.")
	if have := p.o.Store.Settings.Channels; len(have) > 0 {
		names := make([]string, len(have))
		for i, ch := range have {
			names[i] = channelform.Titles[ch.Type]
		}
		ui.Text(c, "Notifications go to "+strings.Join(names, ", ")+". Change them in Settings.").Wrap()
		p.buttons(c, "Continue", p.next, "")
		return
	}
	kit.Card(c).Children(func() {
		ui.Form(c, func() {
			was := p.newType
			ui.Field(c, "Channel type", func() { channelform.TypeSelect(c, &p.newType) })
			if p.newType != was {
				p.channel = channelform.Edit(notify.ChannelConfig{Type: p.newType})
			}
			p.channel.Fields(c, "")
		})
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "Send test message").Clicked() {
				p.channel.Test(p.o.Backend, p.o.Runner)
			}
			p.channel.Result(c)
		})
	})
	p.buttons(c, "Continue", p.saveChannel, "Skip this step")
}

func (p *Page) saveChannel() {
	cfg := p.channel.Config()
	if err := (notify.Config{Channels: []notify.ChannelConfig{cfg}}).Validate(); err != nil {
		p.err = err.Error()
		return
	}
	s := p.o.Store.Settings
	s.Channels = append(slices.Clone(s.Channels), cfg)
	p.save(s, p.next)
}

func (p *Page) agentView(c *ui.Context) {
	p.heading(c, "Your agent", "Let Claude Code, Codex or another agent you use read your servers and add the ones you already have.")
	kit.Card(c).Children(func() {
		ui.Form(c, func() {
			was := p.mcp
			ui.Field(c, agentsetup.SwitchLabel, func() { ui.Switch(c, &p.mcp).Disabled(p.busy) }).
				Description(agentsetup.Disclosure)
			if p.mcp != was {
				s := p.o.Store.Settings
				s.MCP = p.mcp
				p.save(s, func() {})
			}
		})
		if !p.o.Store.Settings.MCP {
			return
		}
		ui.Divider(c)
		agentsetup.PromptView(c, p.o.Info.Executable)
		kit.Muted(c, "Have servers already? Ask your agent to add them. It finds them in your notes or SSH config and asks you before adding each one.").Wrap()
	})
	skip := "Skip this step"
	if p.o.Store.Settings.MCP {
		skip = ""
	}
	p.buttons(c, "Continue", p.next, skip)
}

func (p *Page) serverView(c *ui.Context) {
	if n := len(p.o.Store.Servers); n > 0 {
		noun := "servers"
		if n == 1 {
			noun = "server"
		}
		p.heading(c, "Your servers", fmt.Sprintf("Your agent added %d %s.", n, noun))
		kit.Muted(c, "To install monitoring, open a server from the dashboard.").Wrap()
		p.buttons(c, "Finish", func() { p.finish(false) }, "")
		return
	}
	p.heading(c, "Your first server", "VPSGoGo logs in as root once, hardens the server and installs monitoring. You confirm its host key first.")
	p.buttons(c, "Add a server", func() { p.finish(true) }, "Later")
}

// buttons shows the step's main button and, when skip is not empty, a
// button that moves on without saving.
func (p *Page) buttons(c *ui.Context, main string, onMain func(), skip string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if kit.GlassButton(c, main).Disabled(p.busy).Clicked() {
			p.err = ""
			onMain()
		}
		if skip != "" && ui.Button(c, skip).Disabled(p.busy).Clicked() {
			p.err = ""
			if p.step == stepServer {
				p.finish(false)
			} else {
				p.next()
			}
		}
	})
}

func (p *Page) next() { p.step++ }

// save stores s, then calls then. Settings stored without reaching every
// agent count as saved, as on the settings page. A save that failed may
// have stored part of s (MCP starts before the keychain is written), so
// the wizard then shows what the backend reads back.
func (p *Page) save(s services.Settings, then func()) {
	p.busy, p.err = true, ""
	b := p.o.Backend
	p.o.Runner.Go(func(post func(func())) {
		ctx := context.Background()
		err := b.SaveSettings(ctx, s)
		var unsynced *services.SyncError
		if err == nil || errors.As(err, &unsynced) {
			post(func() {
				p.busy = false
				p.o.Store.Settings = s
				then()
			})
			return
		}
		stored, readErr := b.Settings(ctx)
		post(func() {
			p.busy, p.err = false, err.Error()
			if readErr == nil {
				p.o.Store.Settings = stored
			}
			p.mcp = p.o.Store.Settings.MCP
		})
	})
}

// finish records that the wizard is done and leaves it at once: if that
// cannot be stored, the wizard shows again on the next launch.
func (p *Page) finish(addServer bool) {
	b := p.o.Backend
	p.o.Runner.Go(func(func(func())) { b.FinishOnboarding(context.Background()) })
	p.o.OnDone(addServer)
}
