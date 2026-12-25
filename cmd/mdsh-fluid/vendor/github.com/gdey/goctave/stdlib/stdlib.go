// Package stdlib finds Octave functions in directories of user-supplied .m
// files. It implements interp.Resolver over any fs.FS (an embed.FS, a
// testing/fstest.MapFS, os.DirFS of a real directory, ...).
//
// goctave ships no .m files of its own. A user who wants GNU Octave's
// function library points a Resolver at a copy of Octave's "scripts"
// directory that they obtained themselves (AddDirRecursive).
//
// # Lookup rules
//
// The load path is an ordered list of directories. A call to NAME is
// resolved to the first NAME.m found by this search:
//
//  1. the "private" subdirectory of the directory that holds the calling
//     file (and the caller's own directory when the caller itself lives in
//     a private directory);
//  2. each directory of the load path in order.
//
// A dotted name "pkg.fn" (or "a.b.fn") is looked up as "+pkg/fn.m"
// ("+a/+b/fn.m") below each load-path directory. Directories named
// "@class" are ignored (classdef and old-style classes are not supported).
// A file that starts with a function definition is a function file whose
// first function is called (whatever its name) and whose other functions
// are its subfunctions; any other file is a script.
//
// # Caching
//
// Directory listings and parsed files are cached, including the fact that
// a name does not exist, so a lookup is a map access. The cache never looks
// at modification times; call Rehash after files have changed.
//
// # Concurrency
//
// A Resolver is safe for concurrent use. Clone returns a resolver with an
// independent load path that shares the parse cache with the original, so
// that many interpreters (one per request, say) can use one parsed copy of
// a large library. Parsed files are immutable.
package stdlib

import (
	"errors"
	"fmt"
	"github.com/gdey/goctave/internal/watomic"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/parser"
)

// root is one file system added to a resolver.
type root struct {
	id    int
	fsys  fs.FS
	label string // prefix used in file names shown to the user; may be ""
	osDir string // non-empty for a real directory
}

// display returns the user-visible name of a path inside the root.
func (r *root) display(p string) string {
	if p == "." || p == "" {
		if r.label == "" {
			return "."
		}
		return r.label
	}
	if r.label == "" {
		return p
	}
	if strings.HasSuffix(r.label, "/") {
		return r.label + p
	}
	return r.label + "/" + p
}

// entry is one directory of the load path.
type entry struct {
	root *root
	dir  string // slash path inside root.fsys; "." for its top
}

func (e entry) name() string { return e.root.display(e.dir) }

// listing is the cached content of one directory.
type listing struct {
	files map[string]bool // base names of .m files, without extension
	dirs  []string        // subdirectory names, sorted
}

type fileKey struct {
	root int
	path string
}

// parsed is a cached parse result.
type parsed struct {
	file *ast.File
	errs []*parser.Error
}

// cache is shared between a resolver and its clones.
type cache struct {
	gen      watomic.Uint64 // counts Rehash calls (shared by clones)
	mu       sync.Mutex
	nextRoot int
	lists    map[fileKey]*listing
	files    map[fileKey]*parsed
	byName   map[string]fileKey // ast.File.Name -> location, for private lookup
	roots    map[int]*root
}

// Resolver looks functions up on a load path. The zero value is not usable;
// create one with New.
type Resolver struct {
	// gen counts changes of this resolver's path; with cache.gen it is
	// reported by Generation.
	gen     watomic.Uint64
	mu      sync.Mutex
	c       *cache
	entries []entry
	roots   []*root // every root ever added, for Open/ReadFile
	// noHost forbids touching the host file system (see SetHostAccess).
	noHost bool
}

// ErrHostAccess is returned by AddDir and AddDirRecursive on a resolver
// whose host file system access was switched off with SetHostAccess.
var ErrHostAccess = errors.New("stdlib: access to the host file system is disabled for this resolver")

// SetHostAccess allows (the default) or forbids the resolver to touch the
// host file system. The only operations that ever do are AddDir and
// AddDirRecursive, which open a directory named by an OS path; everything
// else works inside the file systems already added (AddFS, or directories
// added earlier with AddDir). After SetHostAccess(false) those two methods
// fail with ErrHostAccess and no method of the resolver calls into package
// os any more, not even to make a path absolute.
//
// An embedding host that lets scripts call addpath should add the
// directories it wants to expose first and then switch host access off,
// so that a script can only reach what was added explicitly. Clones
// inherit the setting.
func (r *Resolver) SetHostAccess(allow bool) {
	defer r.gen.Add(1)
	r.mu.Lock()
	r.noHost = !allow
	r.mu.Unlock()
}

// HostAccess reports whether AddDir and AddDirRecursive are allowed.
func (r *Resolver) HostAccess() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.noHost
}

// absPath is filepath.Abs in slash form, or "" when host access is off
// (making a relative path absolute asks the OS for the working directory)
// or the path cannot be made absolute. r.mu must be held.
func (r *Resolver) absPath(dir string) string {
	if r.noHost {
		if filepath.IsAbs(dir) {
			return filepath.ToSlash(filepath.Clean(dir))
		}
		return ""
	}
	if a, err := filepath.Abs(dir); err == nil {
		return filepath.ToSlash(a)
	}
	return ""
}

// New returns a resolver with an empty load path.
func New() *Resolver {
	return &Resolver{c: &cache{
		lists:  make(map[fileKey]*listing),
		files:  make(map[fileKey]*parsed),
		byName: make(map[string]fileKey),
		roots:  make(map[int]*root),
	}}
}

// Clone returns a resolver with a copy of r's load path. The two resolvers
// share cached directory listings and parsed files, but changes to the load
// path of one do not affect the other. Rehash on either drops the shared
// cache.
func (r *Resolver) Clone() *Resolver {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &Resolver{
		c:       r.c,
		entries: append([]entry(nil), r.entries...),
		roots:   append([]*root(nil), r.roots...),
		noHost:  r.noHost,
	}
}

func (r *Resolver) newRoot(fsys fs.FS, label, osDir string) *root {
	r.c.mu.Lock()
	r.c.nextRoot++
	rt := &root{id: r.c.nextRoot, fsys: fsys, label: label, osDir: osDir}
	r.c.roots[rt.id] = rt
	r.c.mu.Unlock()
	r.roots = append(r.roots, rt)
	return rt
}

func cleanDir(d string) string {
	d = path.Clean(strings.ReplaceAll(d, "\\", "/"))
	d = strings.TrimPrefix(d, "/")
	if d == "" {
		d = "."
	}
	return d
}

// AddFS appends directories of fsys to the load path. dirs are slash
// separated paths inside fsys; with no dirs the top of fsys is added.
// Directories that do not exist are accepted and simply never match.
func (r *Resolver) AddFS(fsys fs.FS, dirs ...string) {
	r.addFS(fsys, false, dirs)
}

// AddFSRecursive is AddFS for each directory and all of its subdirectories
// (see GenPath for the directories that are skipped).
func (r *Resolver) AddFSRecursive(fsys fs.FS, dirs ...string) {
	r.addFS(fsys, true, dirs)
}

func (r *Resolver) addFS(fsys fs.FS, recursive bool, dirs []string) {
	defer r.gen.Add(1)
	if fsys == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.rootFor(fsys, "", "")
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	for _, d := range dirs {
		d = cleanDir(d)
		if recursive {
			for _, sub := range GenPath(fsys, d) {
				r.appendEntry(entry{rt, sub}, false)
			}
		} else {
			r.appendEntry(entry{rt, d}, false)
		}
	}
}

// rootFor reuses the root of an OS directory that was added before, so that
// adding and removing the same directory repeatedly does not grow state.
func (r *Resolver) rootFor(fsys fs.FS, label, osDir string) *root {
	if osDir != "" {
		for _, rt := range r.roots {
			if rt.osDir == osDir {
				return rt
			}
		}
	} else {
		for _, rt := range r.roots {
			if rt.osDir == "" && sameFS(rt.fsys, fsys) {
				return rt
			}
		}
	}
	return r.newRoot(fsys, label, osDir)
}

// sameFS reports whether two file systems are the identical value, without
// panicking on uncomparable dynamic types (such as fstest.MapFS).
func sameFS(a, b fs.FS) (same bool) {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	if va.Kind() == reflect.Map {
		return va.Pointer() == vb.Pointer()
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

func (r *Resolver) appendEntry(e entry, front bool) {
	for i, old := range r.entries {
		if old.root == e.root && old.dir == e.dir {
			r.entries = append(r.entries[:i], r.entries[i+1:]...)
			break
		}
	}
	if front {
		r.entries = append([]entry{e}, r.entries...)
	} else {
		r.entries = append(r.entries, e)
	}
}

// AddDir appends a directory of the host file system to the load path
// (prepends it when front is true). The directory must exist. This and
// AddDirRecursive are the only methods that open the host file system;
// they fail with ErrHostAccess after SetHostAccess(false). The directory
// is read through os.DirFS, which follows symbolic links: only add
// directories whose content you trust.
func (r *Resolver) AddDir(dir string, front bool) error {
	return r.addDir(dir, front, false)
}

// AddDirRecursive adds a directory of the host file system and all of its
// subdirectories, the way addpath(genpath(dir)) does. Use it to point the
// resolver at a whole tree such as a copy of Octave's scripts directory.
func (r *Resolver) AddDirRecursive(dir string) error {
	return r.addDir(dir, false, true)
}

// AddPathRecursive is an alias of AddDirRecursive.
func (r *Resolver) AddPathRecursive(dir string) error { return r.AddDirRecursive(dir) }

func (r *Resolver) addDir(dir string, front, recursive bool) error {
	defer r.gen.Add(1)
	if !r.HostAccess() {
		return ErrHostAccess
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s: not a directory", dir)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.rootFor(os.DirFS(abs), filepath.ToSlash(abs), abs)
	if !recursive {
		r.appendEntry(entry{rt, "."}, front)
		return nil
	}
	for _, sub := range GenPath(rt.fsys, ".") {
		r.appendEntry(entry{rt, sub}, false)
	}
	return nil
}

// resolveDir finds dir, given by the name Path reports for it or as a path
// inside one of the file systems, in the resolver's file systems. r.mu
// must be held.
func (r *Resolver) resolveDir(dir string) (*root, string, bool) {
	want := strings.ReplaceAll(dir, "\\", "/")
	if len(want) > 1 {
		want = strings.TrimSuffix(want, "/")
	}
	absWant := r.absPath(dir)
	for _, rt := range r.roots {
		var inner string
		pre := strings.TrimSuffix(rt.label, "/") + "/"
		switch {
		case rt.label != "" && (want == rt.label || absWant == rt.label):
			inner = "."
		case rt.label != "" && strings.HasPrefix(want, pre):
			inner = cleanDir(strings.TrimPrefix(want, pre))
		case rt.osDir != "" && strings.HasPrefix(absWant, pre):
			inner = cleanDir(strings.TrimPrefix(absWant, pre))
		case rt.label == "":
			inner = cleanDir(want)
		default:
			continue
		}
		if !fs.ValidPath(inner) {
			continue
		}
		if st, err := fs.Stat(rt.fsys, inner); err == nil && st.IsDir() {
			return rt, inner, true
		}
	}
	return nil, "", false
}

// AddKnown adds a directory by the name Path reports for it, or by a path
// inside one of the file systems given to AddFS. It reports false when no
// file system of the resolver contains such a directory. It lets addpath
// work on embedded file systems without touching the disk.
func (r *Resolver) AddKnown(dir string, front bool) bool {
	defer r.gen.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, inner, ok := r.resolveDir(dir)
	if !ok {
		return false
	}
	r.appendEntry(entry{rt, inner}, front)
	return true
}

// GenPathKnown is GenPath for a directory inside the resolver's file
// systems, named as for AddKnown. The result uses the names Path reports.
func (r *Resolver) GenPathKnown(dir string) ([]string, bool) {
	r.mu.Lock()
	rt, inner, ok := r.resolveDir(dir)
	r.mu.Unlock()
	if !ok {
		return nil, false
	}
	subs := GenPath(rt.fsys, inner)
	out := make([]string, len(subs))
	for i, s := range subs {
		out[i] = rt.display(s)
	}
	return out, true
}

// Remove deletes a directory from the load path, by the name Path reports
// for it. It reports whether the directory was on the path.
func (r *Resolver) Remove(dir string) bool {
	defer r.gen.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	want := strings.TrimSuffix(strings.ReplaceAll(dir, "\\", "/"), "/")
	abs := r.absPath(dir)
	for i, e := range r.entries {
		n := e.name()
		if n == want || (e.root.osDir != "" && n == abs) {
			r.entries = append(r.entries[:i], r.entries[i+1:]...)
			return true
		}
	}
	return false
}

// Path returns the directories of the load path in search order.
func (r *Resolver) Path() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.name()
	}
	return out
}

// Rehash drops every cached directory listing and parsed file, so that
// changed, added and removed files are noticed. The interpreter using the
// resolver should also forget its loaded functions
// (interp.Interp.ClearFunctionCache).
func (r *Resolver) Rehash() {
	defer r.c.gen.Add(1)
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	r.c.lists = make(map[fileKey]*listing)
	r.c.files = make(map[fileKey]*parsed)
	r.c.byName = make(map[string]fileKey)
}

// list returns the cached listing of a directory. c.mu must be held.
func (c *cache) list(rt *root, dir string) *listing {
	key := fileKey{rt.id, dir}
	if l, ok := c.lists[key]; ok {
		return l
	}
	l := &listing{files: map[string]bool{}}
	if fs.ValidPath(dir) {
		if des, err := fs.ReadDir(rt.fsys, dir); err == nil {
			for _, de := range des {
				n := de.Name()
				if isDir(rt.fsys, dir, de) {
					l.dirs = append(l.dirs, n)
				} else if strings.HasSuffix(n, ".m") && len(n) > 2 {
					l.files[strings.TrimSuffix(n, ".m")] = true
				}
			}
			sort.Strings(l.dirs)
		}
	}
	c.lists[key] = l
	return l
}

// isDir reports whether a directory entry is a directory, following
// symbolic links.
func isDir(fsys fs.FS, dir string, de fs.DirEntry) bool {
	if de.IsDir() {
		return true
	}
	if de.Type()&fs.ModeSymlink != 0 {
		if st, err := fs.Stat(fsys, path.Join(dir, de.Name())); err == nil {
			return st.IsDir()
		}
	}
	return false
}

// ResolveFunction implements interp.Resolver.
func (r *Resolver) ResolveFunction(name, callerFile string) (*ast.File, bool) {
	rt, p, ok := r.locate(name, callerFile)
	if !ok {
		return nil, false
	}
	return r.load(rt, p, funcBase(name)), true
}

// Generation changes whenever the resolver's answers may change: when its
// path changes or Rehash forgets the cached directory listings. It lets an
// interpreter cache function lookups (interp.ResolverGeneration).
func (r *Resolver) Generation() uint64 { return r.gen.Load() + r.c.gen.Load() }

func funcBase(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// locate finds the file that defines name.
func (r *Resolver) locate(name, callerFile string) (*root, string, bool) {
	if name == "" || strings.ContainsAny(name, "/\\") {
		return nil, "", false
	}
	r.mu.Lock()
	entries := r.entries
	r.mu.Unlock()

	c := r.c
	c.mu.Lock()
	defer c.mu.Unlock()

	// Package functions: pkg.fn -> +pkg/fn.m.
	if strings.Contains(name, ".") {
		parts := strings.Split(name, ".")
		for _, p := range parts {
			if p == "" {
				return nil, "", false
			}
		}
		rel := ""
		for _, p := range parts[:len(parts)-1] {
			rel = path.Join(rel, "+"+p)
		}
		base := parts[len(parts)-1]
		for _, e := range entries {
			dir := path.Join(e.dir, rel)
			if c.list(e.root, dir).files[base] {
				return e.root, path.Join(dir, base+".m"), true
			}
		}
		return nil, "", false
	}

	// Private functions of the caller's directory.
	if callerFile != "" {
		if loc, ok := c.byName[callerFile]; ok {
			if rt := c.roots[loc.root]; rt != nil {
				cdir := path.Dir(loc.path)
				if path.Base(cdir) == "private" {
					if c.list(rt, cdir).files[name] {
						return rt, path.Join(cdir, name+".m"), true
					}
				}
				pdir := path.Join(cdir, "private")
				if c.list(rt, pdir).files[name] {
					return rt, path.Join(pdir, name+".m"), true
				}
			}
		}
	}

	for _, e := range entries {
		if c.list(e.root, e.dir).files[name] {
			return e.root, path.Join(e.dir, name+".m"), true
		}
	}
	return nil, "", false
}

// load parses (once) the file at p. A file with syntax errors is replaced
// by a function that raises the parse error when called.
func (r *Resolver) load(rt *root, p, name string) *ast.File {
	c := r.c
	key := fileKey{rt.id, p}
	c.mu.Lock()
	if pf, ok := c.files[key]; ok {
		c.mu.Unlock()
		return pf.file
	}
	c.mu.Unlock()

	display := rt.display(p)
	src, err := fs.ReadFile(rt.fsys, p)
	var pf parsed
	if err != nil {
		pf.file = errorStub(display, name, fmt.Sprintf("%s: cannot read file: %v", display, err))
	} else {
		f, errs := parser.Parse(display, src)
		if len(errs) > 0 {
			e := errs[0]
			msg := fmt.Sprintf("parse error near line %d of file %s\n\n  %s", e.Span.Start.Line, display, e.Msg)
			pf.errs = errs
			pf.file = errorStub(display, name, msg)
		} else {
			pf.file = f
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.files[key]; ok { // lost a race: keep one identity
		return old.file
	}
	c.files[key] = &pf
	c.byName[display] = key
	return pf.file
}

// errorStub builds a function file whose only action is to raise msg.
func errorStub(display, name, msg string) *ast.File {
	if !validIdent(name) {
		name = "f"
	}
	quoted := strings.ReplaceAll(msg, "'", "''")
	lines := strings.Split(quoted, "\n")
	// A single-quoted string cannot span lines: join with char(10).
	expr := "['" + strings.Join(lines, "', char(10), '") + "']"
	src := "function varargout = " + name + "(varargin)\n" +
		"  error('Octave:parse-error', '%s', " + expr + ");\n" +
		"end\n"
	f, _ := parser.Parse(display, []byte(src))
	return f
}

func validIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		ok := ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (i > 0 && ch >= '0' && ch <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// Which returns the display name of the file that a top-level call to name
// would run.
func (r *Resolver) Which(name string) (string, bool) {
	rt, p, ok := r.locate(name, "")
	if !ok {
		return "", false
	}
	return rt.display(p), true
}

// ParseErrors returns the syntax errors of the file that defines name, if
// that file was found.
func (r *Resolver) ParseErrors(name string) []*parser.Error {
	rt, p, ok := r.locate(name, "")
	if !ok {
		return nil
	}
	r.load(rt, p, funcBase(name))
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	if pf := r.c.files[fileKey{rt.id, p}]; pf != nil {
		return pf.errs
	}
	return nil
}

// Names returns the sorted names of all functions and scripts callable from
// top-level code: the .m files of the load-path directories and their
// package directories (as "pkg.fn"). Private functions are not listed.
func (r *Resolver) Names() []string {
	r.mu.Lock()
	entries := r.entries
	r.mu.Unlock()
	c := r.c
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	var walkPkg func(rt *root, dir, prefix string, depth int)
	walkPkg = func(rt *root, dir, prefix string, depth int) {
		l := c.list(rt, dir)
		for n := range l.files {
			seen[prefix+n] = true
		}
		if depth > 8 {
			return
		}
		for _, d := range l.dirs {
			if strings.HasPrefix(d, "+") && len(d) > 1 {
				walkPkg(rt, path.Join(dir, d), prefix+d[1:]+".", depth+1)
			}
		}
	}
	for _, e := range entries {
		walkPkg(e.root, e.dir, "", 0)
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// ReadFile reads a file for source/run. name is either a display name as
// reported by Which and Path (directory plus file), or a path relative to
// one of the load-path directories or to the top of one of the file
// systems. Only files inside the resolver's file systems can be read. The
// returned display name identifies the file in messages.
func (r *Resolver) ReadFile(name string) (src []byte, display string, err error) {
	r.mu.Lock()
	entries := append([]entry(nil), r.entries...)
	roots := append([]*root(nil), r.roots...)
	r.mu.Unlock()
	want := strings.ReplaceAll(name, "\\", "/")
	try := func(rt *root, p string) bool {
		p = path.Clean(p)
		if !fs.ValidPath(p) {
			return false
		}
		b, e := fs.ReadFile(rt.fsys, p)
		if e != nil {
			return false
		}
		src, display = b, rt.display(p)
		return true
	}
	for _, rt := range roots {
		if rt.label != "" {
			pre := strings.TrimSuffix(rt.label, "/") + "/"
			if strings.HasPrefix(want, pre) && try(rt, strings.TrimPrefix(want, pre)) {
				return src, display, nil
			}
		}
	}
	if !strings.HasPrefix(want, "/") {
		for _, e := range entries {
			if try(e.root, path.Join(e.dir, want)) {
				return src, display, nil
			}
		}
		for _, rt := range roots {
			if try(rt, want) {
				return src, display, nil
			}
		}
	}
	return nil, "", &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// GenPath returns dir and all directories below it in fsys, depth first in
// name order, the way Octave's genpath does: directories named "private",
// starting with "+", "@" or ".", are skipped (they are never put on a load
// path). The result is empty when dir does not exist.
func GenPath(fsys fs.FS, dir string) []string {
	dir = cleanDir(dir)
	if !fs.ValidPath(dir) {
		return nil
	}
	st, err := fs.Stat(fsys, dir)
	if err != nil || !st.IsDir() {
		return nil
	}
	var out []string
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		out = append(out, d)
		if depth > 64 {
			return
		}
		des, err := fs.ReadDir(fsys, d)
		if err != nil {
			return
		}
		for _, de := range des {
			n := de.Name()
			if n == "private" || strings.HasPrefix(n, "+") || strings.HasPrefix(n, "@") || strings.HasPrefix(n, ".") {
				continue
			}
			if isDir(fsys, d, de) {
				walk(path.Join(d, n), depth+1)
			}
		}
	}
	walk(dir, 0)
	return out
}
