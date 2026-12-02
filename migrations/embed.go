// Package migrations embeds the SQL migrations applied by `collector migrate` (ADR 0011).
package migrations

import "embed"

// FS holds the numbered migration files.
//
//go:embed *.sql
var FS embed.FS
