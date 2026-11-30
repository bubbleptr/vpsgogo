package app

import (
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/egoist/mygo/ui"
)

// Headings, figures and body text all grow with the desktop's text size,
// not the body text alone.
func TestFollowsTheDesktopTextSize(t *testing.T) {
	b := fake.New()
	seeded(b)
	r := &async.Manual{}
	a := New(Options{Backend: b, Runner: r, Now: func() time.Time { return now }})
	tt := ui.NewTester(a.View, 1280, 820)
	r.Flush()
	tt.Frame()
	r.Flush()
	tt.Frame()
	heights := func() map[string]float32 {
		out := map[string]float32{}
		for _, s := range []string{"Spend this month", "5.99 USD", "Servers", "Vultr · 203.0.113.7"} {
			box, ok := tt.Find(s)
			if !ok {
				t.Fatalf("no %q among %q", s, tt.Texts())
			}
			out[s] = box.H
		}
		return out
	}
	before := heights()
	tt.SetPreferences(ui.Preferences{TextScale: 1.5})
	tt.Frame()
	for s, h := range heights() {
		if h < before[s]*1.3 {
			t.Errorf("%q is %.0f high at 1.5x text, %.0f at 1x", s, h, before[s])
		}
	}
}
