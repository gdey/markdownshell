package plugin

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Install limits: a plugin is a module and a few files.
const (
	maxInstallBytes = 64 << 20
	maxInstallFiles = 256
)

// Hash returns the SHA-256 of each regular file under dir, by its
// slash-separated path. Anything else, such as a link, is an error: a
// link could point the plugin somewhere its hash doesn't cover.
func Hash(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !e.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = hashOf(data)
		return nil
	})
	return out, err
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Installed is a plugin Install put in place.
type Installed struct {
	Manifest Manifest
	Dir      string
	Hashes   map[string]string
	// Replaced is whether it took the place of an installed plugin of
	// the same name.
	Replaced bool
	// Key is the id of the key mdsh carries that signed it, or "".
	Key string
	// Note says why a plugin.sig didn't make it mdsh's: a key this mdsh
	// doesn't know.
	Note string
}

// Install puts the plugin at src, a directory, a .zip or .tar.gz of
// one, or an http(s) URL of either, into dir, the plugin directory, as
// dir/<name>, and records its files' hashes in st, off. A plugin of the
// same name is replaced, and has to be enabled again.
func Install(ctx context.Context, dir string, st *Store, src string) (*Installed, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(dir, ".install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := fetch(ctx, src, tmp); err != nil {
		return nil, err
	}
	root, err := pluginRoot(tmp)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src, err)
	}
	mf, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(mf)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(root, ModuleFile)); err != nil && m.NeedsModule() {
		return nil, fmt.Errorf("%s: no %s", src, ModuleFile)
	}
	if _, err := os.Stat(filepath.Join(root, RunModuleFile)); err != nil && m.NeedsRunModule() {
		return nil, fmt.Errorf("%s: no %s", src, RunModuleFile)
	}
	if fi, err := os.Stat(filepath.Join(root, ReadmeFile)); err != nil || fi.Size() == 0 {
		return nil, fmt.Errorf("%s: no %s: a plugin needs one, saying what it draws and why it asks for what it asks", src, ReadmeFile)
	}
	hashes, err := Hash(root)
	if err != nil {
		return nil, err
	}
	// A plugin that claims to be mdsh's and isn't is refused before it
	// takes any other's place.
	key, err := CheckSignature(root, m.Name, m.Version, hashes)
	var note string
	if errors.Is(err, ErrUnknownKey) {
		note, err = err.Error(), nil
	}
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(dir, m.Name)
	_, statErr := os.Lstat(dest)
	replaced := statErr == nil
	if replaced {
		old := dest + ".old"
		os.RemoveAll(old)
		if err := os.Rename(dest, old); err != nil {
			return nil, err
		}
		defer os.RemoveAll(old)
	}
	if err := os.Rename(root, dest); err != nil {
		return nil, err
	}
	if err := st.Record(m.Name, hashes); err != nil {
		return nil, err
	}
	if key != "" {
		if err := st.setSigned(m.Name, key); err != nil {
			return nil, err
		}
	}
	return &Installed{Manifest: m, Dir: dest, Hashes: hashes, Replaced: replaced, Key: key, Note: note}, nil
}

// Remove deletes the plugin name from dir and its grant from st.
func Remove(dir string, st *Store, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("%q is not a plugin name", name)
	}
	_, known := st.Grant(name)
	p := filepath.Join(dir, name)
	if _, err := os.Lstat(p); err != nil && !known {
		return fmt.Errorf("plugin %s is not installed", name)
	}
	if err := os.RemoveAll(p); err != nil {
		return err
	}
	return st.Forget(name)
}

// pluginRoot is the directory under tmp holding plugin.toml: tmp, or
// the one directory in it, as an archive of a folder unpacks.
func pluginRoot(tmp string) (string, error) {
	if _, err := os.Stat(filepath.Join(tmp, ManifestFile)); err == nil {
		return tmp, nil
	}
	es, err := os.ReadDir(tmp)
	if err != nil {
		return "", err
	}
	if len(es) == 1 && es[0].IsDir() {
		sub := filepath.Join(tmp, es[0].Name())
		if _, err := os.Stat(filepath.Join(sub, ManifestFile)); err == nil {
			return sub, nil
		}
	}
	return "", fmt.Errorf("no %s", ManifestFile)
}

// fetch unpacks or copies src into dest.
func fetch(ctx context.Context, src, dest string) error {
	if strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://") {
		data, err := download(ctx, src)
		if err != nil {
			return err
		}
		return unpack(data, dest)
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyDir(src, dest)
	}
	if info.Size() > maxInstallBytes {
		return fmt.Errorf("%s is over %d MiB", src, maxInstallBytes>>20)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return unpack(data, dest)
}

func download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxInstallBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxInstallBytes {
		return nil, fmt.Errorf("%s is over %d MiB", url, maxInstallBytes>>20)
	}
	return data, nil
}

// unpack writes the zip or gzipped tar in data into dest.
func unpack(data []byte, dest string) error {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return unzip(data, dest)
	case bytes.HasPrefix(data, []byte("\x1f\x8b")):
		return untar(data, dest)
	}
	return errors.New("not a directory, a .zip or a .tar.gz")
}

// unpacker writes an archive's files under dest, refusing names that
// would land outside it and anything but files and folders, and keeping
// to the install limits.
type unpacker struct {
	dest  string
	files int
	bytes int64
}

func (u *unpacker) path(name string) (string, error) {
	clean := path.Clean(strings.ReplaceAll(name, `\`, "/"))
	if clean == "." || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, ":") {
		return "", fmt.Errorf("archive entry %q is outside the plugin", name)
	}
	return filepath.Join(u.dest, filepath.FromSlash(clean)), nil
}

func (u *unpacker) file(name string, r io.Reader) error {
	p, err := u.path(name)
	if err != nil {
		return err
	}
	if u.files++; u.files > maxInstallFiles {
		return fmt.Errorf("more than %d files", maxInstallFiles)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, maxInstallBytes-u.bytes+1))
	u.bytes += n
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && u.bytes > maxInstallBytes {
		err = fmt.Errorf("over %d MiB unpacked", maxInstallBytes>>20)
	}
	return err
}

func (u *unpacker) dir(name string) error {
	p, err := u.path(name)
	if err != nil {
		return err
	}
	return os.MkdirAll(p, 0o700)
}

func unzip(data []byte, dest string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	u := &unpacker{dest: dest}
	for _, f := range zr.File {
		switch mode := f.Mode(); {
		case mode.IsDir():
			if err := u.dir(f.Name); err != nil {
				return err
			}
		case mode.IsRegular():
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = u.file(f.Name, rc)
			rc.Close()
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("archive entry %q is not a file or a folder", f.Name)
		}
	}
	return nil
}

func untar(data []byte, dest string) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	u := &unpacker{dest: dest}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = u.dir(h.Name)
		case tar.TypeReg:
			err = u.file(h.Name, tr)
		case tar.TypeXGlobalHeader:
		default:
			err = fmt.Errorf("archive entry %q is not a file or a folder", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

// copyDir copies src's files into dest, refusing links.
func copyDir(src, dest string) error {
	u := &unpacker{dest: dest}
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if slices.Contains(strings.Split(rel, "/"), ".git") {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case e.IsDir():
			return u.dir(rel)
		case e.Type().IsRegular():
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			return u.file(rel, f)
		}
		return fmt.Errorf("%s is not a file or a folder", p)
	})
}
