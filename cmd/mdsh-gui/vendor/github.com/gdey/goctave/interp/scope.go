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

// layout maps the variable names of a scope to slots of a frame.
//
// A function's layout lists every name its body mentions (computed once,
// see Function.layout), so a call's variables live in a plain slice and an
// identifier finds its slot without hashing its name: each *ast.Ident
// remembers the slot it had in the last layout it was evaluated in
// (slotFor). Names that appear at run time (eval, assignin, the base
// workspace, script files) are appended with add; frames whose slice is
// shorter than the layout treat the missing slots as undefined and grow
// on assignment. A layout belongs to one interpreter.
type layout struct {
	idx   map[string]int
	names []string
}

func newLayout(capacity int) *layout {
	return &layout{idx: make(map[string]int, capacity), names: make([]string, 0, capacity)}
}

// add returns the slot of name, adding it if needed.
func (l *layout) add(name string) int {
	if i, ok := l.idx[name]; ok {
		return i
	}
	i := len(l.names)
	l.idx[name] = i
	l.names = append(l.names, name)
	return i
}

// slotRef is what an identifier node caches: its slot in one layout, or
// (idx < 0) that the layout had no such name while it had n names.
type slotRef struct {
	lay *layout
	idx int
	n   int
}

// slotFor returns the slot of id in l (adding the name when add is true;
// otherwise ok is false for a name the layout does not have), using and
// refreshing the slot cached on the node.
func (l *layout) slotFor(id *ast.Ident, add bool) (int, bool) {
	if r, ok := id.VarCache().(*slotRef); ok && r.lay == l {
		if r.idx >= 0 {
			return r.idx, true
		}
		if !add && r.n == len(l.names) {
			return 0, false // still not a name of the layout
		}
	}
	i, ok := l.idx[id.Name]
	if !ok {
		if !add {
			id.SetVarCache(&slotRef{lay: l, idx: -1, n: len(l.names)})
			return 0, false
		}
		i = l.add(id.Name)
	}
	id.SetVarCache(&slotRef{lay: l, idx: i})
	return i, true
}

// frame is one activation record: the base workspace or a function call.
type frame struct {
	lay   *layout
	slots []value.Value // by slot of lay; nil = undefined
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

	// noGuard > 0 while a loop guard (hoistGuard) covers the statements
	// of this frame running at script depth noGuardScripts: they then run
	// without a guard of their own. stmtPos is the position of the
	// innermost such statement running, which the loop guard reports if a
	// statement fails.
	noGuard        int
	noGuardScripts int
	stmtPos        token.Pos
}

// scriptCtx is one source unit running in a frame's workspace.
type scriptCtx struct {
	name    string    // script name for traces; "" for host-evaluated source
	file    string    // source name (ast.File.Name)
	callPos token.Pos // position in the enclosing unit when it started
	help    string    // leading comment block of the source (its help text)
}

func newFrame(fn *Function, file *funcFile) *frame {
	f := &frame{fn: fn, file: file}
	if fn != nil {
		f.name = fn.Def.Name
		f.lay = fn.layout()
	} else {
		f.lay = newLayout(16)
	}
	f.slots = make([]value.Value, len(f.lay.names))
	return f
}

// at returns the variable in slot i (nil if undefined).
func (f *frame) at(i int) value.Value {
	if i < len(f.slots) {
		return f.slots[i]
	}
	return nil
}

// setAt binds slot i, growing the frame to the layout if needed.
func (f *frame) setAt(i int, v value.Value) {
	if i >= len(f.slots) {
		f.grow()
	}
	f.slots[i] = v
}

// grow extends the slots to the current size of the layout.
func (f *frame) grow() {
	n := len(f.lay.names)
	if n <= cap(f.slots) {
		f.slots = f.slots[:n]
		return
	}
	s := make([]value.Value, n, n+n/2+4)
	copy(s, f.slots)
	f.slots = s
}

// get returns the value of a variable WITHOUT marking it shared.
func (f *frame) get(name string) (value.Value, bool) {
	if f.links != nil {
		if st, ok := f.links[name]; ok {
			v := st.vars[name]
			return v, v != nil
		}
	}
	i, ok := f.lay.idx[name]
	if !ok {
		return nil, false
	}
	v := f.at(i)
	return v, v != nil
}

// getID is get for an identifier of the source: no hashing once the node
// has seen this frame's layout.
func (f *frame) getID(id *ast.Ident) (value.Value, bool) {
	if f.links != nil {
		return f.get(id.Name)
	}
	i, ok := f.lay.slotFor(id, false)
	if !ok {
		return nil, false
	}
	v := f.at(i)
	return v, v != nil
}

// set binds a variable. The caller is responsible for the shared mark.
func (f *frame) set(name string, v value.Value) {
	if f.links != nil {
		if st, ok := f.links[name]; ok {
			st.vars[name] = v
			return
		}
	}
	f.setAt(f.lay.add(name), v)
}

// setID is set for an identifier of the source.
func (f *frame) setID(id *ast.Ident, v value.Value) {
	if f.links != nil {
		f.set(id.Name, v)
		return
	}
	i, _ := f.lay.slotFor(id, true)
	f.setAt(i, v)
}

func (f *frame) clear(name string) {
	if f.links != nil {
		if _, ok := f.links[name]; ok {
			delete(f.links, name)
			return
		}
	}
	if i, ok := f.lay.idx[name]; ok && i < len(f.slots) {
		f.slots[i] = nil
	}
}

// clearAll removes every local variable (links are kept, as before).
func (f *frame) clearAll() { clear(f.slots) }

// each calls fn for every defined local variable (not the linked ones).
func (f *frame) each(fn func(name string, v value.Value)) {
	for i, v := range f.slots {
		if v != nil {
			fn(f.lay.names[i], v)
		}
	}
}

func (f *frame) names() []string {
	names := make([]string, 0, len(f.slots)+len(f.links))
	f.each(func(n string, _ value.Value) { names = append(names, n) })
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
	if i, ok := f.lay.idx[name]; ok && i < len(f.slots) {
		f.slots[i] = nil
	}
	f.links[name] = st
	if st.vars[name] == nil {
		st.vars[name] = value.Empty()
	}
}

// Function is a function written in Octave code.
type Function struct {
	// Def is the parsed definition.
	Def *ast.FunctionDef

	// lay is the variable layout of the function's calls (see layout);
	// paramSlots and outSlots are the slots of its parameters (-1 for an
	// ignored one) and outputs.
	lay                  *layout
	paramSlots, outSlots []int
	// body is the compiled body (see bodyInfo).
	body *forInfo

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

// layout returns the variable layout of fn's calls, built on first use:
// the parameters, the outputs, then every other name the body mentions
// (outside nested function definitions, which have their own scope).
func (fn *Function) layout() *layout {
	if fn.lay != nil {
		return fn.lay
	}
	d := fn.Def
	l := newLayout(len(d.Params) + len(d.Outputs) + 8)
	fn.paramSlots = make([]int, len(d.Params))
	for i, p := range d.Params {
		fn.paramSlots[i] = -1
		if !p.Ignored {
			fn.paramSlots[i] = l.add(p.Name)
		}
	}
	fn.outSlots = make([]int, len(d.Outputs))
	for i, o := range d.Outputs {
		fn.outSlots[i] = l.add(o.Name)
	}
	l.add("ans")
	addBodyNames(l, d.Body)
	fn.lay = l
	return l
}

// bodyInfo returns the compiled body of fn and whether it may run under
// one guard (hoistGuard), computed on first use.
func (fn *Function) bodyInfo() *forInfo {
	if fn.body == nil || fn.body.off != compileOff {
		fn.body = &forInfo{hoist: hoistable(fn.Def.Body) && !compileOff, body: compileBlock(fn.Def.Body), off: compileOff}
	}
	return fn.body
}

// addBodyNames adds the identifiers of a body to l, not descending into
// nested function definitions.
func addBodyNames(l *layout, body []ast.Stmt) {
	for _, st := range body {
		if _, ok := st.(*ast.FunctionDef); ok {
			continue
		}
		ast.Inspect(st, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FunctionDef:
				return false
			case *ast.Ident:
				l.add(n.Name)
			}
			return true
		})
	}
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
