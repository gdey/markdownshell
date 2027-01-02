// Package bundled holds the plugins mdsh ships with, built from
// plugins/ in this repository by gen.go. plugin.InstallBundled puts them
// in the plugin directory.
package bundled

//go:generate go run gen.go

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed mermaid cast controls
var files embed.FS

// names are the bundled plugins, by folder.
var names = []string{"mermaid", "cast", "controls"}

// Plugin is one bundled plugin.
type Plugin struct {
	Name string
	// ID is the SHA-256 of its files as embedded: a new build of the
	// plugin has a new ID.
	ID string
}

// All are the bundled plugins.
func All() []Plugin {
	out := make([]Plugin, 0, len(names))
	for _, name := range names {
		h := sha256.New()
		fs.WalkDir(files, name, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			data, err := files.ReadFile(p)
			if err != nil {
				return err
			}
			io.WriteString(h, p+"\x00")
			h.Write(data)
			return nil
		})
		out = append(out, Plugin{Name: name, ID: hex.EncodeToString(h.Sum(nil))})
	}
	return out
}

// Write writes p's files into dir, as a plugin folder to install:
// render.wasm.gz is written as render.wasm.
func (p Plugin) Write(dir string) error {
	return fs.WalkDir(files, p.Name, func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(name, p.Name+"/")
		if strings.HasSuffix(rel, ".gz") {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return err
			}
			if data, err = io.ReadAll(zr); err != nil {
				return err
			}
			rel = strings.TrimSuffix(rel, ".gz")
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0o600)
	})
}
