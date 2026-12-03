package interp

import (
	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// store is variable storage shared between scopes: the global variables or
// the persistent variables of one function.
type store struct {
	vars   map[string]value.Value
	global bool
}

// frame is one activation record: the base workspace or a function call.
type frame struct {
	vars map[string]value.Value
	// links maps names declared global/persistent to their storage.
	links map[string]*store

	fn      *Function // nil for the base workspace and anonymous functions
	file    *funcFile // file whose subfunctions are visible; may be nil
	isAnon  bool
	name    string // function name for error stacks
	nargin  int
	nargout int
	ignored []bool // outputs ignored with ~ by the caller

	pos token.Pos // statement being executed
	// scripts is the stack of source units running in this workspace: the
	// source given to EvalString / EvalFile and script files called from
	// it. Each has its own entry in error and warning traces.
	scripts []scriptCtx
	// freeze > 0 while an eval string runs: its statements do not move pos,
	// so traces keep pointing at the statement that called eval.
	freeze int
}

// scriptCtx is one source unit running in a frame's workspace.
type scriptCtx struct {
	name    string    // script name for traces; "" for host-evaluated source
	file    string    // source name (ast.File.Name)
	callPos token.Pos // position in the enclosing unit when it started
	help    string    // leading comment block of the source (its help text)
}

func newFrame(fn *Function, file *funcFile) *frame {
	f := &frame{vars: make(map[string]value.Value, 8), fn: fn, file: file}
	if fn != nil {
		f.name = fn.Def.Name
	}
	return f
}

// get returns the value of a variable WITHOUT marking it shared.
func (f *frame) get(name string) (value.Value, bool) {
	if f.links != nil {
		if st, ok := f.links[name]; ok {
			v := st.vars[name]
			return v, v != nil
		}
	}
	v, ok := f.vars[name]
	return v, ok
}

// set binds a variable. The caller is responsible for the shared mark.
func (f *frame) set(name string, v value.Value) {
	if f.links != nil {
		if st, ok := f.links[name]; ok {
			st.vars[name] = v
			return
		}
	}
	f.vars[name] = v
}

func (f *frame) clear(name string) {
	if f.links != nil {
		if _, ok := f.links[name]; ok {
			delete(f.links, name)
			return
		}
	}
	delete(f.vars, name)
}

func (f *frame) names() []string {
	names := make([]string, 0, len(f.vars)+len(f.links))
	for n := range f.vars {
		names = append(names, n)
	}
	for n, st := range f.links {
		if st.vars[n] != nil {
			names = append(names, n)
		}
	}
	return names
}

// link declares name as global or persistent in the frame. A local value
// of the same name is discarded (Octave reports an error for globals in
// some versions; being lenient is harmless).
func (f *frame) link(name string, st *store) {
	if f.links == nil {
		f.links = make(map[string]*store)
	}
	delete(f.vars, name)
	f.links[name] = st
	if st.vars[name] == nil {
		st.vars[name] = value.Empty()
	}
}

// Function is a function written in Octave code.
type Function struct {
	// Def is the parsed definition.
	Def *ast.FunctionDef

	file    *funcFile
	srcName string // name of the source that defined a command-line function
	persist *store
	// varargin / varargout report whether the last parameter / output is
	// the variadic one.
	varargin, varargout bool
}

// funcFile is the set of functions defined by one source file; the
// functions see each other before anything global.
type funcFile struct {
	name  string // ast.File.Name
	funcs map[string]*Function
	main  *Function // first function; nil for a script file
	ast   *ast.File
}

func newFunction(def *ast.FunctionDef, file *funcFile) *Function {
	fn := &Function{Def: def, file: file}
	if n := len(def.Params); n > 0 && def.Params[n-1].Name == "varargin" {
		fn.varargin = true
	}
	if n := len(def.Outputs); n > 0 && def.Outputs[n-1].Name == "varargout" {
		fn.varargout = true
	}
	return fn
}

// Name returns the function's name.
func (fn *Function) Name() string { return fn.Def.Name }

// addNested registers the functions nested inside def as plain functions
// of the file.
func (ff *funcFile) addNested(body []ast.Stmt) {
	for _, s := range body {
		if d, ok := s.(*ast.FunctionDef); ok {
			ff.funcs[d.Name] = newFunction(d, ff)
			ff.addNested(d.Body)
		}
	}
}

// endCtx is the object and subscript position an "end" inside an index
// refers to.
type endCtx struct {
	obj  value.Value // nil: undefined variable (end is 0)
	pos  int         // 0-based subscript position
	n    int         // number of subscripts
	dims []int       // used instead of obj when non-nil
}

func (e endCtx) value() int {
	var dims []int
	switch {
	case e.dims != nil:
		dims = e.dims
	case e.obj != nil:
		dims = e.obj.Dims()
	default:
		return 0
	}
	if e.n <= 1 {
		n := 1
		for _, d := range dims {
			n *= d
		}
		return n
	}
	if e.pos < e.n-1 {
		if e.pos < len(dims) {
			return dims[e.pos]
		}
		return 1
	}
	n := 1
	for k := e.pos; k < len(dims); k++ {
		n *= dims[k]
	}
	return n
}
