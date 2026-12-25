package goctave

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/stdlib"
	"github.com/gdey/goctave/value"
)

const pathSep = string(os.PathListSeparator)

// maxSourceBytes is the largest file source and run read from the host.
const maxSourceBytes = 16 << 20

// registerPathBuiltins adds the built-ins that work on the load path:
// addpath, rmpath, path, genpath, rehash, which, pkg, source and run.
func registerPathBuiltins(ip *Interpreter) {
	in := ip.in
	in.Register("addpath", ip.biAddpath)
	in.Register("rmpath", ip.biRmpath)
	in.Register("path", ip.biPath)
	in.Register("genpath", ip.biGenpath)
	in.Register("rehash", ip.biRehash)
	in.Register("which", ip.biWhich)
	in.Register("pkg", ip.biPkg)
	in.Register("source", ip.biSource)
	in.Register("run", ip.biSource)
}

func str(s string) []value.Value { return []value.Value{value.Str(s)} }

// resolvePath returns the absolute form of p with symbolic links resolved
// (when p exists).
func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	return filepath.Clean(abs), nil
}

// hostPathAllowed reports whether a script may reach the host path p: it
// must lie inside one of the WithScriptPathAccess roots after symbolic
// links are resolved.
func (ip *Interpreter) hostPathAllowed(p string) bool {
	if len(ip.roots) == 0 {
		return false
	}
	real, err := resolvePath(p)
	if err != nil {
		return false
	}
	for _, root := range ip.roots {
		if rel, err := filepath.Rel(root, real); err == nil && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// errPathDenied is the Octave error for a host path a script may not use.
func errPathDenied(fn, what, p string) error {
	return interp.Errorf("goctave:path-access-denied",
		"%s: access to %s '%s' is not allowed: it is outside the load path set up by the host application", fn, what, p)
}

// addDir puts one directory on the path. Directories the host put on the
// load path (and their subdirectories, and directories of WithFS file
// systems) are always allowed; other host directories only inside the
// WithScriptPathAccess roots. found is false when an allowed directory
// does not exist.
func (ip *Interpreter) addDir(fn, dir string, front bool) (found bool, err error) {
	if ip.resolver.AddKnown(dir, front) {
		return true, nil
	}
	if !ip.hostPathAllowed(dir) {
		return false, errPathDenied(fn, "directory", dir)
	}
	return ip.resolver.AddDir(dir, front) == nil, nil
}

// splitDirs collects the directories of path-list arguments.
func splitDirs(c *Call, args []value.Value) ([]string, error) {
	var dirs []string
	for _, a := range args {
		if !value.IsString(a) {
			return nil, c.Errorf("all arguments must be strings")
		}
		s, err := value.StringValue(a)
		if err != nil {
			return nil, c.Errorf("all arguments must be strings")
		}
		for _, d := range strings.Split(s, pathSep) {
			if d != "" {
				dirs = append(dirs, d)
			}
		}
	}
	return dirs, nil
}

func (ip *Interpreter) biAddpath(c *Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	old := strings.Join(ip.resolver.Path(), pathSep)
	args := c.Args
	front := true
	if n := len(args); n > 1 {
		last := args[n-1]
		if value.IsString(last) {
			switch s, _ := value.StringValue(last); s {
			case "-begin", "-BEGIN":
				args = args[:n-1]
			case "-end", "-END":
				front = false
				args = args[:n-1]
			}
		} else if _, ok := last.(*value.Array); ok {
			f, err := value.ScalarFloat(last)
			if err != nil {
				return nil, c.Errorf("OPTION must be '-begin'/0 or '-end'/1")
			}
			front = f == 0
			args = args[:n-1]
		}
	}
	dirs, err := splitDirs(c, args)
	if err != nil {
		return nil, err
	}
	if front { // keep the given order at the front
		for i, j := 0, len(dirs)-1; i < j; i, j = i+1, j-1 {
			dirs[i], dirs[j] = dirs[j], dirs[i]
		}
	}
	for _, d := range dirs {
		found, err := ip.addDir("addpath", d, front)
		if err != nil {
			return nil, err
		}
		if !found {
			c.Interp.Warn("", "addpath: %s: No such file or directory", d)
		}
	}
	if c.Nargout > 0 {
		return str(old), nil
	}
	return nil, nil
}

func (ip *Interpreter) biRmpath(c *Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	old := strings.Join(ip.resolver.Path(), pathSep)
	dirs, err := splitDirs(c, c.Args)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !ip.resolver.Remove(d) {
			c.Interp.Warn("", "rmpath: %s: not found", d)
		}
	}
	if c.Nargout > 0 {
		return str(old), nil
	}
	return nil, nil
}

// UNVERIFIED: the layout of the listing printed by path() without output
// argument, and the warning texts of addpath / rmpath for missing
// directories.
func (ip *Interpreter) biPath(c *Call) ([]value.Value, error) {
	cur := ip.resolver.Path()
	if len(c.Args) > 0 {
		dirs, err := splitDirs(c, c.Args)
		if err != nil {
			return nil, err
		}
		// Check first, so that a refused directory leaves the path as it
		// was.
		curSet := make(map[string]bool, len(cur))
		for _, d := range cur {
			curSet[d] = true
		}
		for _, d := range dirs {
			if _, known := ip.resolver.GenPathKnown(d); !curSet[d] && !known && !ip.hostPathAllowed(d) {
				return nil, errPathDenied("path", "directory", d)
			}
		}
		for _, d := range cur {
			ip.resolver.Remove(d)
		}
		for _, d := range dirs {
			found, err := ip.addDir("path", d, false)
			if err != nil {
				return nil, err
			}
			if !found {
				c.Interp.Warn("", "path: %s: No such file or directory", d)
			}
		}
		if c.Nargout > 0 {
			return str(strings.Join(ip.resolver.Path(), pathSep)), nil
		}
		return nil, nil
	}
	if c.Nargout > 0 {
		return str(strings.Join(cur, pathSep)), nil
	}
	w := c.Interp.Stdout()
	fmt.Fprint(w, "\nOctave's search path contains the following directories:\n\n")
	for _, d := range cur {
		fmt.Fprintln(w, d)
	}
	fmt.Fprintln(w)
	return nil, nil
}

func (ip *Interpreter) biGenpath(c *Call) ([]value.Value, error) {
	if len(c.Args) < 1 {
		return nil, c.InvalidCall()
	}
	dir, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("DIR must be a string")
	}
	if subs, ok := ip.resolver.GenPathKnown(dir); ok {
		return str(strings.Join(subs, pathSep)), nil
	}
	if !ip.hostPathAllowed(dir) {
		// As for a directory that does not exist: nothing is revealed and
		// the addpath that usually follows has nothing to add.
		return str(""), nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return str(""), nil
	}
	subs := stdlib.GenPath(os.DirFS(abs), ".")
	for i, s := range subs {
		if s == "." {
			subs[i] = dir
		} else {
			subs[i] = filepath.Join(dir, filepath.FromSlash(s))
		}
	}
	return str(strings.Join(subs, pathSep)), nil
}

func (ip *Interpreter) biRehash(c *Call) ([]value.Value, error) {
	ip.resolver.Rehash()
	c.Interp.ClearFunctionCache()
	return nil, nil
}

// UNVERIFIED: the printed wording ("'f' is a function from the file ...",
// "'f' is a built-in function", ...) and the value returned with an output
// argument for built-ins ("built-in function") and variables ("variable")
// follow Octave's documented behaviour but were not compared with Octave.
func (ip *Interpreter) biWhich(c *Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	var outs []string
	for i := range c.Args {
		name, err := c.String(i)
		if err != nil {
			return nil, c.Errorf("NAME must be a string")
		}
		in := c.Interp
		var line, ret string
		switch kind := in.FunctionKind(name); {
		case in.HasVar(name):
			line, ret = fmt.Sprintf("'%s' is a variable", name), "variable"
		case kind == "command-line":
			line, ret = fmt.Sprintf("'%s' is a command-line function", name), "command-line function"
		case kind == "file":
			file, ok := ip.resolver.Which(name)
			if !ok {
				file = name
			}
			line, ret = fmt.Sprintf("'%s' is a function from the file %s", name, file), file
		case kind == "built-in":
			line, ret = fmt.Sprintf("'%s' is a built-in function", name), "built-in function"
		}
		if c.Nargout == 0 && line != "" {
			fmt.Fprintln(in.Stdout(), line)
		}
		outs = append(outs, ret)
	}
	if c.Nargout == 0 {
		return nil, nil
	}
	if len(outs) == 1 {
		return str(outs[0]), nil
	}
	return []value.Value{value.CellOfStrings(outs)}, nil
}

// biPkg accepts "pkg load NAME" and "pkg unload NAME" as no-ops, because
// scripts commonly start with them and goctave has no package system: the
// functions a package would provide are either built in or missing.
func (ip *Interpreter) biPkg(c *Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	action, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("ACTION must be a string")
	}
	switch action {
	case "load", "unload":
		return nil, nil
	case "list":
		if c.Nargout > 0 {
			return []value.Value{value.NewCell(1, 0)}, nil
		}
		return nil, nil
	}
	return nil, c.Errorf("the action '%s' is not supported (goctave has no package system)", action)
}

// biSource implements source(FILE) and run(SCRIPT): the file is read
// through the load path's file systems, or from the host file system when
// it lies inside a WithScriptPathAccess root.
//
// UNVERIFIED: the error messages for a missing file.
func (ip *Interpreter) biSource(c *Call) ([]value.Value, error) {
	if len(c.Args) != 1 {
		return nil, c.InvalidCall()
	}
	name, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("FILE must be a string")
	}
	candidates := []string{name}
	denied := false
	if c.Name == "run" && !strings.HasSuffix(name, ".m") {
		candidates = []string{name + ".m", name}
	}
	for _, cand := range candidates {
		src, display, err := ip.resolver.ReadFile(cand)
		if err != nil {
			if !ip.hostPathAllowed(cand) {
				denied = true
			} else if st, serr := os.Stat(cand); serr == nil && st.Mode().IsRegular() && st.Size() <= maxSourceBytes {
				if b, oerr := os.ReadFile(cand); oerr == nil {
					src, display, err = b, cand, nil
				}
			}
		}
		if err == nil {
			return nil, c.Interp.EvalString(c.Interp.Context(), display, string(src))
		}
	}
	if denied {
		return nil, errPathDenied(c.Name, "file", name)
	}
	if c.Name == "run" {
		return nil, interp.Errorf("", "run: file SCRIPT must exist and be a valid Octave scriptfile")
	}
	return nil, interp.Errorf("", "source: error sourcing file '%s'", name)
}
