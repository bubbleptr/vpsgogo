// Package skills holds the Agent Skills VPSGoGo ships for the user's own
// agent (one SKILL.md directory each), embedded so the app can install
// them. See docs/SPEC.md §4.5.3.
package skills

import "embed"

// FS holds every skill directory, such as vpsgogo/SKILL.md.
//
//go:embed */SKILL.md
var FS embed.FS
