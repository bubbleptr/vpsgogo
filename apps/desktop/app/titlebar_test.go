package app

import (
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/egoist/mygo/ui"
)

// macBar is the room the inset traffic lights take over the view.
var macBar = ui.TitleBar{Height: 52, Left: 80, Bottom: 52}

func titleBarTester(t *testing.T, firstRun bool, bar ui.TitleBar) *ui.Tester {
	t.Helper()
	b := fake.New()
	b.NotOnboarded = firstRun
	r := &async.Manual{}
	a := New(Options{Backend: b, Runner: r, Now: func() time.Time { return now }})
	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetTitleBar(bar)
	r.Flush()
	tt.Frame()
	return tt
}

func top(t *testing.T, tt *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("%q is not on screen", label)
	}
	return r.Y
}

// The window has no title bar: the sidebar, the page and the first-run
// wizard keep clear of the window controls drawn over them.
func TestKeepsClearOfTheWindowControls(t *testing.T) {
	tt := titleBarTester(t, false, macBar)
	for _, label := range []string{"Dashboard", "Add server"} {
		if y := top(t, tt, label); y < macBar.Bottom {
			t.Errorf("%q starts at %v, under the window controls (to %v)", label, y, macBar.Bottom)
		}
	}
	wiz := titleBarTester(t, true, macBar)
	if y := top(t, wiz, "Welcome to VPSGoGo"); y < macBar.Bottom {
		t.Errorf("the wizard's heading starts at %v, under the window controls", y)
	}
}

// In full screen the controls hide and the bar is zero: no empty band is
// left where they were.
func TestFullScreenLeavesNoBand(t *testing.T) {
	tt := titleBarTester(t, false, ui.TitleBar{})
	if y := top(t, tt, "Dashboard"); y >= macBar.Bottom {
		t.Errorf("the sidebar starts at %v with no window controls", y)
	}
}
