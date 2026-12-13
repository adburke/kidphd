// Package migrations embeds the numbered SQL migration files so they ship
// inside the binary. Name new files NNNN_description.sql with the next
// number; never edit or renumber a file once it has been applied anywhere.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
