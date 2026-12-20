// Package migrations embeds the schema of the Admin database.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
