package icons

import "testing"

// The SVGs are generated from icon data, not drawn by hand: one that mygo
// cannot parse or draws only in part would show as a blank or broken icon.
func TestEveryIconDrawsWhole(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("no icons")
	}
	for name, svg := range all {
		if w, h := svg.Size(); w != 24 || h != 24 {
			t.Errorf("%s is %v×%v, want 24×24", name, w, h)
		}
		if u := svg.Unsupported(); len(u) > 0 {
			t.Errorf("%s uses what mygo does not draw: %v", name, u)
		}
	}
}
