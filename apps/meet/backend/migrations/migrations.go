// Package migrations embeds the schema of the Meet database: its copy of Admin's directory, meetings, attendance
// and what waits to be sent to Admin.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
