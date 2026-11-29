package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// CLIName is the command the user and agents type.
const CLIName = "vpsgogo"

// InstallCLI links CLIDir/vpsgogo to the app's executable. It replaces an
// older link but never a file of something else.
func (l *Live) InstallCLI(context.Context) (string, error) {
	return installCLI(l.cliDir, l.exe)
}

func installCLI(dir string, exe func() (string, error)) (string, error) {
	if dir == "" {
		return "", errors.New("services: no directory to install the command line tool in")
	}
	target, err := exe()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	link := filepath.Join(dir, CLIName)
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return "", fmt.Errorf("services: %s exists and is not a link VPSGoGo made; remove it first", link)
		}
		if err := os.Remove(link); err != nil {
			return "", err
		}
	}
	if err := os.Symlink(target, link); err != nil {
		return "", err
	}
	return link, nil
}

// defaultCLIDir is ~/.local/bin, which needs no administrator rights.
func defaultCLIDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "bin")
}
