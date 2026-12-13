// Package lang embeds the translations: lang/<locale>/<namespace>.json.
package lang

import "embed"

// FS holds the lang/ folder.
//
//go:embed */*.json
var FS embed.FS
