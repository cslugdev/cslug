// Package schema holds cslug's own migrations: the tables its services use (sessions, rate limits, jobs, used
// tokens). Apps get them through app.Migrations.
package schema

import "embed"

// FS holds the .sql files at its root.
//
//go:embed *.sql
var FS embed.FS
