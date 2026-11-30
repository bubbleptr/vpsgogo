// Package kit holds the few controls the app builds on top of mygo's
// stock widgets, where those are not enough (docs/SPEC.md §9.1).
package kit

import (
	"slices"

	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/icons"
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

// Select is a drop-down choosing *value among values, which shows each
// by its label: words for people where the values are a program's.
func Select(c *ui.Context, value *string, values, labels []string) ui.Element {
	label := ""
	if i := slices.Index(values, *value); i >= 0 {
		label = labels[i]
	}
	e := ui.Select(c, &label, labels)
	if i := slices.Index(labels, label); i >= 0 {
		*value = values[i]
	}
	return e
}

// Card is a column on the system surface with a hairline border, for a
// group of related figures.
func Card(c *ui.Context) ui.Element {
	t := c.Theme()
	return ui.Column(c).Padding(16).Gap(8).Radius(12).Background(t.Surface).Border(1, t.Border)
}

// CardButton is a Card that is one button, named label for assistive
// technology and tests: a click anywhere on it opens what it shows. It
// lights up under the pointer as a stock button does.
func CardButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c).Label(label).Column().AlignItems(ui.Stretch).Justify(ui.Start).
		Padding(16).Gap(8).Radius(12).Border(1, t.Border)
	switch {
	case b.Pressed():
		b.Background(t.SurfacePressed)
	case b.Hovered():
		b.Background(t.SurfaceHover)
	default:
		b.Background(t.Surface)
	}
	return b
}

// Stat is a Card of one figure: what it counts, the figure, and what
// makes it up, if anything. It returns the figure, for a status color.
func Stat(c *ui.Context, caption, value, detail string) (figure ui.Element) {
	Card(c).Gap(4).Children(func() {
		Muted(c, caption).FontSize(Rem(c, 12)).FontWeight(600)
		figure = ui.Text(c, value).FontSize(Rem(c, 20)).FontWeight(700)
		if detail != "" {
			Muted(c, detail).Wrap()
		}
	})
	return figure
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

// Status is a line saying how something went, in the status's color
// (docs/SPEC.md §9.2) after its icon, so the color is not all that tells
// a success from a failure. Long words wrap beside the icon.
func Status(c *ui.Context, s theme.Status, text string) ui.Element {
	icon := icons.Alert
	if s == theme.Good {
		icon = icons.Check
	}
	return ui.Row(c).Gap(6).Shrink(1).MinWidth(0).TextColor(theme.Text(c, s)).Children(func() {
		// The icon sits on the first line of words that wrap.
		ui.Icon(c, icon).Shrink(0).AlignSelf(ui.Start).Margin(Rem(c, 2), 0, 0, 0)
		ui.Text(c, text).Shrink(1).Wrap()
	})
}

// IconButton is a stock button showing icon before its label, which names
// it as on a stock button.
func IconButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	return ui.Button(c, "").Label(label).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon)
			ui.Text(c, label).NoWrap()
		})
	})
}
