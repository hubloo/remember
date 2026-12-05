// Package migrations embeds the schema of the database, one folder per engine, one SQL file per
// migration, applied in the order of their names.
package migrations

import "embed"

// SQLite holds the migrations of SQLite, under sqlite/.
//
//go:embed sqlite/*.sql
var SQLite embed.FS
