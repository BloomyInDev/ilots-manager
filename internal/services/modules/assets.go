package modules

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"

	extism "github.com/extism/go-sdk"
	"github.com/tetratelabs/wazero"
)

// Asset is a file a module serves as is. Gzip is nil when compressing it gains nothing.
type Asset struct {
	Type       string
	Data, Gzip []byte
}

// loadAssets copies the files out of the module once, so that serving one never calls it.
func (m *Module) loadAssets(ctx context.Context) error {
	plugin, err := m.compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig()})
	if err != nil {
		return err
	}
	exported := plugin.FunctionExists("assets")
	_ = plugin.Close(ctx)
	files := map[string][]byte{}
	if exported {
		out, err := m.call(ctx, "", "assets", nil)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(out, &files); err != nil {
			return err
		}
	}
	for _, s := range m.Scripts {
		if _, ok := files[s]; !ok {
			return fmt.Errorf("script %q is not among the assets", s)
		}
	}
	hash := sha256.New()
	m.assets = make(map[string]Asset, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name]
		_, _ = fmt.Fprintf(hash, "%s %d\n", name, len(data))
		_, _ = hash.Write(data)
		a := Asset{Type: cmp.Or(mime.TypeByExtension(path.Ext(name)), http.DetectContentType(data)), Data: data}
		var zipped bytes.Buffer
		w := gzip.NewWriter(&zipped)
		_, _ = w.Write(data)
		_ = w.Close()
		if zipped.Len() < len(data) {
			a.Gzip = zipped.Bytes()
		}
		m.assets[name] = a
	}
	m.assetsHash = hex.EncodeToString(hash.Sum(nil))[:12]
	return nil
}

// ScriptURLs are where the pages showing the module load its scripts. The hash of the assets is in
// them, so a browser may keep each for good.
func (m *Module) ScriptURLs() []string {
	out := make([]string, len(m.Scripts))
	for i, s := range m.Scripts {
		out[i] = "/modules/" + m.ID + "/" + m.assetsHash + "/" + s
	}
	return out
}

// Asset finds a file of a loaded module; an old hash finds nothing.
func (h *Host) Asset(module, hash, name string) (Asset, bool) {
	m, err := h.module(module)
	if err != nil || hash != m.assetsHash {
		return Asset{}, false
	}
	a, ok := m.assets[name]
	return a, ok
}
