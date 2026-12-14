// Package assets is apart from sdk so that only a module with files links embed.
package assets

import (
	"errors"
	"io/fs"

	"github.com/extism/go-pdk"
)

var served fs.FS

// Serve hands the host every file under files' assets/ directory, named from there.
func Serve(files fs.FS) { served = files }

//go:wasmexport assets
func export() int32 {
	out, err := read()
	if err == nil {
		err = pdk.OutputJSON(out)
	}
	if err != nil {
		pdk.SetError(err)
		return 1
	}
	return 0
}

func read() (map[string][]byte, error) {
	if served == nil {
		return nil, errors.New("assets.Serve was not called")
	}
	dir, err := fs.Sub(served, "assets")
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	err = fs.WalkDir(dir, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out[path], err = fs.ReadFile(dir, path)
		return err
	})
	return out, err
}
