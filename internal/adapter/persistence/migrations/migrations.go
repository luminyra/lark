// Package migrations holds lark's PostgreSQL schema, which cask's
// DB.Migrate applies at startup.
package migrations

import "embed"

// FS holds the migrations, applied in file name order.
//
//go:embed *.sql
var FS embed.FS
