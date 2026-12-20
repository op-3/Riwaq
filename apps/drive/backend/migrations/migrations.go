// Package migrations embeds the schema of the Drive database: its copy of Admin's directory, and files.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
