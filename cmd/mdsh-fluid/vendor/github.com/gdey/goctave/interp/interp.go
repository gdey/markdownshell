// Package interp is goctave's tree-walking evaluator: scopes, the call
// stack, the function table and the execution of every statement and
// expression of the Octave language.
//
// An [Interp] is not safe for concurrent use. The host creates one with
// [New], registers built-in functions ([Interp.Register]; package builtin
// registers the standard set), and runs source with [Interp.EvalString].
//
// # Output
//
// Everything a script prints goes to the writer set with
// [Interp.SetStdout]. Warnings go to the writer set with
// [Interp.SetStderr]; until SetStderr is called they go to the stdout
// writer, so the two streams interleave exactly as on a terminal.
//
// # Safety
//
// The core performs no file, network or process access. Evaluation can be
// bounded with [Limits] and cancelled through the context given to
// EvalString; a limit or cancellation error cannot be caught by the
// script's try/catch. Go panics caused by interpreter or built-in bugs are
// recovered at the EvalString boundary and returned as an "internal error".
package interp

import (
	"context"
	"io"
	"math/rand"
	"sort"
	"time"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/display"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

// Builtin is the signature of a built-in function. It receives the already
// evaluated arguments and returns the output values; it may return more
// values than Nargout asks for (the extra ones are dropped) and may return
// none when called as a statement.
type Builtin func(c *Call) ([]value.Value, error)

// Call carries one invocation of a built-in function.
type Call struct {
	// Interp is the interpreter making the call.
	Interp *Interp
	// Name is the name the function was called by.
	Name string
	// Args holds the evaluated arguments. Arguments must be treated as
	// immutable (see the ownership protocol in package value).
	Args []value.Value
	// Nargout is the number of requested outputs; 0 when the function is
	// called as a statement.
	Nargout int

	// argExprs are the argument expressions of a call written in source,
	// when they map one to one to Args.
	argExprs []ast.Expr
}

// ArgName returns the name of the variable passed as argument i
// (0-based) when the argument was written as a plain variable name in the
// calling source, and "" otherwise (as Octave's inputname does).
func (c *Call) ArgName(i int) string {
	if i < 0 || i >= len(c.argExprs) {
		return ""
	}
	if id, ok := c.argExprs[i].(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// Limits bounds an evaluation. A zero field means "unlimited", except
// MaxCallDepth whose zero value selects the default of 256.
type Limits struct {
	// MaxSteps is the maximum number of statements and loop iterations one
	// EvalString call may execute.
	MaxSteps int64
	// MaxCallDepth is the maximum depth of nested user-function calls.
	MaxCallDepth int
	// MaxOutputBytes is the maximum number of bytes one EvalString call may
	// write to the output writers.
	MaxOutputBytes int64
	// MaxBytes is the budget for live array, cell, struct and string
	// storage: the persistent workspace plus everything one EvalString
	// call allocates. 0 means unlimited (the hard per-allocation cap of
	// package value still applies).
	MaxBytes int64
	// MaxFigures is the maximum number of figures a script may have open;
	// 0 means unlimited. Enforced by the plotting built-ins.
	MaxFigures int
	// MaxPlotPoints is the maximum number of data points per figure;
	// 0 means unlimited. Enforced by the plotting built-ins.
	MaxPlotPoints int
}

// DefaultMaxCallDepth is the recursion limit used when
// Limits.MaxCallDepth is zero (Octave's max_recursion_depth).
const DefaultMaxCallDepth = 256

// Resolver finds functions that are neither built in nor defined by
// evaluated source, typically by looking for NAME.m on a load path.
type Resolver interface {
	// ResolveFunction returns the parsed file that defines the function
	// (or script) called name. callerFile is the Name of the ast.File the
	// calling function was defined in ("" at top level), so that an
	// implementation can honour private directories. The first function
	// of the returned file is the one called; the other functions of the
	// file are its subfunctions. A file without a leading function
	// definition is run as a script in the caller's workspace.
	//
	// The interpreter caches by *ast.File identity, so an implementation
	// should return the same *ast.File for the same unchanged file.
	ResolveFunction(name, callerFile string) (*ast.File, bool)
}

// ResolverErr is an optional extension of Resolver. When the installed
// resolver implements it, the interpreter calls ResolveFunctionErr instead
// of ResolveFunction; a non-nil error (for example a parse error in the
// file that defines the function) is reported to the script in place of
// "'NAME' undefined".
type ResolverErr interface {
	ResolveFunctionErr(name, callerFile string) (*ast.File, bool, error)
}

// ResolverGeneration is an optional interface of a Resolver whose answers
// change only when its Generation changes (a resolver that caches its
// directory listings, like package stdlib's). With it the interpreter
// caches function lookups, which matters in loops that call functions:
// without it every call asks the resolver again.
type ResolverGeneration interface {
	Generation() uint64
}

// Interp is an Octave interpreter instance.
type Interp struct {
	// funcGen counts changes of the function tables; lookupCache holds
	// lookups made at funcGen / cacheRGen (see lookupFunc).
	funcGen     uint64
	cacheGen    uint64
	cacheRGen   uint64
	lookupCache map[lookupKey]funcRef
	resolverG   ResolverGeneration // in.resolver as a ResolverGeneration, or nil

	out    *limitWriter
	errOut *limitWriter // nil: use out

	dispOpts display.Options
	plots    *plot.State

	rng     *rand.Rand
	rngSeed int64
	ticBase time.Time
	more    bool

	builtins  map[string]Builtin
	pure      map[string]bool
	userFuncs map[string]*Function // command-line functions
	resolver  Resolver
	// resolveErr is the error the resolver reported for the most recent
	// failed lookup (see ResolverErr); the next "undefined" error for that
	// lookup is replaced by it.
	resolveErr *Error
	fileCache  map[*ast.File]*funcFile

	globals     *store
	basePersist *store
	frames      []*frame // frames[0] is the base workspace
	framePool   []*frame // released call frames (see takeFrame)
	pushes      uint32   // function calls, to sample context checks
	cur         *frame
	ends        []endCtx
	// programArgs is what nargin reports at top level (the number of
	// command-line arguments of the Octave process); negative: undefined.
	programArgs int
	// csList is set by evalChain: whether the values it returned are a
	// comma-separated list (as opposed to the outputs of a call).
	csList bool
	// pendingIgnored carries the ~ flags of a multi-assignment to the
	// call that produces its values.
	pendingIgnored []bool

	ctx        context.Context
	limits     Limits
	steps      int64
	outBytes   int64
	outTripped bool
	depth      int // nesting of EvalString / CallFunction host entries
	hostNest   int // nested host entries (eval, feval, cellfun callbacks) in progress
	nest       int // nesting of expression evaluations, all frames together
	budget     value.Budget
	memOn      bool // the budget is entered for the running evaluation
	// state of the last workspace recount (see recountThrottled)
	recountNodes               int
	recountSteps, recountTotal int64
	loopTemp                   int64 // in-flight bytes at the start of the innermost for loop; -1: not yet known
	topLine                    int   // line of the top-level statement being executed
	topUnit                    bool  // the next execFile runs the source of the outermost host entry

	lastErr     *Error
	lastWarnMsg string
	lastWarnID  string
	warnAllOff  bool
	warnOff     map[string]bool
	warnNoTrace bool // warning("off", "backtrace")

	stmtBefore, stmtAfter func(StatementInfo)
	dispHook, dispDone    func(DisplayInfo)

	usage    func(name string) []string // see SetUsageLookup
	hostData map[string]any
	binHooks [32]BinaryHook
	// hookScalarPass[op] is set when the hook for op computes real double
	// scalars exactly as value.Binary does, so compiled code may compute
	// them directly (see SetScalarPassBinaryHook).
	hookScalarPass [32]bool
	// scalarFns are the scalar forms of built-ins (SetScalarFunc1).
	scalarFns map[string]*scalarFn
	// scalarPool holds free scalars (keepScalars, newScalar).
	scalarPool []value.Value
}

// New returns an interpreter with an empty workspace and no built-in
// functions except the intrinsics that need access to the call stack
// (nargin, nargout). Output is discarded until SetStdout is called.
func New() *Interp {
	in := &Interp{
		plots:       plot.NewState(),
		builtins:    make(map[string]Builtin),
		userFuncs:   make(map[string]*Function),
		fileCache:   make(map[*ast.File]*funcFile),
		globals:     &store{vars: make(map[string]value.Value), global: true},
		warnOff:     make(map[string]bool),
		programArgs: -1,
		ctx:         context.Background(),
		ticBase:     time.Now(),
	}
	in.out = &limitWriter{in: in, w: io.Discard}
	in.dispOpts.Poll = in.poll
	in.SeedRand(42)
	base := newFrame(nil, nil)
	in.frames = []*frame{base}
	in.cur = base
	registerIntrinsics(in)
	return in
}

// SetStdout sets the writer that receives printed output.
func (in *Interp) SetStdout(w io.Writer) {
	if w == nil {
		w = io.Discard
	}
	in.out.w = w
}

// Stdout returns the writer built-ins must print to. It enforces
// Limits.MaxOutputBytes.
func (in *Interp) Stdout() io.Writer { return in.out }

// SetStderr sets a separate writer for warnings. By default (or after
// SetStderr(nil)) warnings go to the stdout writer.
func (in *Interp) SetStderr(w io.Writer) {
	if w == nil {
		in.errOut = nil
		return
	}
	in.errOut = &limitWriter{in: in, w: w}
}

// Stderr returns the writer warnings are printed to.
func (in *Interp) Stderr() io.Writer {
	if in.errOut != nil {
		return in.errOut
	}
	return in.out
}

// SetLimits installs evaluation limits; they apply from the next
// EvalString call (the call-depth limit immediately).
func (in *Interp) SetLimits(l Limits) { in.limits = l }

// Limits returns the current limits.
func (in *Interp) Limits() Limits { return in.limits }

// SetResolver installs the load-path resolver consulted for names that are
// not variables, functions of the current file or command-line functions.
// Functions found by the resolver take precedence over built-ins.
func (in *Interp) SetResolver(r Resolver) {
	in.resolver = r
	in.resolverG, _ = r.(ResolverGeneration)
	in.funcGen++
}

// Plots returns the figure state owned by the interpreter.
func (in *Interp) Plots() *plot.State { return in.plots }

// DisplayOptions returns the display options (format short/long, terminal
// width) used for unsuppressed results; built-ins such as format modify
// them through the pointer.
func (in *Interp) DisplayOptions() *display.Options { return &in.dispOpts }

// Rand returns the interpreter's random number generator.
func (in *Interp) Rand() *rand.Rand { return in.rng }

// SeedRand re-seeds the random number generator.
func (in *Interp) SeedRand(seed int64) {
	in.rngSeed = seed
	in.rng = rand.New(rand.NewSource(seed))
}

// TicBase returns the time base set by the last SetTicBase (tic).
func (in *Interp) TicBase() time.Time { return in.ticBase }

// SetTicBase sets the time base used by toc.
func (in *Interp) SetTicBase(t time.Time) { in.ticBase = t }

// More reports whether output pagination was requested with "more on".
// The interpreter itself never paginates.
func (in *Interp) More() bool { return in.more }

// SetMore records the pagination flag.
func (in *Interp) SetMore(on bool) { in.more = on }

// HostData returns a value stored with SetHostData, or nil. Built-in
// families use it to keep per-interpreter state (open files, ...).
func (in *Interp) HostData(key string) any { return in.hostData[key] }

// SetHostData stores per-interpreter state for a built-in family.
func (in *Interp) SetHostData(key string, v any) {
	if in.hostData == nil {
		in.hostData = make(map[string]any)
	}
	in.hostData[key] = v
}

// Context returns the context of the running evaluation
// (context.Background() when idle). Long-running built-ins should poll it.
func (in *Interp) Context() context.Context { return in.ctx }

// ----- function table -----

// Register adds or replaces a built-in function. A replaced built-in loses
// its scalar form (SetScalarFunc1), which described the old function.
func (in *Interp) Register(name string, fn Builtin) {
	in.funcGen++
	delete(in.scalarFns, name)
	if fn == nil {
		delete(in.builtins, name)
		return
	}
	in.builtins[name] = fn
}

// RegisterWrapper replaces the built-in name with fn, a wrapper of it that
// computes the same results for valid calls (it may add argument checks
// or error text): unlike Register it keeps the built-in's scalar form.
func (in *Interp) RegisterWrapper(name string, fn Builtin) {
	keep := in.scalarFns[name]
	in.Register(name, fn)
	if keep != nil && fn != nil {
		in.scalarFns[name] = keep
	}
}

// Builtin returns the built-in registered under name, so that a later
// registration can wrap it (for example to add dispatch on a new value
// type).
func (in *Interp) Builtin(name string) (Builtin, bool) {
	fn, ok := in.builtins[name]
	return fn, ok
}

// IsBuiltin reports whether name is a registered built-in function.
func (in *Interp) IsBuiltin(name string) bool {
	_, ok := in.builtins[name]
	return ok
}

// Exists reports whether name can be called as a function from the
// current scope: a function of the running file, a command-line function,
// a function the resolver finds, or a built-in. Variables are not
// considered; see HasVar.
func (in *Interp) Exists(name string) bool {
	_, ok := in.lookupFunc(name)
	return ok
}

// IsUserFunction reports whether name resolves to a function written in
// Octave code (rather than a built-in) from the current scope.
func (in *Interp) IsUserFunction(name string) bool {
	ref, ok := in.lookupFunc(name)
	return ok && (ref.user != nil || ref.script != nil)
}

// FunctionNames returns the sorted names of all built-in and command-line
// functions (functions only reachable through the resolver are not listed).
func (in *Interp) FunctionNames() []string {
	names := make([]string, 0, len(in.builtins)+len(in.userFuncs))
	for n := range in.builtins {
		names = append(names, n)
	}
	for n := range in.userFuncs {
		if _, dup := in.builtins[n]; !dup {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// ----- workspace -----

// GetVar returns the value of a variable in the current scope: the base
// workspace when the interpreter is idle, the running function's scope
// when called from a built-in. The value must not be modified.
func (in *Interp) GetVar(name string) (value.Value, bool) {
	v, ok := in.cur.get(name)
	if !ok {
		return nil, false
	}
	return value.Share(v), true
}

// HasVar reports whether a variable exists in the current scope.
func (in *Interp) HasVar(name string) bool {
	_, ok := in.cur.get(name)
	return ok
}

// SetVar assigns a variable in the current scope. The interpreter treats
// v as shared, so the caller may keep using (but not modifying) it.
func (in *Interp) SetVar(name string, v value.Value) {
	if v == nil {
		in.cur.clear(name)
		return
	}
	in.noteStored(v)
	in.cur.set(name, value.Share(v))
}

// noteStored counts a value the host puts into a workspace as live memory
// (it was not allocated under the budget).
func (in *Interp) noteStored(v value.Value) {
	if in.limits.MaxBytes > 0 && in.depth == 0 {
		in.budget.Add(value.SizeOf(v, 1<<16))
	}
}

// ClearVar removes a variable from the current scope (a global variable is
// only unlinked from the scope, as with Octave's clear).
func (in *Interp) ClearVar(name string) { in.cur.clear(name) }

// ClearVars removes every variable from the current scope.
func (in *Interp) ClearVars() {
	in.cur.clearAll()
	in.cur.links = nil
}

// ClearGlobals removes every global variable (clear -global / -all).
func (in *Interp) ClearGlobals() {
	for _, f := range in.frames {
		for name, st := range f.links {
			if st.global {
				delete(f.links, name)
			}
		}
	}
	in.globals.vars = make(map[string]value.Value)
}

// GlobalNames returns the sorted names of all global variables.
func (in *Interp) GlobalNames() []string {
	names := make([]string, 0, len(in.globals.vars))
	for n := range in.globals.vars {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ClearGlobal removes one global variable: its value and its links in
// every scope (clear -global NAME).
func (in *Interp) ClearGlobal(name string) {
	for _, f := range in.frames {
		if st, ok := f.links[name]; ok && st.global {
			delete(f.links, name)
		}
	}
	delete(in.globals.vars, name)
}

// ClearFunctions forgets every command-line function and every cached
// load-path function. Built-ins stay.
func (in *Interp) ClearFunctions() {
	in.userFuncs = make(map[string]*Function)
	in.fileCache = make(map[*ast.File]*funcFile)
	in.funcGen++
}

// ClearFunctionCache forgets the functions loaded through the resolver
// (and with them their persistent variables), so that they are looked up
// again. Command-line functions and built-ins stay.
func (in *Interp) ClearFunctionCache() {
	in.fileCache = make(map[*ast.File]*funcFile)
	in.funcGen++
}

// Vars returns the sorted names of the variables in the current scope.
func (in *Interp) Vars() []string {
	names := in.cur.names()
	sort.Strings(names)
	return names
}

// IsGlobalVar reports whether name is declared global in the current scope.
func (in *Interp) IsGlobalVar(name string) bool {
	st, ok := in.cur.links[name]
	return ok && st.global
}

// GlobalVar returns the value of a global variable regardless of scope.
func (in *Interp) GlobalVar(name string) (value.Value, bool) {
	v, ok := in.globals.vars[name]
	if !ok || v == nil {
		return nil, false
	}
	return value.Share(v), true
}

// ----- introspection for built-ins -----

// CurrentFunction returns the name of the user function being executed,
// or "" at top level.
func (in *Interp) CurrentFunction() string { return in.cur.name }

// Nargin returns the number of arguments the running user function was
// called with; ok is false at top level.
func (in *Interp) Nargin() (n int, ok bool) {
	if in.cur.fn == nil && !in.cur.isAnon {
		return 0, false
	}
	return in.cur.nargin, true
}

// Nargout returns the number of outputs requested from the running user
// function; ok is false at top level.
func (in *Interp) Nargout() (n int, ok bool) {
	if in.cur.fn == nil && !in.cur.isAnon {
		return 0, false
	}
	return in.cur.nargout, true
}

// IsArgOut reports whether output k (1-based) of the running function will
// be used by the caller (false for outputs ignored with ~).
func (in *Interp) IsArgOut(k int) bool {
	f := in.cur
	if k < 1 {
		return false
	}
	if k > max(f.nargout, 1) {
		return false
	}
	if k-1 < len(f.ignored) && f.ignored[k-1] {
		return false
	}
	return true
}

// CurrentPos returns the source name, line and column (1-based) of the
// statement being executed: the innermost function or script. Statements
// of an eval string report the position of the statement that called
// eval. line is 0 when nothing has run yet.
func (in *Interp) CurrentPos() (file string, line, col int) {
	f := in.cur
	switch {
	case len(f.scripts) > 0:
		file = f.scripts[len(f.scripts)-1].file
	case f.file != nil:
		file = f.file.name
	case f.fn != nil:
		file = f.fn.srcName
	}
	return file, f.pos.Line, f.pos.Col
}

// BaseVar returns the value of a variable of the base workspace (the
// "base" context of evalin), whatever function is running. The value
// must not be modified.
func (in *Interp) BaseVar(name string) (value.Value, bool) {
	v, ok := in.frames[0].get(name)
	if !ok {
		return nil, false
	}
	return value.Share(v), true
}

// SetBaseVar assigns a variable of the base workspace (assignin("base",
// ...)); a nil v clears it. v is treated as shared.
func (in *Interp) SetBaseVar(name string, v value.Value) {
	if v == nil {
		in.frames[0].clear(name)
		return
	}
	in.noteStored(v)
	in.frames[0].set(name, value.Share(v))
}

// BaseVars returns the sorted names of the base workspace variables.
func (in *Interp) BaseVars() []string {
	names := in.frames[0].names()
	sort.Strings(names)
	return names
}

// InBase runs f with the base workspace as the current scope (evalin
// "base") and restores the running scope afterwards.
func (in *Interp) InBase(f func() error) error {
	return in.inFrame(in.frames[0], f)
}

// InCaller runs f in the workspace of the caller of the running function
// (evalin "caller"); at top level that is the base workspace itself.
func (in *Interp) InCaller(f func() error) error {
	n := len(in.frames)
	if n < 2 {
		return f()
	}
	return in.inFrame(in.frames[n-2], f)
}

// inFrame runs f with fr pushed as the current frame. The frame is shared
// with its original stack slot, so assignments made by f persist.
func (in *Interp) inFrame(fr *frame, f func() error) error {
	if err := in.pushFrame(fr); err != nil {
		return err
	}
	n := len(in.frames)
	fr.freeze++
	savedEnds := in.ends
	in.ends = nil
	defer func() { fr.freeze-- }()
	err := f()
	in.ends = savedEnds
	// f may have unwound past the pushed frame only on a host-level reset.
	if len(in.frames) >= n {
		in.frames = in.frames[:n]
		in.popFrame()
	}
	return err
}

// CallDepth returns the current depth of nested user-function calls.
func (in *Interp) CallDepth() int { return len(in.frames) - 1 }

// LastError returns the most recent error raised by evaluated code (the
// state behind lasterr), or nil.
func (in *Interp) LastError() *Error { return in.lastErr }

// SetLastError replaces the lasterr state.
func (in *Interp) SetLastError(e *Error) { in.lastErr = e }

// BinaryHook overrides the evaluation of one binary operator. It exists so
// that package builtin can route matrix division and matrix power through
// linalg with access to the interpreter (for the singular-matrix
// warning); a hook must fall back to value.Binary for the cases it does
// not handle.
type BinaryHook func(in *Interp, op value.Op, a, b value.Value) (value.Value, error)

// SetBinaryHook installs (or with nil removes) the hook for op.
func (in *Interp) SetBinaryHook(op value.Op, h BinaryHook) {
	if int(op) >= 0 && int(op) < len(in.binHooks) {
		in.binHooks[op] = h
		in.hookScalarPass[op] = false
	}
}

// SetScalarPassBinaryHook is SetBinaryHook for a hook that leaves two real
// double scalars to value.Binary (or computes exactly what it would). The
// interpreter then evaluates such operations directly, without calling
// the hook or allocating the operands.
func (in *Interp) SetScalarPassBinaryHook(op value.Op, h BinaryHook) {
	if int(op) >= 0 && int(op) < len(in.binHooks) {
		in.binHooks[op] = h
		in.hookScalarPass[op] = true
	}
}

// scalarOpDirect reports whether op on two real double scalars may be
// computed directly: no hook, or one that passes scalars through.
func (in *Interp) scalarOpDirect(op value.Op) bool {
	return in.binHooks[op] == nil || in.hookScalarPass[op]
}

// Binary evaluates a binary operator the way the interpreter does,
// honouring the installed hooks.
func (in *Interp) Binary(op value.Op, a, b value.Value) (value.Value, error) {
	if skipBinaryHook(op, a, b) {
		return value.Binary(op, a, b)
	}
	if int(op) >= 0 && int(op) < len(in.binHooks) {
		if h := in.binHooks[op]; h != nil {
			return h(in, op, a, b)
		}
	}
	return value.Binary(op, a, b)
}

// FunctionKind classifies what name resolves to as a function from the
// current scope: "" (nothing), "command-line" (defined by evaluated
// source), "file" (found by the resolver or a function of the running
// file) or "built-in".
func (in *Interp) FunctionKind(name string) string {
	ref, ok := in.lookupFunc(name)
	switch {
	case !ok:
		return ""
	case ref.builtin != nil:
		return "built-in"
	case ref.script != nil:
		return "file"
	case ref.user != nil && ref.user.file == nil:
		return "command-line"
	}
	if fn, ok := in.userFuncs[name]; ok && fn == ref.user {
		return "command-line"
	}
	return "file"
}

// skipBinaryHook reports whether a matrix operator must not reach the
// linear-algebra hooks because package value rejects the operands with
// Octave's error: integer matrices have no matrix division or power, and
// a matrix cannot be raised to a matrix.
func skipBinaryHook(op value.Op, a, b value.Value) bool {
	switch op {
	case value.OpDiv, value.OpLeftDiv, value.OpPow, value.OpMul:
	default:
		return false
	}
	x, ok1 := a.(*value.Array)
	y, ok2 := b.(*value.Array)
	if !ok1 || !ok2 {
		return false
	}
	if x.Class().IsInteger() || y.Class().IsInteger() {
		return true
	}
	return op == value.OpPow && x.Numel() != 1 && y.Numel() != 1
}

// SetProgramArgs sets what nargin reports in top-level code: in GNU
// Octave that is the number of command-line arguments the interpreter was
// started with. A negative n (the default) makes top-level nargin
// undefined.
func (in *Interp) SetProgramArgs(n int) { in.programArgs = n }
