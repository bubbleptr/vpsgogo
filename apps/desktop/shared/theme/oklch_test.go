package theme

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestOKLCHAnchors(t *testing.T) {
	// White and black are the ends of L with no chroma.
	if o := ToOKLCH(ui.RGB(255, 255, 255)); !near(o.L, 1, 1e-3) || o.C > 1e-3 {
		t.Errorf("white = %+v", o)
	}
	if o := ToOKLCH(ui.RGB(0, 0, 0)); !near(o.L, 0, 1e-3) || o.C > 1e-3 {
		t.Errorf("black = %+v", o)
	}
	// Grays have no chroma.
	for _, v := range []uint8{40, 128, 200} {
		if o := ToOKLCH(ui.RGB(v, v, v)); o.C > 1e-3 {
			t.Errorf("gray %d has chroma %v", v, o.C)
		}
	}
	// CSS Color 4: sRGB red is oklch(62.796% 0.25768 29.2339).
	if o := ToOKLCH(ui.RGB(255, 0, 0)); !near(o.L, .62796, 1e-3) || !near(o.C, .25768, 1e-3) || !near(o.H, 29.2339, .1) {
		t.Errorf("red = %+v", o)
	}
	if c := (OKLCH{.62796, .25768, 29.2339}).Color(); c.R != 255 || c.G > 1 || c.B > 1 {
		t.Errorf("oklch red = %v", c)
	}
}

func TestOKLCHRoundTripsAndAgreesWithMygo(t *testing.T) {
	for _, hex := range []string{"#F7F5F0", "#161616", "#E8664A", "#F2B63D", "#1FA7B8", "#2FA36B", "#1E2440", "#4A9BF0"} {
		c := ui.Hex(hex)
		o := ToOKLCH(c)
		back := o.Color()
		if absDiff(back.R, c.R) > 1 || absDiff(back.G, c.G) > 1 || absDiff(back.B, c.B) > 1 {
			t.Errorf("%s → %+v → %v", hex, o, back)
		}
		m := ui.Oklch(float32(o.L), float32(o.C), float32(o.H))
		if absDiff(m.R, c.R) > 1 || absDiff(m.G, c.G) > 1 || absDiff(m.B, c.B) > 1 {
			t.Errorf("%s: mygo's Oklch gives %v", hex, m)
		}
	}
}

func TestOutOfGamutIsReported(t *testing.T) {
	if (OKLCH{.7, .4, 140}).InGamut() {
		t.Error("a chroma of 0.4 green is not in sRGB")
	}
	if !(OKLCH{.5, .05, 250}).InGamut() {
		t.Error("a muted blue is in sRGB")
	}
}

func TestContrast(t *testing.T) {
	if r := Contrast(ui.RGB(0, 0, 0), ui.RGB(255, 255, 255)); !near(r, 21, .01) {
		t.Errorf("black on white %v", r)
	}
	// #767676 is the lightest gray that passes 4.5:1 on white.
	if r := Contrast(ui.Hex("#767676"), ui.RGB(255, 255, 255)); !near(r, 4.54, .01) {
		t.Errorf("#767676 on white %v", r)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
