// Package migrations embeds the SQL files into the binaries.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
