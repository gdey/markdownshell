//go:build ignore

// gen builds each plugin mdsh bundles, from plugins/<name>, into
// <name>/ here: its plugin.toml and README.md, its player.js and
// player.css if it has a player, its module gzipped as render.wasm.gz
// if it has one (a plugin that draws only controls may not), and
// LICENSES, the licenses of the modules it is built from. It builds
// with the exact Go release the plugin's go.mod names, with no paths,
// build ID or VCS stamp, so the same source gives the same bytes
// anywhere, and CI checks the committed files are what it gives.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// plugins are the bundled plugins, by their folder under plugins/.
var plugins = []string{"mermaid", "cast", "controls"}

func main() {
	for _, name := range plugins {
		if err := gen(name); err != nil {
			fmt.Fprintf(os.Stderr, "gen %s: %v\n", name, err)
			os.Exit(1)
		}
	}
}

func gen(name string) error {
	src := filepath.Join("..", "..", "plugins", name)
	gomod, err := os.ReadFile(filepath.Join(src, "go.mod"))
	if os.IsNotExist(err) {
		// A plugin that draws only controls, and nothing elsewhere,
		// has no module: it is its player alone.
		return write(name, src, nil, nil)
	} else if err != nil {
		return err
	}
	version := ""
	for _, line := range strings.Split(string(gomod), "\n") {
		if v, ok := strings.CutPrefix(line, "go "); ok {
			version = strings.TrimSpace(v)
		}
	}
	if strings.Count(version, ".") != 2 {
		return fmt.Errorf("%s/go.mod names go %q; it needs an exact release, such as 1.27.0", src, version)
	}
	tmp, err := os.MkdirTemp("", "bundled-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	wasm := filepath.Join(tmp, "render.wasm")
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", wasm, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOTOOLCHAIN=go"+version, "GOFLAGS=")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	module, err := os.ReadFile(wasm)
	if err != nil {
		return err
	}
	var gz bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		return err
	}
	zw.Write(module)
	if err := zw.Close(); err != nil {
		return err
	}
	licenses, err := licensesOf(src)
	if err != nil {
		return err
	}
	return write(name, src, gz.Bytes(), licenses)
}

// write writes plugin name, from src, into name/ here, with its module
// gzipped, if it has one, and the licenses of what it is built from:
// with no module, only mdsh's own.
func write(name, src string, gz, licenses []byte) error {
	manifest, err := os.ReadFile(filepath.Join(src, "plugin.toml"))
	if err != nil {
		return err
	}
	if licenses == nil {
		mdsh, err := os.ReadFile(filepath.Join("..", "..", "LICENSE"))
		if err != nil {
			return err
		}
		licenses = fmt.Appendf(nil, "The %s plugin is part of mdsh, under its license.\n\n%s", name, mdsh)
	}
	if err := os.MkdirAll(name, 0o755); err != nil {
		return err
	}
	readme, err := os.ReadFile(filepath.Join(src, "README.md"))
	if err != nil {
		return err
	}
	files := map[string][]byte{"plugin.toml": manifest, "README.md": readme, "LICENSES": licenses}
	if gz != nil {
		files["render.wasm.gz"] = gz
	}
	// A player, built from the plugin's source by go generate in
	// cmd/mdsh-gui, goes as it is.
	for _, f := range []string{"player.js", "player.css"} {
		data, err := os.ReadFile(filepath.Join(src, f))
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		files[f] = data
	}
	for f, data := range files {
		if err := os.WriteFile(filepath.Join(name, f), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// licensesOf is the license of each module the plugin in src vendors,
// in vendor/modules.txt's order, with mdsh's own for the modules in
// this repository.
func licensesOf(src string) ([]byte, error) {
	f, err := os.Open(filepath.Join(src, "vendor", "modules.txt"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out bytes.Buffer
	fmt.Fprintf(&out, "The %s plugin is built from these modules, under these licenses.\n", filepath.Base(src))
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// "# path version" or "# path version => replacement"; a
		// bare "# path => replacement" repeats a replace.
		if len(fields) < 3 || fields[0] != "#" || fields[2] == "=>" {
			continue
		}
		path, version := fields[1], fields[2]
		lic := filepath.Join(src, "vendor", path, "LICENSE")
		if strings.HasPrefix(path, "github.com/gdey/markdownshell/") {
			lic, version = filepath.Join("..", "..", "LICENSE"), "(mdsh)"
		}
		text, err := os.ReadFile(lic)
		if err != nil {
			return nil, fmt.Errorf("%s has no LICENSE: %w", path, err)
		}
		fmt.Fprintf(&out, "\n%s %s\n%s\n\n%s", path, version, strings.Repeat("-", len(path)+1+len(version)), text)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	// A player bundles xterm.js when it imports it.
	if js, err := os.ReadFile(filepath.Join(src, "player.ts")); err == nil && bytes.Contains(js, []byte(`"@xterm/xterm"`)) {
		text, err := os.ReadFile(filepath.Join("..", "..", "web", "vendor", "licenses", "@xterm__xterm.txt"))
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&out, "\n@xterm/xterm (in player.js)\n---------------------------\n\n%s", text)
	}
	return out.Bytes(), nil
}
