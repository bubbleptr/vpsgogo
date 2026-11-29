package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/services/fake"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/egoist/mygo/ui"
)

// TestFollowsTheDesktopAppearance switches one window from light to dark
// and back: the shell takes its appearance from the desktop, and does not
// fix one.
func TestFollowsTheDesktopAppearance(t *testing.T) {
	r := &async.Manual{}
	a := New(Options{Backend: fake.New(), Runner: r, Now: func() time.Time { return now }})
	tt := ui.NewTester(a.View, 640, 400)
	r.Flush()
	tt.Frame()
	light := bytes.Clone(tt.Image().Pix)
	tt.SetDark(true)
	tt.Frame()
	dark := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(light, dark) {
		t.Fatal("the window stays light after the desktop turned dark")
	}
	tt.SetDark(false)
	tt.Frame()
	if !bytes.Equal(light, tt.Image().Pix) {
		t.Fatal("the window does not come back to light")
	}
}
