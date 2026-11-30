// Package channelform edits one notification channel and sends it a test
// message, shared by the settings page and the first-run wizard. Secrets
// go in password inputs and are never shown as text.
package channelform

import (
	"context"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"strings"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/notify"
	"github.com/egoist/mygo/ui"
)

// Types are the channel types, as notify names them.
var Types = []string{"webhook", "telegram", "ntfy", "smtp"}

// Titles are the types' names for the user.
var Titles = map[string]string{"webhook": "Webhook", "telegram": "Telegram", "ntfy": "ntfy", "smtp": "Email (SMTP)"}

// TypeSelect is a drop-down choosing *typ among Types, by their Titles.
func TypeSelect(c *ui.Context, typ *string) ui.Element {
	labels := make([]string, len(Types))
	for i, t := range Types {
		labels[i] = Titles[t]
	}
	return kit.Select(c, typ, Types, labels)
}

// Channel is one channel being edited.
type Channel struct {
	cfg  notify.ChannelConfig
	port float64 // smtp
	to   string  // smtp: comma-separated
	// advanced shows the private CA, which few endpoints need.
	advanced bool
	result   string
	failed   bool
}

// Edit starts editing cfg.
func Edit(cfg notify.ChannelConfig) *Channel {
	ch := &Channel{cfg: cfg, port: float64(cfg.Port), to: strings.Join(cfg.To, ", "), advanced: cfg.CA != ""}
	if cfg.Type == "smtp" && cfg.Port == 0 {
		ch.port = 587
	}
	return ch
}

// Type is the channel's type.
func (ch *Channel) Type() string { return ch.cfg.Type }

// Config is the channel as entered.
func (ch *Channel) Config() notify.ChannelConfig {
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

// Fields builds the channel's inputs; n tells apart those of several.
func (ch *Channel) Fields(c *ui.Context, n string) {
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
	if !ch.advanced {
		ui.Field(c, "", func() {
			if ui.Button(c, "Advanced").Label("Advanced" + n).AlignSelf(ui.Start).Clicked() {
				ch.advanced = true
			}
		})
		return
	}
	ui.Field(c, "Private CA (PEM)"+n, func() { ui.TextArea(c, &ch.cfg.CA) }).
		Description("Only for a self-hosted endpoint whose certificate your own CA signed.")
}

// Test checks the channel and sends it a test message; Result shows how
// that went.
func (ch *Channel) Test(b services.Backend, r async.Runner) {
	cfg := ch.Config()
	ch.result, ch.failed = "Sending…", false
	if err := (notify.Config{Channels: []notify.ChannelConfig{cfg}}).Validate(); err != nil {
		ch.result, ch.failed = err.Error(), true
		return
	}
	r.Go(func(post func(func())) {
		err := b.TestChannel(context.Background(), cfg)
		post(func() {
			if err != nil {
				ch.result, ch.failed = err.Error(), true
				return
			}
			ch.result = "Test message sent"
		})
	})
}

// Result shows the last test's outcome, if any.
func (ch *Channel) Result(c *ui.Context) {
	if ch.result == "" {
		return
	}
	s := theme.Good
	if ch.failed {
		s = theme.Bad
	}
	ui.Text(c, ch.result).TextColor(theme.Text(c, s)).Wrap()
}
