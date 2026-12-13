// Package starter holds the files `cslug new` copies. In them, "cslugapp" stands for the new app's name.
package starter

import "embed"

// Files is the starter app (under _files, so the Go tool does not build it as part of cslug).
//
//go:embed all:_files
var Files embed.FS

// Root is the folder inside Files.
const Root = "_files"

// TemplVersion is the templ release the starter's generated code needs.
const TemplVersion = "v0.3.1118"
