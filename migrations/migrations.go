// Package migrations holds the numbered, forward-only SQL migrations of the
// core database (AC-05, CF-2). internal/store applies them at startup.
//
// File names are NNNN_name.sql, numbered from 0001 without gaps. A file is
// never edited after it has shipped in a release.
package migrations

import "embed"

// FS holds the migration files.
//
//go:embed *.sql
var FS embed.FS
