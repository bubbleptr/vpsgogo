package theme

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Every status color the views use reads at WCAG AA (4.5:1) wherever it
// lands: as text on the system theme's Background and Surface, and as a
// label's text on its own fill, in both appearances, with and without
// Increase Contrast.
func TestStatusColorsReadOnTheSystemTheme(t *testing.T) {
	statuses := map[Status]string{Good: "good", Warn: "warn", Bad: "bad", Idle: "idle"}
	for _, dark := range []bool{false, true} {
		for _, prefs := range []ui.Preferences{{}, {HighContrast: true}} {
			base := ui.LightTheme()
			if dark {
				base = ui.DarkTheme()
			}
			sys := base.WithPreferences(prefs)
			for s, name := range statuses {
				sw := swatchOf(s, dark)
				for _, on := range []struct {
					name string
					bg   ui.Color
				}{{"Background", sys.Background}, {"Surface", sys.Surface}} {
					if r := Contrast(sw.Text, on.bg); r < 4.5 {
						t.Errorf("dark=%v hc=%v %s text on %s: %.2f:1", dark, prefs.HighContrast, name, on.name, r)
					}
				}
				if r := Contrast(sw.OnFill, sw.Fill); r < 4.5 {
					t.Errorf("dark=%v %s label: %.2f:1", dark, name, r)
				}
			}
		}
	}
}

// Statuses stay apart: each appearance's four colors are distinct.
func TestStatusColorsDiffer(t *testing.T) {
	for _, dark := range []bool{false, true} {
		seen := map[ui.Color]Status{}
		for _, s := range []Status{Good, Warn, Bad, Idle} {
			c := swatchOf(s, dark).Text
			if o, ok := seen[c]; ok {
				t.Errorf("dark=%v: statuses %d and %d share %v", dark, o, s, c)
			}
			seen[c] = s
		}
	}
}

// The window opens in the system theme's background, light and dark.
func TestWindowBackgroundIsTheSystemBackground(t *testing.T) {
	hex := func(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	want := fmt.Sprintf("light-dark(%s, %s)", hex(ui.LightTheme().Background), hex(ui.DarkTheme().Background))
	if WindowBackground != want {
		t.Errorf("WindowBackground = %q, want %q", WindowBackground, want)
	}
}
