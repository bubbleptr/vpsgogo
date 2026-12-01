// Package installmonitoring holds what the server page and the batch
// install page say when installing monitoring on an imported server can't
// go on: no key in the ssh-agent, or a server that refused the install.
package installmonitoring

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/icons"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/egoist/mygo/ui"
)

// Waiting reports whether srv is an imported server without monitoring,
// which the user installs in the app.
func Waiting(srv fleet.Server) bool { return srv.Imported && srv.User != fleet.OpsUser }

// AgentHelp says how to give the ssh-agent a key to log in with, after
// CheckSSHAgent failed with err. as says whom VPSGoGo logs in as, and
// target which servers the key is for. It reports the clicks on its
// buttons.
func AgentHelp(c *ui.Context, err error, as, target string) (check, cancel bool) {
	t := c.Theme()
	if errors.Is(err, sshx.ErrAgentEmpty) {
		ui.Text(c, "Your ssh-agent holds no keys").FontWeight(600)
		kit.Muted(c, fmt.Sprintf("VPSGoGo logs in as %s with a key in your ssh-agent and never reads your key files. In Terminal, load the key you use for %s, then check again:", as, target)).Wrap()
	} else {
		ui.Text(c, "VPSGoGo can't reach your ssh-agent").FontWeight(600)
		kit.Muted(c, err.Error()).Wrap()
		kit.Muted(c, fmt.Sprintf("VPSGoGo logs in as %s with a key in your ssh-agent. Start one, load the key you use for %s, and open VPSGoGo again:", as, target)).Wrap()
	}
	const cmd = "ssh-add ~/.ssh/<your key>"
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, cmd).Font("monospace").Padding(8, 12).Radius(8).Background(t.Surface).Selectable()
		if kit.IconButton(c, icons.Copy, "Copy").Clicked() {
			c.WriteClipboard(cmd)
		}
	})
	if runtime.GOOS == "darwin" {
		kit.Muted(c, "With --apple-use-keychain, macOS keeps its passphrase. After a restart, ssh-add --apple-load-keychain loads the key again.").FontSize(kit.Rem(c, 12)).Wrap()
	}
	ui.Row(c).Gap(8).Children(func() {
		cancel = ui.Button(c, "Cancel").Clicked()
		check = ui.PrimaryButton(c, "Check again").Clicked()
	})
	return check, cancel
}

// Fix says what to change after srv refused the install with err, or ""
// when the error says it best.
func Fix(err error, srv fleet.Server) string {
	switch {
	case errors.Is(err, sshx.ErrAgentEmpty):
		return "Your ssh-agent holds no keys anymore. Load the key you use for this server with ssh-add, then retry."
	case errors.Is(err, provisioning.ErrLoginRefused):
		return fmt.Sprintf("None of the keys in your ssh-agent logs in as %s@%s. Load the key you use for this server with ssh-add, then retry.", srv.User, srv.Host)
	case errors.Is(err, provisioning.ErrNoSudo):
		return fmt.Sprintf("%s needs password-less sudo to install monitoring: VPSGoGo runs its steps with sudo -n. Allow it on the server, then retry.", srv.User)
	}
	return ""
}

// Failure says why an install on srv failed: what to fix, where Fix knows,
// with the error it read that from under Details, which *details opens;
// else the error itself.
func Failure(c *ui.Context, err error, srv fleet.Server, details *bool) {
	fix := Fix(err, srv)
	if fix == "" {
		kit.Status(c, theme.Bad, err.Error())
		return
	}
	kit.Status(c, theme.Bad, fix)
	ui.AccordionItem(c, "Details", details, func() {
		kit.Muted(c, err.Error()).FontSize(kit.Rem(c, 12)).Wrap().Selectable()
	})
}
