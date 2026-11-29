// Package services adapts packages/core and the platform to the views.
// It holds no business rules.
package services

import (
	"os"
	"runtime"
)

// AppInfo describes the running app.
type AppInfo struct {
	Version   string
	OS        string
	Arch      string
	GoVersion string
	// MCPCommand is what an agent runs to reach the MCP server: this
	// executable with the mcp argument. Empty when unknown.
	MCPCommand string
}

// System reports facts about the app and the machine it runs on.
type System struct {
	Version string
}

// Info returns the app version and platform.
func (s System) Info() AppInfo {
	info := AppInfo{Version: s.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version()}
	if exe, err := os.Executable(); err == nil {
		info.MCPCommand = exe + " mcp"
	}
	return info
}
