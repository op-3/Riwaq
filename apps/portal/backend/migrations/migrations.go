// Package migrations embeds the schema of the Portal database: its copy of Admin's directory, nothing else.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
