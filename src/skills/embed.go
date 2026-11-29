// Package skills embeds the agent skill that "dash-cli skill" prints, so the
// skill always matches the binary.
package skills

import _ "embed"

// SKILL is the text of dash-docs/SKILL.md.
//
//go:embed dash-docs/SKILL.md
var SKILL string
