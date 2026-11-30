package theme

import "github.com/egoist/mygo/ui"

// Status is one of the four fixed meanings of docs/SPEC.md §9.2. Its
// color carries only that meaning; everything else takes the system
// theme's colors.
type Status int

const (
	Good Status = iota // green: online, success
	Warn               // amber: renews within 7 days, warnings
	Bad                // red: an alert firing, expired, danger
	Idle               // grey: offline, no data yet
)

// swatch is a status in one appearance: Text for words on the window's
// background or a surface, and a label's Fill with OnFill words on it.
type swatch struct {
	Text, Fill, OnFill ui.Color
}

// hues are the statuses' OKLCH hue and chroma; lightness comes from the
// appearance, calibrated so text clears 4.5:1 on the system theme's
// Background and Surface (status_test.go).
var hues = [...]struct{ c, h float64 }{
	Good: {0.15, 150},
	Warn: {0.13, 70},
	Bad:  {0.19, 27},
	Idle: {0, 0},
}

var swatches [2][4]swatch // [dark][status]

func init() {
	for s, hc := range hues {
		at := func(l, c float64) ui.Color { return OKLCH{L: l, C: c, H: hc.h}.Color() }
		swatches[0][s] = swatch{Text: at(0.5, hc.c), Fill: at(0.95, hc.c*0.25), OnFill: at(0.44, hc.c)}
		swatches[1][s] = swatch{Text: at(0.78, hc.c*0.8), Fill: at(0.32, hc.c*0.35), OnFill: at(0.86, hc.c*0.6)}
	}
}

func swatchOf(s Status, dark bool) swatch {
	if dark {
		return swatches[1][s]
	}
	return swatches[0][s]
}

// Text is the status's color for words in the window's appearance.
func Text(c *ui.Context, s Status) ui.Color {
	return swatchOf(s, c.Theme().Dark).Text
}

// Label is a status label: the words on the status's fill. The words say
// the status; the color only backs them up. Words too long for the width,
// as an alert naming a deep mount, wrap within it.
func Label(c *ui.Context, s Status, text string) ui.Element {
	sw := swatchOf(s, c.Theme().Dark)
	return ui.Row(c).AlignSelf(ui.Start).Padding(2, 8).Radius(10).Background(sw.Fill).Shrink(1).MinWidth(0).Children(func() {
		ui.Text(c, text).FontWeight(600).TextColor(sw.OnFill).Shrink(1).Wrap()
	})
}

// Fill is the status's fill and the color for words on it, as on a label
// or a marked day.
func Fill(c *ui.Context, s Status) (fill, text ui.Color) {
	sw := swatchOf(s, c.Theme().Dark)
	return sw.Fill, sw.OnFill
}
