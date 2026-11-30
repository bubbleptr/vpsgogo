package agentsetup

import (
	"strings"
	"testing"
)

const executable = "/Applications/VPS GoGo.app/Contents/MacOS/vpsgogo"

// The prompt is all the agent gets: the guide to read and this computer's
// executable, quoted so that a path with spaces survives being pasted.
func TestPromptNamesTheGuideAndTheExecutable(t *testing.T) {
	p := Prompt(executable)
	for _, want := range []string{Guide, "'" + executable + "'"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, p)
		}
	}
}

func TestTemporary(t *testing.T) {
	for _, c := range []struct {
		exe      string
		readOnly bool
		want     bool
	}{
		{executable, false, false},
		{"/Volumes/VPSGoGo/VPSGoGo.app/Contents/MacOS/VPSGoGo", true, true},             // a mounted disk image
		{"/Volumes/Work/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo", false, false}, // another drive
		{"/private/var/folders/x1/abc/T/AppTranslocation/0A1B/d/VPSGoGo.app/Contents/MacOS/VPSGoGo", false, true},
	} {
		readOnlyVolume = func(string) bool { return c.readOnly }
		if Temporary(c.exe) != c.want {
			t.Errorf("Temporary(%q) on a read-only volume %v = %v", c.exe, c.readOnly, !c.want)
		}
	}
	readOnlyVolume = isReadOnlyVolume
}
