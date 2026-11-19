// Package apexport ships ap_export.py inside the binary, so a deployment needs only Python and Archipelago.
package apexport

import _ "embed"

//go:embed ap_export.py
var Script []byte
