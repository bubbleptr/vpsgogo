// Package agentsetup is what lets the user's own agent use VPSGoGo: the
// MCP switch's disclosure and the setup prompt (docs/SPEC.md §4.5), shared
// by the settings page and the first-run wizard.
package agentsetup

import (
	"strings"

	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/icons"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/kit"
	"github.com/egoist/mygo/ui"
)

// SwitchLabel names the switch that turns the MCP server on.
const SwitchLabel = "Let my agent use VPSGoGo"

// Disclosure is what the user agrees to by turning the MCP server on.
const Disclosure = "Your agent sees what its tools return, such as server status and command output, and may send it to its model provider. VPSGoGo removes secrets first. It can also add servers to VPSGoGo, but never changes a server."

// Guide is what the setup prompt sends the agent to read.
const Guide = "https://raw.githubusercontent.com/bubbleptr/vpsgogo/main/docs/agent-setup.md"

// Prompt is what the user gives their agent: the guide to follow and the
// one thing it cannot know, where this app's executable is.
func Prompt(exe string) string {
	return "Set up VPSGoGo for me. It is an app on this computer that manages my VPS servers and lets agents like you read them.\n\n" +
		"Follow the steps in " + Guide + "\n\n" +
		"VPSGoGo's executable on this computer is:\n" + shellQuote(exe) + "\n\n" +
		"Ask me before you change any configuration file, and tell me what you set up when you are done."
}

// Temporary reports whether exe runs from where it will not stay: a
// mounted disk image, which is read-only, or the copy macOS runs until the
// app is moved (App Translocation). An app on another drive under
// /Volumes stays.
func Temporary(exe string) bool {
	return strings.Contains(exe, "/AppTranslocation/") ||
		strings.HasPrefix(exe, "/Volumes/") && readOnlyVolume(exe)
}

// readOnlyVolume is isReadOnlyVolume; tests replace it.
var readOnlyVolume = isReadOnlyVolume

// shellQuote quotes a path for the shell, whatever characters it holds.
func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// PromptView shows the setup prompt for exe with a Copy button, or why
// there is none.
func PromptView(c *ui.Context, exe string) {
	if exe == "" {
		kit.Muted(c, "The setup prompt is unavailable: VPSGoGo could not find its own executable.").Wrap()
		return
	}
	if Temporary(exe) {
		kit.Muted(c, "Move VPSGoGo to Applications and open it from there to set up your agent. This copy runs from a temporary place that is gone after a restart.").Wrap()
		return
	}
	prompt := Prompt(exe)
	ui.Text(c, "Set up your agent").FontWeight(600)
	kit.Muted(c, "Paste this into Claude Code, Codex, Antigravity, Cursor or any other agent. It reads the setup guide, then adds VPSGoGo and the vpsgogo command, asking you before it changes anything.").Wrap()
	ui.Text(c, prompt).Selectable().Wrap()
	ui.Row(c).Children(func() {
		if kit.IconButton(c, icons.Copy, "Copy prompt").Clicked() {
			c.WriteClipboard(prompt)
		}
	})
}
