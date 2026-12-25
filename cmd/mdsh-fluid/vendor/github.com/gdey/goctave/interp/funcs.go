package interp

import (
	"context"
	"fmt"
	"github.com/gdey/goctave/internal/clockctx"
	"sort"
	"strings"
	"sync"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/parser"
	"github.com/gdey/goctave/value"
)

// funcRef is a resolved callable.
type funcRef struct {
	name    string
	user    *Function
	builtin Builtin
	pure    bool      // builtin never retains or returns its arguments
	script  *funcFile // script file run in the caller's workspace
	scalar  *scalarFn // builtin's real double scalar form, if any
}

// closure is the payload of an anonymous function handle.
type closure struct {
	params   []*ast.Param
	body     ast.Expr
	captured map[string]value.Value
	file     *funcFile
	varargin bool

	// Built on the first call (see layout): the variable layout of a call,
	// the slots of the parameters (-1 if ignored), and the captured values
	// with their slots.
	lay        *layout
	paramSlots []int
	capSlots   []int
	capVals    []value.Value
}

// layout returns the variable layout of the closure's calls: its
// parameters, the captured variables and the other names of its body.
func (cl *closure) layout() *layout {
	if cl.lay != nil {
		return cl.lay
	}
	l := newLayout(len(cl.params) + len(cl.captured) + 4)
	cl.paramSlots = make([]int, len(cl.params))
	for i, p := range cl.params {
		cl.paramSlots[i] = -1
		if !p.Ignored {
			cl.paramSlots[i] = l.add(p.Name)
		}
	}
	names := make([]string, 0, len(cl.captured))
	for k := range cl.captured {
		names = append(names, k)
	}
	sort.Strings(names) // a deterministic layout
	for _, k := range names {
		cl.capSlots = append(cl.capSlots, l.add(k))
		cl.capVals = append(cl.capVals, cl.captured[k])
	}
	ast.Inspect(cl.body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			l.add(id.Name)
		}
		return true
	})
	cl.lay = l
	return l
}

// lookupFunc resolves a function name from the current scope: function of
// the running file, command-line function, load path, built-in.
func (in *Interp) lookupFunc(name string) (funcRef, bool) {
	in.resolveErr = nil
	// Lookups are cached per (file, name) while the function tables and
	// the resolver are unchanged: a loop calling mod(...) would otherwise
	// search four maps and the load path on every pass.
	rgen, cacheable := in.resolverGen()
	if !cacheable {
		return in.lookupFuncSlow(name)
	}
	if in.lookupCache == nil || in.cacheGen != in.funcGen || in.cacheRGen != rgen {
		in.lookupCache = make(map[lookupKey]funcRef)
		in.cacheGen, in.cacheRGen = in.funcGen, rgen
	}
	key := lookupKey{file: in.cur.file, name: name}
	if ref, ok := in.lookupCache[key]; ok {
		return ref, true
	}
	ref, ok := in.lookupFuncSlow(name)
	if ok && in.cacheGen == in.funcGen {
		in.lookupCache[key] = ref
	}
	return ref, ok
}

// resolverGen returns the resolver's generation, and whether lookups may be
// cached at all (not with a resolver that reports no generation).
func (in *Interp) resolverGen() (uint64, bool) {
	if in.resolver == nil {
		return 0, true
	}
	if in.resolverG == nil {
		return 0, false
	}
	return in.resolverG.Generation(), true
}

// identLookup is what a call site remembers about its last lookup (see
// lookupFuncAt): valid for one interpreter, function-table generation,
// resolver generation and calling file.
type identLookup struct {
	in   *Interp
	gen  uint64
	rgen uint64
	file *funcFile
	ref  funcRef
}

// lookupFuncAt is lookupFunc for the identifier of a call site, cached on
// the AST node itself so a call in a loop needs no map lookup at all
// (string hashing is slow under wasm).
func (in *Interp) lookupFuncAt(id *ast.Ident) (funcRef, bool) {
	rgen, cacheable := in.resolverGen()
	if cacheable {
		if c, ok := id.EvalCache().(*identLookup); ok && c.in == in && c.gen == in.funcGen && c.rgen == rgen && c.file == in.cur.file {
			in.resolveErr = nil
			return c.ref, true
		}
	}
	ref, ok := in.lookupFunc(id.Name)
	if ok && cacheable {
		id.SetEvalCache(&identLookup{in: in, gen: in.funcGen, rgen: rgen, file: in.cur.file, ref: ref})
	}
	return ref, ok
}

// lookupKey identifies a function lookup: the same name can mean a
// subfunction in one file and something else in another.
type lookupKey struct {
	file *funcFile
	name string
}

// lookupFuncSlow is the uncached lookup behind lookupFunc.
func (in *Interp) lookupFuncSlow(name string) (funcRef, bool) {
	if ff := in.cur.file; ff != nil {
		if fn, ok := ff.funcs[name]; ok {
			return funcRef{name: name, user: fn}, true
		}
	}
	if fn, ok := in.userFuncs[name]; ok {
		return funcRef{name: name, user: fn}, true
	}
	if in.resolver != nil {
		caller := ""
		if in.cur.file != nil {
			caller = in.cur.file.name
		}
		var f *ast.File
		var ok bool
		if re, isErr := in.resolver.(ResolverErr); isErr {
			var err error
			f, ok, err = re.ResolveFunctionErr(name, caller)
			if err != nil {
				in.resolveErr = AsError(err)
				return funcRef{}, false
			}
		} else {
			f, ok = in.resolver.ResolveFunction(name, caller)
		}
		if ok && f != nil {
			ff := in.fileFor(f)
			if ff.main != nil {
				return funcRef{name: name, user: ff.main}, true
			}
			return funcRef{name: name, script: ff}, true
		}
	}
	if b, ok := in.builtins[name]; ok {
		return funcRef{name: name, builtin: b, pure: in.pure[name], scalar: in.scalarFns[name]}, true
	}
	return funcRef{}, false
}

// scalarFn is the form of a built-in on real double scalars (see
// SetScalarFunc1).
type scalarFn struct {
	f1 func(x float64) (float64, bool)
	f2 func(x, y float64) (float64, bool)
}

// SetScalarFunc1 gives the built-in name a form for one real double
// scalar argument: f returns the double scalar the built-in would return,
// or ok == false when the built-in must run (for example when the result
// would be complex). Compiled code then calls f without allocating
// anything. f must compute exactly what the built-in computes.
func (in *Interp) SetScalarFunc1(name string, f func(x float64) (float64, bool)) {
	in.setScalarFn(name, func(s *scalarFn) { s.f1 = f })
}

// SetScalarFunc2 is SetScalarFunc1 for two real double scalar arguments.
func (in *Interp) SetScalarFunc2(name string, f func(x, y float64) (float64, bool)) {
	in.setScalarFn(name, func(s *scalarFn) { s.f2 = f })
}

func (in *Interp) setScalarFn(name string, set func(*scalarFn)) {
	if in.scalarFns == nil {
		in.scalarFns = make(map[string]*scalarFn)
	}
	s := in.scalarFns[name]
	if s == nil {
		s = &scalarFn{}
		in.scalarFns[name] = s
	}
	set(s)
	in.funcGen++
}

// MarkNonRetaining declares that the named built-ins never keep a
// reference to their arguments beyond the call and never return an
// argument (or a container holding one) as a result. The interpreter then
// passes variables to them without marking them shared, which keeps loops
// such as "x(numel(x)+1) = v" linear and lets scalar loops reuse their
// variables. A result that is one of the arguments is marked shared after
// the call, so returning an argument is safe; keeping one (in a container
// that is returned, or anywhere else) is not. Inspection functions
// (numel, size, isempty, ...) and element-wise math qualify.
func (in *Interp) MarkNonRetaining(names ...string) {
	if in.pure == nil {
		in.pure = make(map[string]bool)
	}
	for _, n := range names {
		in.pure[n] = true
	}
	in.funcGen++
}

// fileFor returns (building and caching it) the function table of a file
// supplied by the resolver.
func (in *Interp) fileFor(f *ast.File) *funcFile {
	if ff, ok := in.fileCache[f]; ok {
		return ff
	}
	ff := buildFuncFile(f)
	in.fileCache[f] = ff
	return ff
}

// buildFuncFile collects the functions of a file. When the file starts
// with a function definition it is a function file: the first function is
// its main function. Otherwise it is a script file.
func buildFuncFile(f *ast.File) *funcFile {
	ff := &funcFile{name: f.Name, funcs: make(map[string]*Function), ast: f}
	for _, d := range f.Functions {
		fn := newFunction(d, ff)
		if _, dup := ff.funcs[d.Name]; !dup {
			ff.funcs[d.Name] = fn
		}
		ff.addNested(d.Body)
	}
	if isFunctionFile(f) {
		ff.main = ff.funcs[f.Functions[0].Name]
	}
	return ff
}

// isFunctionFile reports whether the first statement of the file is a
// function definition.
func isFunctionFile(f *ast.File) bool {
	if len(f.Body) == 0 || len(f.Functions) == 0 {
		return false
	}
	_, ok := f.Body[0].(*ast.FunctionDef)
	return ok
}

// astBytesPerSourceByte is the memory the syntax tree of a source text is
// charged with, per byte of source.
const astBytesPerSourceByte = 24

// parse parses source for evaluation in the current scope.
func (in *Interp) parse(name, src string) (*ast.File, error) {
	// Command syntax is decided while parsing. The variables of the
	// workspace count only for code typed at the prompt; in an eval string
	// (or a file) run from a script or function only the variables the
	// text itself assigns are known, as in Octave, which reports a
	// variable used in command syntax when the statement runs.
	if int64(len(src)) > value.MaxAllocBytes()/astBytesPerSourceByte {
		return nil, outOfMemory()
	}
	if in.memOn {
		if err := in.budget.Charge(int64(len(src)) * astBytesPerSourceByte); err != nil {
			return nil, outOfMemory()
		}
	}
	var known []string
	if in.atPrompt() {
		known = in.cur.names()
	}
	f, errs := parser.ParseWithOptions(name, []byte(src), parser.Options{KnownVars: known})
	if len(errs) > 0 {
		return nil, &Error{Identifier: "Octave:parse-error", Message: parseErrorMessage(src, errs[0])}
	}
	return f, nil
}

// parseErrorMessage renders a parse error the way Octave reports it:
//
//	syntax error
//
//	>>> x = [1 2
//	           ^
//
// with the offending source line and a caret under the last character of
// the token the parser could not accept. A few errors have their own
// first line instead of "syntax error".
func parseErrorMessage(src string, e *parser.Error) string {
	msg := "syntax error"
	if strings.HasPrefix(e.Msg, "invalid constant left hand side") ||
		strings.HasPrefix(e.Msg, "invalid use of") || e.Msg == "invalid parameter list" {
		msg = e.Msg
	}
	pos := e.Span.Start
	if !pos.IsValid() {
		return msg
	}
	lines := strings.Split(src, "\n")
	if pos.Line < 1 || pos.Line > len(lines) {
		return msg
	}
	line := strings.TrimRight(lines[pos.Line-1], "\r")
	if strings.HasPrefix(e.Msg, "expression too long") || e.Msg == "nesting too deep" {
		// The limits of the parser: the offending line is as long as
		// the limit is high, so it is not echoed.
		return fmt.Sprintf("parse error near line %d: %s", pos.Line, e.Msg)
	}
	col := pos.Col
	if end := e.Span.End; end.IsValid() && end.Line == pos.Line && end.Col > pos.Col {
		col = end.Col - 1 // last character of the token
	}
	switch {
	case strings.Contains(e.Msg, "unterminated"):
		col = len(line) + 1
	case col > len(line):
		col = len(line) // end of input: the last character
	}
	if col < 1 {
		col = 1
	}
	return msg + "\n\n>>> " + line + "\n" + strings.Repeat(" ", 3+col) + "^"
}

// DefineFunctions parses src and adds its functions to the function table
// without executing any statements. If src starts with a function
// definition it is treated as a function file: the first function becomes
// callable by its name and the remaining functions are its private
// subfunctions. Otherwise (a script file such as one starting with "1;")
// every function in it becomes a command-line function.
func (in *Interp) DefineFunctions(name, src string) error {
	f, err := in.parse(name, src)
	if err != nil {
		return err
	}
	if len(f.Functions) == 0 {
		return nil
	}
	ff := buildFuncFile(f)
	if ff.main != nil {
		in.userFuncs[ff.main.Def.Name] = ff.main
		in.funcGen++
		return nil
	}
	for _, d := range f.Functions {
		in.defineCommandLine(d, f.Name)
	}
	return nil
}

// defineCommandLine installs a function defined by a script as a
// command-line function (visible everywhere), together with its nested
// functions.
func (in *Interp) defineCommandLine(d *ast.FunctionDef, srcName string) {
	fn := newFunction(d, nil)
	fn.srcName = srcName
	in.userFuncs[d.Name] = fn
	in.funcGen++
	in.budget.Add(funcBytes(d))
	for _, s := range d.Body {
		if nd, ok := s.(*ast.FunctionDef); ok {
			in.defineCommandLine(nd, srcName)
		}
	}
}

// ----- host entry points -----

// guard runs f as a host entry: it installs ctx, resets the per-call
// counters and converts panics into errors. Nested entries (a built-in
// calling back into the interpreter) just run f.
func (in *Interp) guard(ctx context.Context, f func() error) (err error) {
	if in.depth > 0 {
		// A nested entry (eval, evalc, feval, cellfun, ... calling back)
		// counts towards the call depth, so that recursion through
		// built-ins is bounded like recursion through functions.
		if in.hostNest+len(in.frames) > in.maxDepth() {
			return &Error{Identifier: "Octave:recursion-depth",
				Message: "max_recursion_depth exceeded"}
		}
		in.hostNest++
		err := f()
		in.hostNest--
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cerr := ctx.Err(); cerr != nil {
		// Nothing runs under a context that is already done.
		return in.cancelErr(cerr)
	}
	in.depth++
	in.ctx = clockctx.With(ctx)
	in.steps = 0
	in.outBytes = 0
	in.outTripped = false
	in.hostNest, in.nest = 0, 0
	// The budget is entered even without a memory limit: it is also the
	// channel through which package value polls for cancellation.
	in.budget.Limit = in.limits.MaxBytes
	in.budget.SetTemp(0)
	in.recountNodes = 0 // the first recount of an evaluation is never throttled
	in.budget.Recount = in.recountThrottled
	in.budget.Poll = in.poll
	in.memOn = true
	in.budget.Enter()
	defer func() {
		in.budget.Leave()
		in.memOn = false
	}()
	baseFrames := len(in.frames)
	savedCur := in.cur
	savedScripts, savedFreeze, savedPos := len(savedCur.scripts), savedCur.freeze, savedCur.pos
	defer func() {
		if r := recover(); r != nil {
			if e, ok := allocError(r); ok {
				err = e
			} else {
				err = &Error{Message: fmt.Sprintf("internal error: %v", r), fatal: true, cause: ErrInternal}
			}
		}
		in.depth--
		in.hostNest, in.nest, in.topLine = 0, 0, 0
		in.frames = in.frames[:baseFrames]
		in.cur = savedCur
		in.ends = in.ends[:0]
		in.ctx = context.Background()
		if err != nil {
			e := AsError(err)
			if e.Stack == nil {
				e.Stack = in.captureStack()
			}
			err = e
		}
		savedCur.scripts = savedCur.scripts[:savedScripts]
		savedCur.freeze, savedCur.pos = savedFreeze, savedPos
	}()
	return f()
}

// EvalString parses and runs src in the base workspace. name is used in
// messages and error stacks: the top-level frame of an error's Stack
// carries it as File, and when it ends in ".m" the source is a script
// file whose name ("foo" for "dir/foo.m") appears in Octave's "called
// from" traces of warnings and uncaught errors. Functions defined by src
// become command-line functions. The returned error is nil or an *Error;
// the caller decides how to print it (Error() gives "error: <message>",
// Report() adds the trace).
//
// When called from inside a built-in, src runs in the scope of the
// function that called the built-in and under the context of the running
// evaluation. With a name ending in ".m" it runs as a script file (run,
// source); with any other name it is an eval string, whose statements are
// attributed to the statement that called the built-in.
func (in *Interp) EvalString(ctx context.Context, name, src string) error {
	return in.guard(ctx, func() error {
		f, err := in.parse(name, src)
		if err != nil {
			return err
		}
		return in.runSource(f)
	})
}

// EvalFile runs an already parsed file like EvalString does; f.Name plays
// the role of EvalString's name.
func (in *Interp) EvalFile(ctx context.Context, f *ast.File) error {
	return in.guard(ctx, func() error { return in.runSource(f) })
}

// runSource runs host-supplied source in the current scope: as its own
// source unit at the outermost entry or when it is a script file, as an
// eval string otherwise.
func (in *Interp) runSource(f *ast.File) error {
	fr := in.cur
	outermost := fr == in.frames[0] && len(fr.scripts) == 0
	if !outermost && scriptName(f.Name) == "" {
		fr.freeze++
		defer func() { fr.freeze-- }()
		return in.execFile(f)
	}
	in.topUnit = outermost && in.depth == 1 && in.hostNest == 0
	return in.runUnit(scriptCtx{file: f.Name}, f)
}

// runUnit runs a file as a source unit of the current frame (see
// frame.scripts), with its own line numbers in traces.
func (in *Interp) runUnit(sc scriptCtx, f *ast.File) error {
	fr := in.cur
	n, frozen := len(fr.scripts), fr.freeze
	sc.callPos = fr.pos
	sc.help = leadingHelp(f)
	fr.scripts = append(fr.scripts, sc)
	fr.freeze = 0
	err := in.execFile(f)
	if err != nil {
		// Capture the stack while the unit is still on it.
		err = in.decorate(err)
	}
	fr.scripts = fr.scripts[:n]
	fr.freeze, fr.pos = frozen, sc.callPos
	return err
}

// EvalValues parses src, which must be a single expression, evaluates it
// in the current scope and returns its values without displaying them or
// setting ans. It backs eval-with-outputs and str2func.
func (in *Interp) EvalValues(ctx context.Context, src string, nargout int) (vals []value.Value, err error) {
	err = in.guard(ctx, func() error {
		f, perr := in.parse("", src)
		if perr != nil {
			return perr
		}
		if len(f.Body) != 1 {
			return Errorf("", "eval: expected a single expression")
		}
		if as, ok := f.Body[0].(*ast.AssignStmt); ok {
			// The value of an assignment is the assigned value.
			v, e := in.execAssign(as.LHS, as.Bracketed, as.Op, as.RHS, false)
			if e != nil {
				return e
			}
			vals = []value.Value{value.Share(v)}
			return nil
		}
		es, ok := f.Body[0].(*ast.ExprStmt)
		if !ok {
			return Errorf("", "eval: expected an expression")
		}
		var e error
		vals, e = in.evalMulti(es.X, nargout)
		return e
	})
	return vals, err
}

// CallFunction calls fn, a function handle or a char array naming a
// function, with the given arguments and returns up to max(nargout, 1)
// values. Built-ins such as feval and cellfun use it to call back into the
// interpreter (pass c.Interp.Context()).
func (in *Interp) CallFunction(ctx context.Context, fn value.Value, args []value.Value, nargout int) (out []value.Value, err error) {
	shareArgs(args)
	err = in.guard(ctx, func() error {
		// One step per call, so that cellfun/arrayfun/feval loops over
		// built-in handles are bounded by MaxSteps too.
		if e := in.step(); e != nil {
			return e
		}
		var e error
		switch f := fn.(type) {
		case *value.FuncHandle:
			out, e = in.callHandle(f, args, nargout, nil)
		default:
			if value.IsString(fn) {
				name, _ := value.StringValue(fn)
				out, e = in.callName(name, args, nargout)
			} else {
				e = Errorf("", "feval: first argument must be a string, inline function, or a function handle")
			}
		}
		return e
	})
	return out, err
}

// shareArgs marks shared the arguments given to CallFunction and
// CallByName: they belong to the caller (the host, or a built-in such as
// cellfun passing elements of a cell), so the called function must not
// modify or reuse them in place.
func shareArgs(args []value.Value) {
	for _, a := range args {
		if a != nil {
			value.Share(a)
		}
	}
}

// CallByName calls the named function (resolved from the current scope).
func (in *Interp) CallByName(ctx context.Context, name string, args []value.Value, nargout int) (out []value.Value, err error) {
	shareArgs(args)
	err = in.guard(ctx, func() error {
		var e error
		out, e = in.callName(name, args, nargout)
		return e
	})
	return out, err
}

// CaptureOutput runs f with the output writers redirected into a buffer
// and returns what was printed (evalc).
func (in *Interp) CaptureOutput(f func() error) (string, error) {
	var sb strings.Builder
	savedOut, savedErr := in.out.w, in.errOut
	in.out.w = &sb
	in.errOut = nil
	defer func() { in.out.w, in.errOut = savedOut, savedErr }()
	err := f()
	return sb.String(), err
}

// ----- calls -----

func (in *Interp) callName(name string, args []value.Value, nargout int) ([]value.Value, error) {
	ref, ok := in.lookupFunc(name)
	if !ok {
		return nil, in.undefinedName(name)
	}
	return in.call(ref, args, nargout, nil)
}

// call invokes a resolved function. ignored flags outputs the caller
// discards with ~ (may be nil).
func (in *Interp) call(ref funcRef, args []value.Value, nargout int, ignored []bool) ([]value.Value, error) {
	switch {
	case ref.builtin != nil:
		return in.callBuiltin(ref, args, nargout, nil)
	case ref.user != nil:
		return in.callUser(ref.user, args, nargout, ignored)
	case ref.script != nil:
		if len(args) > 0 {
			return nil, Errorf("", "invalid use of script %s in index expression", ref.name)
		}
		return nil, in.runUnit(scriptCtx{name: ref.name, file: ref.script.name}, ref.script.ast)
	}
	return nil, undefinedErr(ref.name)
}

// callBuiltin invokes a built-in; exprs are the argument expressions when
// they correspond one to one to args (nil otherwise).
func (in *Interp) callBuiltin(ref funcRef, args []value.Value, nargout int, exprs []ast.Expr) (out []value.Value, err error) {
	st := in.saveState()
	var sc memScope
	if in.memOn {
		sc = in.memEnter(nil)
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := allocError(r)
			if !ok {
				panic(r)
			}
			in.restoreState(st)
			out, err = nil, e
		}
	}()
	out, err = ref.builtin(&Call{Interp: in, Name: ref.name, Args: args, Nargout: nargout, argExprs: exprs})
	if err != nil {
		if in.memOn {
			in.memLeave(sc, nil)
		}
		return nil, AsError(err)
	}
	if n := max(nargout, 1); len(out) > n {
		out = out[:n]
	}
	if ref.pure {
		shareReturnedArgs(out, args)
	}
	if in.memOn {
		if err := in.memLeaveBuiltin(sc, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// shareReturnedArgs marks shared any result of a non-retaining built-in
// that is one of its (unshared) arguments, such as real(x) of a real x:
// the variable and the result then both refer to it, so neither may be
// modified in place.
func shareReturnedArgs(out, args []value.Value) {
	for _, o := range out {
		oa, ok := o.(*value.Array)
		if !ok {
			continue
		}
		for _, a := range args {
			if aa, ok := a.(*value.Array); ok && aa == oa {
				value.Share(oa)
				break
			}
		}
	}
}

func (in *Interp) maxDepth() int {
	d := in.limits.MaxCallDepth
	if d <= 0 {
		d = DefaultMaxCallDepth
	}
	if d > 20000 {
		d = 20000 // keep the Go stack bounded
	}
	return d
}

func (in *Interp) pushFrame(f *frame) error {
	if len(in.frames) > in.maxDepth() {
		return &Error{Identifier: "Octave:recursion-depth",
			Message: "max_recursion_depth exceeded"}
	}
	// Function calls are frequent; checking the context (a clock reading,
	// a host call under wasm) on one call in 32 is prompt enough.
	if in.pushes++; in.pushes&31 == 0 {
		if err := in.ctx.Err(); err != nil {
			return in.cancelErr(err)
		}
	}
	in.frames = append(in.frames, f)
	in.cur = f
	return nil
}

func (in *Interp) popFrame() {
	n := len(in.frames) - 1
	in.frames[n] = nil
	in.frames = in.frames[:n]
	in.cur = in.frames[n-1]
}

// callUser runs a function written in Octave code.
func (in *Interp) callUser(fn *Function, args []value.Value, nargout int, ignored []bool) ([]value.Value, error) {
	return in.callUserInto(fn, args, nargout, ignored, nil)
}

// callUser1 is callUser for one output, returned directly (nil when the
// call leaves it undefined).
func (in *Interp) callUser1(fn *Function, args []value.Value, ignored []bool) (value.Value, error) {
	def := fn.Def
	if fn.varargout && len(def.Outputs) == 1 {
		// Only varargout: collectOutputs checks it is a cell.
		out, err := in.callUserInto(fn, args, 1, ignored, nil)
		if err != nil || len(out) != 1 {
			return nil, err
		}
		return out[0], nil
	}
	f, sc, err := in.runUser(fn, args, 1, ignored)
	if err != nil {
		return nil, err
	}
	// collectOutputs for one output.
	var v value.Value
	if len(def.Outputs) > 0 {
		if f.links == nil {
			v = f.at(fn.outSlots[0])
		} else {
			name := def.Outputs[0].Name
			if x, ok := f.get(name); ok {
				if _, linked := f.links[name]; linked {
					value.Share(x)
				}
				v = x
			}
		}
	}
	var ob [1]value.Value
	n := 0
	if v != nil {
		ob[0], n = v, 1
	}
	in.finishUser(f, sc, ob[:n])
	return v, nil
}

// callUserInto is callUser appending the outputs to dst (allocating when
// dst is nil), so a caller can collect them in a buffer of its own.
func (in *Interp) callUserInto(fn *Function, args []value.Value, nargout int, ignored []bool, dst []value.Value) ([]value.Value, error) {
	f, sc, err := in.runUser(fn, args, nargout, ignored)
	if err != nil {
		return nil, err
	}
	out, err := in.collectOutputs(fn, f, nargout, ignored, dst)
	in.finishUser(f, sc, out)
	return out, err
}

// finishUser ends a call that runUser completed.
func (in *Interp) finishUser(f *frame, sc memScope, out []value.Value) {
	in.popFrame()
	in.keepScalars(f, out)
	in.recycleFrame(f)
	if in.memOn {
		in.memLeave(sc, out)
	}
}

// runUser starts a call of fn and runs its body, leaving the frame for
// the caller to collect the outputs from and finishUser to end; on an
// error the call is already ended.
func (in *Interp) runUser(fn *Function, args []value.Value, nargout int, ignored []bool) (*frame, memScope, error) {
	def := fn.Def
	if len(args) > len(def.Params) && !fn.varargin {
		return nil, memScope{}, Errorf("Octave:invalid-fun-call", "%s: function called with too many inputs", def.Name)
	}
	if nargout > len(def.Outputs) && !fn.varargout {
		return nil, memScope{}, Errorf("Octave:invalid-fun-call", "%s: function called with too many outputs", def.Name)
	}
	f := in.takeFrame(fn, fn.file)
	f.nargin, f.nargout, f.ignored = len(args), nargout, ignored
	np := len(def.Params)
	if fn.varargin {
		np--
	}
	for i := 0; i < np && i < len(args); i++ {
		if k := fn.paramSlots[i]; k >= 0 {
			f.slots[k] = args[i]
		}
	}
	if fn.varargin {
		var rest []value.Value
		if len(args) > np {
			rest = args[np:]
		}
		f.slots[fn.paramSlots[np]] = value.CellRow(rest...)
	}
	if err := in.pushFrame(f); err != nil {
		return nil, memScope{}, err
	}
	var sc memScope
	if in.memOn {
		sc = in.memEnter(args)
	}
	savedEnds := in.ends
	in.ends = nil
	var err error
	if fi := fn.bodyInfo(); fi.hoist {
		// One guard for the whole body (see hoistGuard).
		_, err = in.hoistGuard(func() (ctrl, error) { return in.runBlock(fi.body) })
	} else {
		_, err = in.execBlock(def.Body)
	}
	in.ends = savedEnds
	if err != nil {
		in.finishUser(f, sc, nil)
		return nil, sc, err
	}
	return f, sc, nil
}

// maxFramePool bounds the frames kept for reuse; maxPooledVars keeps a
// frame whose variable map grew large from being kept.
const (
	maxFramePool  = 64
	maxPooledVars = 256
)

// takeFrame is newFrame for a function call, reusing a frame (and the
// buckets of its variable map) released by an earlier call: recursive and
// looping calls otherwise allocate a map per call.
func (in *Interp) takeFrame(fn *Function, file *funcFile) *frame {
	n := len(in.framePool)
	if n == 0 {
		return newFrame(fn, file)
	}
	f := in.framePool[n-1]
	in.framePool[n-1] = nil
	in.framePool = in.framePool[:n-1]
	f.fn, f.file = fn, file
	f.name = fn.Def.Name
	f.lay = fn.layout()
	if k := len(f.lay.names); k <= cap(f.slots) {
		f.slots = f.slots[:k] // cleared by recycleFrame
	} else {
		f.slots = make([]value.Value, k)
	}
	return f
}

// recycleFrame releases the frame of a finished call. Nothing refers to a
// popped call frame (outputs were copied out of it, closures capture
// values, error traces copy names and positions), so it is cleared and
// kept for takeFrame.
// maxScalarPool bounds the free scalars kept (see keepScalars).
const maxScalarPool = 256

// keepScalars moves the scalars of an ended call that only its frame
// refers to into the interpreter's free list, for compiled code to reuse
// (newScalar) instead of allocating: a real double scalar not marked
// shared has a single holder, here the frame's slot, unless the call is
// returning it (out), since outputs are handed over without the mark.
func (in *Interp) keepScalars(f *frame, out []value.Value) {
	if compileOff {
		return
	}
	for _, v := range f.slots {
		if v == nil || len(in.scalarPool) >= maxScalarPool || !value.OwnedScalarF64(v) {
			continue
		}
		returned := false
		for _, o := range out {
			if o == v {
				returned = true
				break
			}
		}
		if !returned {
			in.scalarPool = append(in.scalarPool, v)
		}
	}
}

// freeScalar puts v, an unshared scalar no one refers to any more, on
// the free list.
func (in *Interp) freeScalar(v value.Value) {
	if len(in.scalarPool) < maxScalarPool {
		in.scalarPool = append(in.scalarPool, v)
	}
}

// newScalar returns a real double scalar x of its caller's own, reusing a
// free one when there is one.
func (in *Interp) newScalar(x float64) value.Value {
	if n := len(in.scalarPool); n > 0 {
		v := in.scalarPool[n-1]
		in.scalarPool[n-1] = nil
		in.scalarPool = in.scalarPool[:n-1]
		if value.SetScalarF64(v, x) {
			return v
		}
	}
	return value.Scalar(x)
}

func (in *Interp) recycleFrame(f *frame) {
	if len(in.framePool) >= maxFramePool || cap(f.slots) > maxPooledVars {
		return
	}
	slots, scripts := f.slots[:cap(f.slots)], f.scripts
	clear(slots)
	clear(scripts)
	*f = frame{slots: slots[:0], scripts: scripts[:0]}
	in.framePool = append(in.framePool, f)
}

// collectOutputs gathers the return values of a finished call. An output
// the function left undefined is nil in the list (trailing ones are
// dropped); the caller reports it where a value is needed.
func (in *Interp) collectOutputs(fn *Function, f *frame, nargout int, ignored []bool, dst []value.Value) ([]value.Value, error) {
	def := fn.Def
	want := max(nargout, 1)
	if len(def.Outputs) == 0 {
		return nil, nil
	}
	out := dst
	if out == nil {
		out = make([]value.Value, 0, want)
	}
	nfixed := len(def.Outputs)
	if fn.varargout {
		nfixed--
	}
	for i := 0; i < nfixed && i < want; i++ {
		if f.links == nil {
			out = append(out, f.at(fn.outSlots[i]))
			continue
		}
		name := def.Outputs[i].Name
		v, ok := f.get(name)
		if !ok {
			out = append(out, nil)
			continue
		}
		if _, linked := f.links[name]; linked {
			value.Share(v)
		}
		out = append(out, v)
	}
	if fn.varargout && want > nfixed {
		v, ok := f.get("varargout")
		var elems []value.Value
		if ok {
			c, isCell := v.(*value.Cell)
			if !isCell {
				return nil, Errorf("", "varargout must be a cell array object")
			}
			elems = c.Elems()
		}
		for i := nfixed; i < want && i-nfixed < len(elems); i++ {
			out = append(out, elems[i-nfixed])
		}
	}
	for len(out) > 0 && out[len(out)-1] == nil {
		out = out[:len(out)-1]
	}
	return out, nil
}

// callHandle calls a function handle value.
func (in *Interp) callHandle(fh *value.FuncHandle, args []value.Value, nargout int, ignored []bool) ([]value.Value, error) {
	switch impl := fh.Impl.(type) {
	case *closure:
		return in.callClosure(impl, args, nargout)
	case *Function:
		return in.callUser(impl, args, nargout, ignored)
	}
	if fh.Name == "" {
		return nil, Errorf("", "invalid function handle")
	}
	ref, ok := in.lookupFunc(fh.Name)
	if !ok {
		if e := in.takeResolveErr(); e != nil {
			return nil, e
		}
		return nil, Errorf(value.IDUndefined, "invalid function handle, unable to find function for @%s", fh.Name)
	}
	return in.call(ref, args, nargout, ignored)
}

func (in *Interp) callClosure(cl *closure, args []value.Value, nargout int) ([]value.Value, error) {
	np := len(cl.params)
	if cl.varargin {
		np--
	}
	if len(args) > np && !cl.varargin {
		return nil, Errorf("Octave:invalid-fun-call", "@<anonymous>: function called with too many inputs")
	}
	lay := cl.layout()
	f := &frame{lay: lay, slots: make([]value.Value, len(lay.names)),
		file: cl.file, isAnon: true, name: "@<anonymous>"}
	f.nargin, f.nargout = len(args), nargout
	for i, v := range cl.capVals {
		f.slots[cl.capSlots[i]] = v
	}
	for i := 0; i < np && i < len(args); i++ {
		if k := cl.paramSlots[i]; k >= 0 {
			f.slots[k] = args[i]
		}
	}
	if cl.varargin {
		var rest []value.Value
		if len(args) > np {
			rest = args[np:]
		}
		f.slots[cl.paramSlots[np]] = value.CellRow(rest...)
	}
	if err := in.pushFrame(f); err != nil {
		return nil, err
	}
	// Octave reports the position of the body expression for the frame of
	// an anonymous function.
	if p := cl.body.Span().Start; p.IsValid() {
		f.pos = p
	} else if len(in.frames) >= 2 {
		f.pos = in.frames[len(in.frames)-2].pos
	}
	// A call of an anonymous function counts as a step: its body is an
	// expression, so no statement would account for it otherwise.
	if err := in.step(); err != nil {
		in.popFrame()
		return nil, err
	}
	var sc memScope
	if in.memOn {
		sc = in.memEnter(args)
	}
	savedEnds := in.ends
	in.ends = nil
	out, err := in.evalMulti(cl.body, nargout)
	in.ends = savedEnds
	in.popFrame()
	if err != nil {
		if in.memOn {
			in.memLeave(sc, nil)
		}
		return nil, in.decorate(err)
	}
	if n := max(nargout, 1); len(out) > n {
		out = out[:n]
	}
	if in.memOn {
		in.memLeave(sc, out)
	}
	return out, nil
}

// captureStack snapshots the call stack, innermost frame first.
func (in *Interp) captureStack() []Frame {
	st := make([]Frame, 0, len(in.frames))
	for i := len(in.frames) - 1; i >= 0; i-- {
		f := in.frames[i]
		pos := f.pos
		for k := len(f.scripts) - 1; k >= 0; k-- {
			sc := f.scripts[k]
			st = append(st, Frame{Name: sc.name, File: sc.file, Line: pos.Line, Column: pos.Col})
			pos = sc.callPos
		}
		if len(f.scripts) > 0 && f.fn == nil && !f.isAnon {
			continue // the base workspace is represented by its source units
		}
		fr := Frame{Name: f.name, Line: pos.Line, Column: pos.Col}
		switch {
		case f.file != nil:
			fr.File = f.file.name
		case f.fn != nil:
			fr.File = f.fn.srcName
		}
		st = append(st, fr)
	}
	return st
}

// registerIntrinsics installs the built-ins that are part of the calling
// convention itself.
func registerIntrinsics(in *Interp) {
	count := func(which string) Builtin {
		return func(c *Call) ([]value.Value, error) {
			if len(c.Args) == 1 {
				var fn *Function
				switch a := c.Args[0].(type) {
				case *value.FuncHandle:
					if cl, ok := a.Impl.(*closure); ok {
						if which == "nargout" {
							return []value.Value{value.Scalar(-1)}, nil
						}
						n := len(cl.params)
						if cl.varargin {
							n = -n
						}
						return []value.Value{value.Scalar(float64(n))}, nil
					}
					if f, ok := a.Impl.(*Function); ok {
						fn = f
					} else if ref, ok := c.Interp.lookupFunc(a.Name); ok {
						fn = ref.user
					}
				default:
					name, err := value.StringValue(c.Args[0])
					if err != nil {
						return nil, Errorf("", "%s: FCN must be a string or function handle", which)
					}
					ref, ok := c.Interp.lookupFunc(name)
					if !ok {
						return nil, Errorf("", "%s: invalid function name: %s", which, name)
					}
					fn = ref.user
				}
				if fn == nil {
					fname := ""
					switch a := c.Args[0].(type) {
					case *value.FuncHandle:
						fname = a.Name
					default:
						fname, _ = value.StringValue(c.Args[0])
					}
					if n, ok := libraryArity(fname, which); ok {
						return []value.Value{value.Scalar(float64(n))}, nil
					}
					what := "input"
					if which == "nargout" {
						what = "output"
					}
					return nil, Errorf("", "%s: number of %s arguments unavailable for built-in function objects", which, what)
				}
				n := len(fn.Def.Params)
				variadic := fn.varargin
				if which == "nargout" {
					n, variadic = len(fn.Def.Outputs), fn.varargout
				}
				if variadic {
					n = -n
				}
				return []value.Value{value.Scalar(float64(n))}, nil
			}
			if len(c.Args) > 1 {
				return nil, c.InvalidCall()
			}
			var n int
			var ok bool
			if which == "nargin" {
				n, ok = c.Interp.Nargin()
			} else {
				n, ok = c.Interp.Nargout()
			}
			if !ok {
				// At top level nargin is the number of command-line
				// arguments the interpreter was started with.
				if which == "nargin" && c.Interp.programArgs >= 0 {
					return []value.Value{value.Scalar(float64(c.Interp.programArgs))}, nil
				}
				return nil, undefinedErr(which)
			}
			return []value.Value{value.Scalar(float64(n))}, nil
		}
	}
	in.Register("nargin", count("nargin"))
	in.Register("nargout", count("nargout"))
}

// leadingHelp returns the help text of a source file: the text of the
// comment lines it starts with, without the comment characters, each line
// ending in a newline. It is "" when the file does not start with a
// comment.
func leadingHelp(f *ast.File) string {
	if f == nil || len(f.Comments) == 0 {
		return ""
	}
	first := f.Comments[0]
	if first.Sp.Start.Line != 1 || first.Block {
		return ""
	}
	if len(f.Body) > 0 {
		if p := f.Body[0].Span().Start; p.IsValid() && p.Line <= first.Sp.Start.Line {
			return ""
		}
	}
	var sb strings.Builder
	line := first.Sp.Start.Line
	for _, c := range f.Comments {
		if c.Block || c.Sp.Start.Line != line {
			break
		}
		sb.WriteString(strings.TrimLeft(c.Text, "%#"))
		sb.WriteByte('\n')
		line++
	}
	return sb.String()
}

// CallerHelp describes the code that is running for print_usage: the name
// of the running function (isFunc true) or script file, and its help text
// ("" when it has none, as for a function defined in a script or at the
// command line). name is "" for top-level code outside a script file.
func (in *Interp) CallerHelp() (name, help string, isFunc bool) {
	f := in.cur
	if f.fn != nil || f.isAnon {
		return f.name, "", true
	}
	if n := len(f.scripts); n > 0 {
		sc := f.scripts[n-1]
		name = sc.name
		if name == "" {
			name = scriptName(sc.file)
		}
		return name, sc.help, false
	}
	return "", "", false
}

// arity is the declared signature size of a library function that is
// written in Octave code in GNU Octave (and so answers nargin("name")),
// although it is a built-in here. Negative counts mean varargin/varargout.
type arity struct {
	nargin, nargout       int
	hasNargin, hasNargout bool
}

var (
	arityMu sync.RWMutex
	arities = map[string]arity{}
)

// SetNargin records what nargin("name") reports for a built-in that is a
// function file in GNU Octave (negative: the last parameter is varargin).
// For other built-ins nargin(name) is an error, as in Octave.
func SetNargin(name string, n int) {
	arityMu.Lock()
	a := arities[name]
	a.nargin, a.hasNargin = n, true
	arities[name] = a
	arityMu.Unlock()
}

// SetNargout is SetNargin for nargout("name").
func SetNargout(name string, n int) {
	arityMu.Lock()
	a := arities[name]
	a.nargout, a.hasNargout = n, true
	arities[name] = a
	arityMu.Unlock()
}

func libraryArity(name, which string) (int, bool) {
	arityMu.RLock()
	a, ok := arities[name]
	arityMu.RUnlock()
	if !ok {
		return 0, false
	}
	if which == "nargin" {
		return a.nargin, a.hasNargin
	}
	return a.nargout, a.hasNargout
}
