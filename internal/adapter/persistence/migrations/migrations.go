// Package migrations holds bell's PostgreSQL schema, which cask's
// DB.Migrate applies at startup.
//
// A migration that was released is frozen: cask keeps the checksum of the whole
// file, comments included, and a deployed bell does not start with another. Put
// every change in a new file with the next number. The header of 0001_init.sql
// says that it is edited in place and the database recreated. That is no longer so,
// and stands there only because the file cannot change.
package migrations

import "embed"

// FS holds the migrations, applied in file name order.
//
//go:embed *.sql
var FS embed.FS
