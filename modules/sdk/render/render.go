// Package render is apart from sdk so that a module without HTML does not link templ: it adds about
// 3 MB of WASM and 25 MB of server memory.
package render

import (
	"context"
	"strings"

	"github.com/a-h/templ"
)

// HTML renders c for a panel or an sdk.Response.
func HTML(c templ.Component) string {
	var b strings.Builder
	_ = c.Render(context.Background(), &b)
	return b.String()
}
