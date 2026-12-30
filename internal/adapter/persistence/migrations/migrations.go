// Package migrations holds lark's PostgreSQL schema, which cask's
// DB.Migrate applies at startup.
//
// A migration that was released is frozen: cask keeps the checksum of the whole
// file, comments included, and a deployed lark does not start with another. Put
// every change in a new file with the next number.
package migrations

import "embed"

// FS holds the migrations, applied in file name order.
//
//go:embed *.sql
var FS embed.FS
