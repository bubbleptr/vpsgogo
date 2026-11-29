package settings

import (
	"os/exec"
	"strings"
	"testing"
)

// The copied command must give the shell the executable's path unchanged,
// whatever the folder the app sits in is called.
func TestShellCommandQuotesThePath(t *testing.T) {
	for _, exe := range []string{
		"/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo",
		"/Applications/VPS GoGo.app/Contents/MacOS/VPSGoGo",
		"/Applications/VPSGoGo(beta).app/Contents/MacOS/VPSGoGo",
		"/Users/a/it's $HOME; `x`/VPSGoGo",
	} {
		cmd := shellCommand(exe + " mcp")
		out, err := exec.Command("sh", "-c", "printf '%s\\n' "+cmd).Output()
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); len(got) != 2 || got[0] != exe || got[1] != "mcp" {
			t.Errorf("%s: the shell sees %q", cmd, got)
		}
	}
}
