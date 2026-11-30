// Package kit holds the few controls the app builds on top of mygo's
// stock widgets, where those are not enough (docs/SPEC.md §9.1).
package kit

import (
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// GlassButton is a primary action in Liquid Glass: a capsule of glass
// tinted with the desktop's accent, its label in AccentText. With Reduce
// Transparency the glass draws an opaque surface instead. The label names
// it, so Disabled, Clicked and tests work as on a stock button.
func GlassButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return ui.ButtonBase(c).Label(label).Padding(7, 18).Radius(999).
		Material(glass.Glass{Tint: t.Accent, Interactive: true}).
		Children(func() {
			ui.Text(c, label).FontWeight(600).TextColor(t.AccentText).NoWrap()
		})
}

// DangerButton is a stock button for an action that deletes or removes:
// its label in the danger status color (docs/SPEC.md §9.2), so it does not
// read as one more of the buttons beside it. The label names it, as on a
// stock button.
func DangerButton(c *ui.Context, label string) ui.Element {
	return ui.Button(c, "").Label(label).Children(func() {
		ui.Text(c, label).TextColor(theme.Text(c, theme.Bad)).NoWrap()
	})
}

// Card is a column on the system surface with a hairline border, for a
// group of related figures.
func Card(c *ui.Context) ui.Element {
	t := c.Theme()
	return ui.Column(c).Padding(16).Gap(8).Radius(12).Background(t.Surface).Border(1, t.Border)
}

// Muted is secondary text in the system's muted color.
func Muted(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).TextColor(c.Theme().TextMuted)
}

// Rem is a text size of pt points at macOS's default body size (13), as
// it scales with the desktop's text size setting.
func Rem(c *ui.Context, pt float32) float32 {
	return c.Theme().Rem(pt / 13)
}
