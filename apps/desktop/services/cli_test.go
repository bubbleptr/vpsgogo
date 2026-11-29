package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCLI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin") // created on demand
	exe := func(p string) func() (string, error) { return func() (string, error) { return p, nil } }

	link, err := installCLI(dir, exe("/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); got != "/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo" || filepath.Base(link) != "vpsgogo" {
		t.Errorf("%s -> %s", link, got)
	}
	// The app moved: installing again points the link at it.
	if _, err := installCLI(dir, exe("/Users/x/Applications/VPSGoGo.app/Contents/MacOS/VPSGoGo")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); !strings.HasPrefix(got, "/Users/x/") {
		t.Errorf("link not updated: %s", got)
	}
	// Someone else's vpsgogo is left alone.
	os.Remove(link)
	os.WriteFile(link, []byte("#!/bin/sh\n"), 0o755)
	if _, err := installCLI(dir, exe("/x")); err == nil {
		t.Error("replaced a file VPSGoGo did not make")
	}
	if b, _ := os.ReadFile(link); string(b) != "#!/bin/sh\n" {
		t.Error("the file was changed")
	}
}
