package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/bubbleptr/vpsgogo/apps/desktop/app"
	"github.com/bubbleptr/vpsgogo/apps/desktop/cli"
	agentbin "github.com/bubbleptr/vpsgogo/apps/desktop/embed"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services"
	"github.com/bubbleptr/vpsgogo/apps/desktop/services/mcpserver"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/async"
	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	updaterui "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
)

// version is mygo.json's, which mygo build links in; "dev" in go run.
func version() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return "dev"
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpBridge())
	}
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		os.Exit(runCLI(os.Args[1:]))
	}
	// Only the window checks for updates: never `mcp` or a CLI command.
	mygo.Use(updaterui.Plugin)
	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(menu())
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatal(err)
		}
		sock, err := mcpserver.SocketPath()
		if err != nil {
			log.Fatal(err)
		}
		backend, err := services.OpenLive(context.Background(), services.LiveOptions{
			DataDir:     dir,
			Vault:       services.Keychain{},
			AgentBinary: agentbin.Binary,
			MCPSocket:   sock,
			Version:     version(),
		})
		if err != nil {
			log.Fatal(err)
		}
		// Results of background work wait for the window, then apply on its
		// thread.
		runner := &async.Live{}
		shell := app.New(app.Options{
			Backend: backend,
			Runner:  runner,
			Info:    services.System{Version: version()}.Info(),
		})
		backend.OnChange(shell.Refresh) // a server the user's agent registered
		if err := backend.StartMCP(); err != nil {
			log.Printf("MCP server: %v", err)
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "VPSGoGo",
			Width:           1200,
			Height:          780,
			MinWidth:        720,
			MinHeight:       480,
			BackgroundColor: theme.WindowBackground,
			// No title bar: the traffic lights sit inset over the sidebar,
			// which shows the desktop through its material.
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: 52,
			Vibrancy:       mygo.VibrancySidebar,
			StateKey:       "main",
			Content:        ui.View(shell.View),
		})
		runner.Bind(win.Update)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// menu is macOS's default with "Check for Updates…" after About.
func menu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "VPSGoGo", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			updater.MenuItem(),
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	})
}

// mcpBridge is `vpsgogo mcp`, which an agent runs as its MCP server: it
// connects stdin and stdout to the running app. It opens no window.
func mcpBridge() int {
	sock, err := mcpserver.SocketPath()
	if err == nil {
		err = mcpserver.Bridge(sock, os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "vpsgogo mcp:", err)
		return 1
	}
	return 0
}

// runCLI is `vpsgogo <command>`: it asks the running app and prints JSON.
func runCLI(args []string) int {
	sock, err := mcpserver.SocketPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "vpsgogo:", err)
		return cli.ExitNotRunning
	}
	return cli.Run(context.Background(), sock, args, os.Stdout, os.Stderr)
}
