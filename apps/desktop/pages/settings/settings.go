// Package settings is the settings page: the user's timezone and reminder
// hour, notification channels with a test message each, and the switch for
// the MCP server with a prompt that has the user's agent set itself up
// (docs/SPEC.md §4.3, §4.4, §4.5).
package settings

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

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

// Options are what the page needs.
type Options struct {
	Backend services.Backend
	Runner  async.Runner
	Store   *store.Store
	Info    services.AppInfo
}

// Page is the settings page's state: a draft of the settings until Save.
type Page struct {
	o        Options
	timezone string
	hour     string // the hour of the day reminders go, "0" to "23"
	channels []*channelform.Channel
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
func New(o Options) *Page { return &Page{o: o, newType: channelform.Types[0]} }

// Open starts a draft of the stored settings.
// While a save is in flight it keeps the draft being saved, which the
// store does not hold yet.
func (p *Page) Open() {
	if p.busy {
		return
	}
	s := p.o.Store.Settings
	*p = Page{o: p.o, gen: p.gen + 1, newType: channelform.Types[0], timezone: s.Timezone, hour: strconv.Itoa(s.RemindHour), mcp: s.MCP}
	for _, cfg := range s.Channels {
		p.channels = append(p.channels, channelform.Edit(cfg))
	}
}

// saveFeedback is what Save answered: a sync warning, whose retry is
// beside Save, or an error.
func (p *Page) saveFeedback(c *ui.Context) {
	ui.Column(c).Gap(8).Padding(0, 24, 8, 24).MaxWidth(760).Children(func() {
		if p.warn != "" {
			ui.Text(c, p.warn).TextColor(theme.Text(c, theme.Warn)).Wrap()
		}
		if p.err != "" {
			ui.Text(c, p.err).TextColor(theme.Text(c, theme.Bad)).Wrap()
		}
	})
}

// View builds the page.
func (p *Page) View(c *ui.Context) {
	// The page is a draft until Save, so Save stays above the scroll, in
	// view however long the page.
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Wrap().Gap(12).Padding(24, 24, 8, 24).MaxWidth(760).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, "Settings").FontSize(kit.Rem(c, 24)).FontWeight(700).Grow(1)
			if p.msg != "" {
				ui.Text(c, p.msg).TextColor(theme.Text(c, theme.Good))
			}
			if p.warn != "" && ui.Button(c, "Retry sync").Disabled(p.busy).Clicked() {
				p.send(p.unsynced)
			}
			if kit.GlassButton(c, "Save").Disabled(p.busy).Clicked() {
				p.save()
			}
		})
		// What Save answered, in view beside it. A sync can fail on every
		// server, so it is kept short and scrolls, leaving the form room.
		if p.warn != "" || p.err != "" {
			ui.Scroll(c).MaxHeight(kit.Rem(c, 96)).Shrink(0).Children(func() {
				p.saveFeedback(c)
			})
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(8, 24, 24, 24).Gap(16).MaxWidth(760).Children(func() {
				kit.Card(c).Children(func() {
					ui.Form(c, func() {
						ui.Field(c, "Timezone", func() { ui.Autocomplete(c, &p.timezone, zones()).Placeholder("System") }).
							Description("Such as Asia/Shanghai. Renewal dates and reminders follow it.")
						ui.Field(c, "Remind at", func() { kit.Select(c, &p.hour, hourValues, hourLabels).AlignSelf(ui.Start) })
					})
				})
				p.channelsView(c)
				p.mcpView(c)
				ui.Divider(c)
				kit.Muted(c, fmt.Sprintf("VPSGoGo v%s · %s/%s", p.o.Info.Version, p.o.Info.OS, p.o.Info.Arch)).FontSize(kit.Rem(c, 12))
			})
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
			ui.Text(c, channelform.Titles[ch.Type()]+n).FontWeight(700)
			ui.Form(c, func() { ch.Fields(c, n) })
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Button(c, "Send test message"+n).Clicked() {
					ch.Test(p.o.Backend, p.o.Runner)
				}
				if ui.Button(c, "Remove channel"+n).Clicked() {
					remove = i
				}
				ch.Result(c)
			})
		})
	}
	if remove >= 0 {
		p.channels = slices.Delete(p.channels, remove, remove+1)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		channelform.TypeSelect(c, &p.newType).Label("Channel type")
		if ui.Button(c, "Add channel").Clicked() {
			p.channels = append(p.channels, channelform.Edit(notify.ChannelConfig{Type: p.newType}))
		}
	})
}

func (p *Page) mcpView(c *ui.Context) {
	ui.Text(c, "Agents (MCP)").FontSize(kit.Rem(c, 17)).FontWeight(700)
	kit.Card(c).Children(func() {
		ui.Form(c, func() {
			ui.Field(c, agentsetup.SwitchLabel, func() { ui.Switch(c, &p.mcp) }).
				Description(agentsetup.Disclosure)
		})
		if p.mcp {
			ui.Divider(c)
			agentsetup.PromptView(c, p.o.Info.Executable)
		}
	})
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
	s := services.Settings{Timezone: tz, RemindHour: hourOf(p.hour), MCP: p.mcp}
	for _, ch := range p.channels {
		s.Channels = append(s.Channels, ch.Config())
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

// hourValues and hourLabels are the hours reminders may go at: "9" shows
// as "09:00".
var hourValues, hourLabels = func() (v, l []string) {
	for h := range 24 {
		v = append(v, strconv.Itoa(h))
		l = append(l, fmt.Sprintf("%02d:00", h))
	}
	return v, l
}()

func hourOf(s string) int {
	h, _ := strconv.Atoi(s)
	return h
}

// zones are the timezone names the system lists, for suggestions as the
// user types one; none where it lists none, and the field still takes
// any name.
var zones = sync.OnceValue(func() []string {
	var out []string
	for _, path := range []string{"/usr/share/zoneinfo/zone1970.tab", "/usr/share/zoneinfo/zone.tab"} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' {
				continue
			}
			if cols := strings.Split(line, "\t"); len(cols) >= 3 {
				out = append(out, cols[2])
			}
		}
		f.Close()
		if len(out) > 0 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return append(out, "UTC")
})
