// Package kit holds the few controls the app builds on top of mygo's
// stock widgets, where those are not enough (docs/SPEC.md §9.1).
package kit

import (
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
