// Package assets is apart from sdk so that only a module with files links embed.
package assets

import (
	"io/fs"

	"github.com/extism/go-pdk"
)

// Output answers the assets export with every file under files' assets/ directory, named from there.
func Output(files fs.FS) error {
	dir, err := fs.Sub(files, "assets")
	if err != nil {
		return err
	}
	out := map[string][]byte{}
	if err := fs.WalkDir(dir, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out[path], err = fs.ReadFile(dir, path)
		return err
	}); err != nil {
		return err
	}
	return pdk.OutputJSON(out)
}
