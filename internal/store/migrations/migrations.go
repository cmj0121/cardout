// Package migrations embeds the schema migrations, one directory of goose SQL files per dialect.
package migrations

import "embed"

// FS holds sqlite/*.sql and postgres/*.sql; goose applies each directory in file-name order.
//
//go:embed sqlite/*.sql postgres/*.sql
var FS embed.FS
