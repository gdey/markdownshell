package interp

import (
	"context"
	"fmt"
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
}

// closure is the payload of an anonymous function handle.
type closure struct {
	params   []*ast.Param
	body     ast.Expr
	captured map[string]value.Value
	file     *funcFile
	varargin bool
}

// lookupFunc resolves a function name from the current scope: function of
// the running file, command-line function, load path, built-in.
func (in *Interp) lookupFunc(name string) (funcRef, bool) {
	in.resolveErr = nil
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
		return funcRef{name: name, builtin: b, pure: in.pure[name]}, true
	}
	return funcRef{}, false
}

// MarkNonRetaining declares that the named built-ins never keep a
// reference to their arguments beyond the call and never return an
// argument (or a container holding one) as a result. The interpreter then
// passes variables to them without marking them shared, which keeps loops
// such as "x(numel(x)+1) = v" linear. Only pure inspection functions
// (numel, size, isempty, ...) should be marked.
func (in *Interp) MarkNonRetaining(names ...string) {
	if in.pure == nil {
		in.pure = make(map[string]bool)
	}
	for _, n := range names {
		in.pure[n] = true
	}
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
	in.ctx = ctx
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

// CallByName calls the named function (resolved from the current scope).
func (in *Interp) CallByName(ctx context.Context, name string, args []value.Value, nargout int) (out []value.Value, err error) {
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
	if in.memOn {
		if err := in.memLeaveBuiltin(sc, out); err != nil {
			return nil, err
		}
	}
	return out, nil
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
	if err := in.ctx.Err(); err != nil {
		return in.cancelErr(err)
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
	def := fn.Def
	if len(args) > len(def.Params) && !fn.varargin {
		return nil, Errorf("Octave:invalid-fun-call", "%s: function called with too many inputs", def.Name)
	}
	if nargout > len(def.Outputs) && !fn.varargout {
		return nil, Errorf("Octave:invalid-fun-call", "%s: function called with too many outputs", def.Name)
	}
	f := newFrame(fn, fn.file)
	f.nargin, f.nargout, f.ignored = len(args), nargout, ignored
	np := len(def.Params)
	if fn.varargin {
		np--
	}
	for i := 0; i < np && i < len(args); i++ {
		if p := def.Params[i]; !p.Ignored {
			f.vars[p.Name] = args[i]
		}
	}
	if fn.varargin {
		var rest []value.Value
		if len(args) > np {
			rest = args[np:]
		}
		f.vars["varargin"] = value.CellRow(rest...)
	}
	if err := in.pushFrame(f); err != nil {
		return nil, err
	}
	var sc memScope
	if in.memOn {
		sc = in.memEnter(args)
	}
	savedEnds := in.ends
	in.ends = nil
	_, err := in.execBlock(def.Body)
	in.ends = savedEnds
	if err != nil {
		in.popFrame()
		if in.memOn {
			in.memLeave(sc, nil)
		}
		return nil, err
	}
	out, err := in.collectOutputs(fn, f, nargout, ignored)
	in.popFrame()
	if in.memOn {
		in.memLeave(sc, out)
	}
	return out, err
}

// collectOutputs gathers the return values of a finished call. An output
// the function left undefined is nil in the list (trailing ones are
// dropped); the caller reports it where a value is needed.
func (in *Interp) collectOutputs(fn *Function, f *frame, nargout int, ignored []bool) ([]value.Value, error) {
	def := fn.Def
	want := max(nargout, 1)
	if len(def.Outputs) == 0 {
		return nil, nil
	}
	out := make([]value.Value, 0, want)
	nfixed := len(def.Outputs)
	if fn.varargout {
		nfixed--
	}
	for i := 0; i < nfixed && i < want; i++ {
		name := def.Outputs[i].Name
		v, ok := f.get(name)
		if !ok {
			out = append(out, nil)
			continue
		}
		if f.links != nil {
			if _, linked := f.links[name]; linked {
				value.Share(v)
			}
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
	f := &frame{vars: make(map[string]value.Value, len(cl.captured)+len(cl.params)),
		file: cl.file, isAnon: true, name: "@<anonymous>"}
	f.nargin, f.nargout = len(args), nargout
	for k, v := range cl.captured {
		f.vars[k] = v
	}
	for i := 0; i < np && i < len(args); i++ {
		if p := cl.params[i]; !p.Ignored {
			f.vars[p.Name] = args[i]
		}
	}
	if cl.varargin {
		var rest []value.Value
		if len(args) > np {
			rest = args[np:]
		}
		f.vars["varargin"] = value.CellRow(rest...)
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
