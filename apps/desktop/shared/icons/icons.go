// Package icons holds the app's icons: the stroke style of the free
// Pikaicons set (https://pikaicons.com/free-icons), MIT licensed, see
// LICENSE beside this file. The files in svg are written from the icon
// data of the npm package @pikaicons/core-free, under the names it gives
// them. Only icons of that free set belong here: the paid Pikaicons may
// not be published in an open-source repository.
package icons

import (
	"embed"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
)

//go:embed svg/*.svg
var files embed.FS

var (
	Dashboard    = load("grid-dashboard-02")
	Calendar     = load("calendar-default")
	Settings     = load("settings-01")
	Server       = load("server")
	ChevronLeft  = load("chevron-left")
	ChevronRight = load("chevron-right")
	Copy         = load("copy-default")
	Alert        = load("alert-triangle")
	Check        = load("check-tick-circle")
)

func load(name string) *ui.SVG {
	data, err := files.ReadFile("svg/" + name + ".svg")
	if err != nil {
		panic("icons: " + err.Error())
	}
	return ui.MustParseSVG(data)
}

// All parses every embedded icon, by its Pikaicons name.
func All() map[string]*ui.SVG {
	entries, err := files.ReadDir("svg")
	if err != nil {
		panic("icons: " + err.Error())
	}
	all := make(map[string]*ui.SVG, len(entries))
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), path.Ext(e.Name()))
		all[name] = load(name)
	}
	return all
}
