package kit

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// pixel is the RGB at (x, y) of the tester's image, in device pixels.
func pixel(img *image.RGBA, x, y int) [3]uint8 {
	o := img.PixOffset(x, y)
	return [3]uint8{img.Pix[o], img.Pix[o+1], img.Pix[o+2]}
}

// glassRig is a glass button over a backdrop: one tester per backdrop
// color, so a pixel of the button tells whether the backdrop shows
// through it.
type glassRig struct {
	tt     *ui.Tester
	clicks int
}

func newGlassRig(backdrop ui.Color) *glassRig {
	g := &glassRig{}
	g.tt = ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(backdrop).Children(func() {
			ui.Box(c).Absolute().Left(40).Top(30).Children(func() {
				if GlassButton(c, "Add server").Clicked() {
					g.clicks++
				}
			})
		})
	}, 320, 120)
	g.tt.SetScale(2)
	return g
}

// edge is a pixel inside the button, left of its label.
func (g *glassRig) edge() [3]uint8 { return pixel(g.tt.Image(), 2*40+10, 2*30+16) }

// With Reduce Transparency the glass button is an opaque surface: what is
// behind it no longer shows, and it still clicks.
func TestGlassButtonIsOpaqueWithReduceTransparency(t *testing.T) {
	red, green := newGlassRig(ui.RGB(230, 30, 30)), newGlassRig(ui.RGB(30, 200, 60))
	if red.edge() == green.edge() {
		t.Fatalf("the backdrop does not show through the glass even without Reduce Transparency: %v", red.edge())
	}
	for _, g := range []*glassRig{red, green} {
		g.tt.SetPreferences(ui.Preferences{ReduceTransparency: true})
		g.tt.Frame()
	}
	if a, b := red.edge(), green.edge(); a != b {
		t.Errorf("the backdrop shows through with Reduce Transparency: %v over red, %v over green", a, b)
	}
	if err := red.tt.Click("Add server"); err != nil || red.clicks != 1 {
		t.Fatalf("click with Reduce Transparency: %v, %d clicks", err, red.clicks)
	}
}

// The button is named by its label, for assistive technology and tests.
func TestGlassButtonIsNamedByItsLabel(t *testing.T) {
	g := newGlassRig(ui.RGB(255, 255, 255))
	if _, ok := g.tt.AccessByRole(ui.RoleButton, "Add server"); !ok {
		t.Fatalf("no button named Add server among %+v", g.tt.AccessAll())
	}
}
