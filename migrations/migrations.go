// Package migrations lives in migrations/ because //go:embed only reaches files at or below it.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
