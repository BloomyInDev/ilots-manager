// Package assets embeds the static files so the binary needs no static folder on disk.
package assets

import "embed"

//go:embed static
var Static embed.FS
