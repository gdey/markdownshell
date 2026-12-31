package goctave

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/builtin"
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/parser"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/stdlib"
	"github.com/gdey/goctave/token"
)

func isKeyword(name string) bool {
	k := token.Lookup(name)
	return k.IsKeyword() && !k.IsClassdefSection()
}

// Version is the version of the goctave module.
const Version = "0.1.0-dev"

// Call carries one invocation of a host function: the evaluated arguments
// (Args), the number of requested outputs (Nargout) and helpers such as
// c.NArgs, c.Float, c.String and c.Errorf. It is an alias of interp.Call.
//
// Advanced: the alias exposes package interp, which is not covered by the
// compatibility promise of the root package (see the package
// documentation, "Stability").
type Call = interp.Call

// ErrNotInitialized is returned by the methods of a nil or zero-value
// Interpreter. Create interpreters with New.
var ErrNotInitialized = errors.New("goctave: Interpreter is nil or was not created with New")

// ErrInterrupted is the cause of the error that ends an evaluation stopped
// by Interpreter.Interrupt. It wraps context.Canceled.
var ErrInterrupted = fmt.Errorf("goctave: interrupted: %w", context.Canceled)

// Interpreter is an Octave interpreter with a persistent workspace. It is
// not safe for concurrent use, with one exception: Interrupt may be called
// from any goroutine. Separate Interpreters are independent and may run on
// different goroutines at the same time.
type Interpreter struct {
	in       *interp.Interp
	cfg      config
	resolver *stdlib.Resolver
	run      *runState
	setupErr error
	roots    []string // resolved WithScriptPathAccess roots

	mu     sync.Mutex
	cancel context.CancelCauseFunc // of the running evaluation; guarded by mu
}

// maxDisplayedValues caps Result.Values of one evaluation.
const maxDisplayedValues = 10000

// runState is the bookkeeping of one Eval or Call in progress.
type runState struct {
	capture bool // record Output, Events and Values
	// all holds printed output and warnings in order; out holds the
	// output without warnings and is used only with WithStderr.
	all, out strings.Builder
	events   []Event
	cur      strings.Builder // text of the open output event (the last event)
	curOpen  bool
	figOrder []int
	figs     map[int]*Figure
	figEvent map[int]int    // index in events of the last snapshot of a figure
	figSpan  map[int][2]int // statement span that last changed a figure not flushed yet
	nSnap    int            // snapshot events currently kept
	dropped  bool           // some snapshot events were dropped

	stmt   interp.StatementInfo // top-level statement being executed
	values []DisplayedValue
	spans  [][2]int // byte range in all of each displayed value's text
	open   bool     // the last value's text is still being written
}

// closeOutput ends the open output event.
func (rs *runState) closeOutput() {
	if rs.curOpen {
		rs.events[len(rs.events)-1].Text = rs.cur.String()
		rs.cur = strings.Builder{}
		rs.curOpen = false
	}
}

// closeValue ends the text of the displayed value being printed.
func (rs *runState) closeValue() {
	if rs.open {
		rs.open = false
		rs.spans[len(rs.spans)-1][1] = rs.all.Len()
	}
}

// New returns an interpreter with the standard built-in functions and an
// empty workspace.
//
// Unless WithLimits is given the interpreter runs under SafeLimits: a
// script that loops forever, allocates too much or prints without end is
// stopped with an error. Changed in the hardening release: New used to
// apply no limits at all; pass WithLimits(goctave.Unlimited) for that.
func New(opts ...Option) *Interpreter {
	ip := &Interpreter{in: interp.New()}
	for _, o := range opts {
		if o != nil {
			o(&ip.cfg)
		}
	}
	if !ip.cfg.hasLimits {
		ip.cfg.limits = SafeLimits()
	}
	builtin.RegisterAll(ip.in)

	if ip.cfg.resolver != nil {
		ip.resolver = ip.cfg.resolver.Clone()
	} else {
		ip.resolver = stdlib.New()
	}
	for _, setup := range ip.cfg.pathSetup {
		if err := setup(ip.resolver); err != nil && ip.setupErr == nil {
			ip.setupErr = err
		}
	}
	for _, r := range ip.cfg.scriptRoots {
		abs, err := resolvePath(r)
		if err != nil {
			if ip.setupErr == nil {
				ip.setupErr = err
			}
			continue
		}
		ip.roots = append(ip.roots, abs)
	}
	// The load path is complete: from here on the resolver may open host
	// directories only when the host allowed scripts to (pathfuncs.go
	// checks every path against the roots first).
	ip.resolver.SetHostAccess(len(ip.roots) > 0)
	ip.in.SetResolver(ip.resolver)
	registerPathBuiltins(ip)

	ip.in.SetStdout(&eventWriter{ip: ip, kind: EventOutput})
	ip.in.SetStderr(&eventWriter{ip: ip, kind: EventWarning})
	ip.in.SetStatementHook(ip.beforeStatement, ip.afterStatement)
	ip.in.SetDisplayHook(ip.onDisplay)
	installDisplayDone(ip)
	ip.applyConfig()
	for _, b := range ip.cfg.builtins {
		ip.Register(b.name, b.fn)
	}
	return ip
}

func (ip *Interpreter) ok() bool { return ip != nil && ip.in != nil }

var seedCounter atomic.Int64

// applyConfig (re)installs the settings that Reset restores.
func (ip *Interpreter) applyConfig() {
	ip.SetLimits(ip.cfg.limits)
	switch {
	case ip.cfg.randomSeed:
		ip.in.SeedRand(time.Now().UnixNano() + seedCounter.Add(1)*7919)
	case ip.cfg.hasSeed:
		ip.in.SeedRand(ip.cfg.seed)
	default:
		ip.in.SeedRand(DefaultSeed)
	}
	d := ip.in.DisplayOptions()
	d.Long = false
	d.Columns = ip.cfg.width
}

// PathError returns the first error met while setting up the load path
// given to New (a directory that does not exist, for example), or nil.
// Such directories are skipped; the interpreter works without them.
func (ip *Interpreter) PathError() error {
	if !ip.ok() {
		return ErrNotInitialized
	}
	return ip.setupErr
}

// Interp returns the underlying interpreter for hosts that need the full
// internal API. Most hosts never need it. It returns nil for a nil or
// zero-value Interpreter.
//
// Advanced: package interp is not covered by the compatibility promise of
// the root package, and changes made through it (output writers, hooks,
// limits) can break the bookkeeping of this package.
func (ip *Interpreter) Interp() *interp.Interp {
	if !ip.ok() {
		return nil
	}
	return ip.in
}

// Resolver returns the interpreter's load-path resolver (nil for a nil or
// zero-value Interpreter).
//
// Advanced: package stdlib is not covered by the compatibility promise of
// the root package. Adding directories through the resolver bypasses
// WithScriptPathAccess; that is the host's decision to make.
func (ip *Interpreter) Resolver() *stdlib.Resolver {
	if !ip.ok() {
		return nil
	}
	return ip.resolver
}

// SetLimits replaces the limits; they apply from the next Eval.
func (ip *Interpreter) SetLimits(l Limits) {
	if !ip.ok() {
		return
	}
	ip.cfg.limits = l
	ip.in.SetLimits(interp.Limits{
		MaxSteps: l.MaxSteps, MaxCallDepth: l.MaxCallDepth, MaxOutputBytes: l.MaxOutputBytes,
		MaxBytes: l.MaxBytes, MaxFigures: l.MaxFigures, MaxPlotPoints: l.MaxPlotPoints,
	})
}

// Limits returns the limits in force.
func (ip *Interpreter) Limits() Limits {
	if !ip.ok() {
		return Limits{}
	}
	return ip.cfg.limits
}

// Interrupt stops the evaluation that is running on the interpreter, if
// any, and reports whether there was one. It is the one method that may
// be called from another goroutine while Eval, Call or RunBlock runs. The
// interrupted call returns an *Error of kind CancelledError for which
// errors.Is(err, goctave.ErrInterrupted) holds; the script cannot catch
// it. The workspace keeps the state reached so far and the interpreter
// stays usable. An Interrupt that arrives while nothing runs does nothing:
// it does not affect the next evaluation.
func (ip *Interpreter) Interrupt() bool {
	if !ip.ok() {
		return false
	}
	ip.mu.Lock()
	cancel := ip.cancel
	ip.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(ErrInterrupted)
	return true
}

// ----- output and events -----

type eventWriter struct {
	ip   *Interpreter
	kind EventKind
}

func (w *eventWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	ip := w.ip
	// A figure changed since the last output: it comes first.
	ip.flushFigures()
	var dst io.Writer
	switch {
	case w.kind == EventWarning && ip.cfg.stderr != nil:
		dst = ip.cfg.stderr
	case ip.cfg.stdout != nil:
		dst = ip.cfg.stdout
	}
	var werr error
	if dst != nil {
		_, werr = dst.Write(p)
	}
	rs := ip.run
	var line, endLine int
	if rs != nil {
		line, endLine = rs.stmt.Line, rs.stmt.EndLine
	}
	if rs != nil && rs.capture {
		if w.kind == EventOutput {
			if !rs.curOpen || rs.events[len(rs.events)-1].Line != line {
				rs.closeOutput()
				rs.events = append(rs.events, Event{Kind: EventOutput, Line: line, EndLine: endLine})
				rs.curOpen = true
			}
			rs.cur.Write(p)
			if ip.cfg.stderr != nil {
				rs.out.Write(p)
			}
		} else {
			rs.closeOutput()
			rs.closeValue()
			rs.events = append(rs.events, Event{Kind: w.kind, Text: string(p), Line: line, EndLine: endLine})
		}
		rs.all.Write(p)
	}
	if ip.cfg.handler != nil {
		ip.cfg.handler(Event{Kind: w.kind, Text: string(p), Line: line, EndLine: endLine})
	}
	return len(p), werr
}

// beforeStatement and afterStatement are the interpreter's hooks around
// each top-level statement of the evaluated source.
func (ip *Interpreter) beforeStatement(info interp.StatementInfo) {
	if rs := ip.run; rs != nil {
		rs.stmt = info
	}
}

func (ip *Interpreter) afterStatement(info interp.StatementInfo) {
	rs := ip.run
	if rs == nil {
		return
	}
	rs.closeValue()
	// Remember which statement changed each figure; the snapshot itself is
	// taken later, at the next flush.
	plots := ip.in.Plots()
	if dirty := plots.Dirty(); len(dirty) > 0 {
		for _, f := range dirty {
			rs.figSpan[f.Number] = [2]int{info.Line, info.EndLine}
		}
		plots.MarkClean(dirty...)
	}
}

// onDisplay is the interpreter's hook for auto-displayed results.
func (ip *Interpreter) onDisplay(d interp.DisplayInfo) {
	rs := ip.run
	if rs == nil || !rs.capture {
		return
	}
	rs.closeValue()
	if len(rs.values) >= maxDisplayedValues {
		return
	}
	line := d.Line
	if line == 0 {
		line = rs.stmt.Line
	}
	rs.values = append(rs.values, DisplayedValue{Name: d.Name, Value: d.Value, Line: line})
	rs.spans = append(rs.spans, [2]int{rs.all.Len(), rs.all.Len()})
	rs.open = true
}

// onDisplayDone runs right after an auto-displayed value was printed.
func (ip *Interpreter) onDisplayDone() {
	if rs := ip.run; rs != nil {
		rs.closeValue()
	}
}

// flushFigures snapshots every figure changed since the last flush and
// delivers it as an event.
func (ip *Interpreter) flushFigures() {
	plots := ip.in.Plots()
	rs := ip.run
	dirty := plots.Dirty()
	if len(dirty) == 0 && (rs == nil || len(rs.figSpan) == 0) {
		return
	}
	plots.MarkClean(dirty...)
	type item struct {
		fig  *plot.Figure
		span [2]int
	}
	var items []item
	for _, pf := range dirty {
		it := item{fig: pf}
		if rs != nil {
			it.span = [2]int{rs.stmt.Line, rs.stmt.EndLine}
			delete(rs.figSpan, pf.Number)
		}
		items = append(items, it)
	}
	if rs != nil {
		for n, span := range rs.figSpan {
			// A figure closed before it is flushed is not reported.
			if pf, open := plots.FigureIfOpen(n); open {
				items = append(items, item{pf, span})
			}
			delete(rs.figSpan, n)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].fig.Number < items[j].fig.Number })
	for _, it := range items {
		fig := snapshotFigure(it.fig)
		fig.maxSVG = ip.cfg.limits.MaxSVGBytes
		fig.Line, fig.EndLine = it.span[0], it.span[1]
		ev := Event{Kind: EventFigure, Figure: fig, Line: fig.Line, EndLine: fig.EndLine}
		if rs != nil {
			if _, seen := rs.figs[fig.Number]; !seen {
				rs.figOrder = append(rs.figOrder, fig.Number)
			}
			rs.figs[fig.Number] = fig
			if rs.capture {
				rs.closeOutput()
				// Bound the snapshots kept: beyond the cap a new snapshot
				// replaces the previous one of the same figure.
				if prev, seen := rs.figEvent[fig.Number]; seen && ip.snapshotCap() > 0 && rs.nSnap >= ip.snapshotCap() {
					rs.events[prev].Figure = nil
					rs.dropped = true
					rs.nSnap--
				}
				rs.figEvent[fig.Number] = len(rs.events)
				rs.events = append(rs.events, ev)
				rs.nSnap++
			}
		}
		if ip.cfg.sink != nil {
			ip.cfg.sink.Show(fig)
		}
		if ip.cfg.handler != nil {
			ip.cfg.handler(ev)
		}
	}
}

// snapshotCap is the number of figure snapshots one Result keeps in its
// events (0: unbounded, when MaxFigures is unlimited).
func (ip *Interpreter) snapshotCap() int {
	if n := ip.cfg.limits.MaxFigures; n > 0 {
		return 2*n + 8
	}
	return 0
}

// begin starts the bookkeeping of one evaluation. timeout overrides
// Limits.Timeout when positive. The returned end function must be called
// when the evaluation is over.
func (ip *Interpreter) begin(ctx context.Context, capture bool, timeout time.Duration) (context.Context, func(), *Error) {
	if !ip.ok() {
		return nil, nil, &Error{Kind: InternalError, cause: ErrNotInitialized, Message: ErrNotInitialized.Error()}
	}
	if ip.run != nil {
		return nil, nil, &Error{Kind: InternalError, cause: ErrInternal,
			Message: "goctave: Eval or Call used while another is running on the same Interpreter (inside a host function, use c.Interp instead)"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, &Error{Kind: CancelledError, cause: err, Message: "evaluation cancelled before it started: " + err.Error()}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.CancelFunc(func() {})
	if timeout <= 0 {
		timeout = ip.cfg.limits.Timeout
	}
	if timeout > 0 {
		ctx, stop = context.WithTimeout(ctx, timeout)
	}
	ip.run = &runState{capture: capture, figs: map[int]*Figure{}, figEvent: map[int]int{}, figSpan: map[int][2]int{}}
	ip.mu.Lock()
	ip.cancel = cancel
	ip.mu.Unlock()
	end := func() {
		ip.mu.Lock()
		ip.cancel = nil
		ip.mu.Unlock()
		stop()
		cancel(nil)
		ip.run = nil
	}
	return ctx, end, nil
}

// ----- evaluation -----

// Eval parses and runs src in the interpreter's workspace, which persists
// between calls (variables, functions, figures, format and warning state).
//
// The Result is never nil. The error is nil or an *Error, the same value as
// Result.Err; see the package documentation for the error contract. When
// the code fails halfway, Result still holds the output and figures
// produced up to that point.
func (ip *Interpreter) Eval(ctx context.Context, src string) (*Result, error) {
	return ip.EvalNamed(ctx, "", src)
}

// EvalNamed is Eval with a name for the source (a file name, a cell id,
// ...). The name appears in diagnostics and in the stack frames of errors.
func (ip *Interpreter) EvalNamed(ctx context.Context, name, src string) (*Result, error) {
	res := ip.eval(ctx, name, src, evalOpts{})
	if res.Err != nil {
		return res, res.Err
	}
	return res, nil
}

// evalOpts are the per-run settings RunBlock adds to an evaluation.
type evalOpts struct {
	firstLine int           // line number of the first source line (0 or 1: no offset)
	timeout   time.Duration // overrides Limits.Timeout when positive
	capture   bool          // capture even when WithCapture(false) was given
	rs        **runState    // receives the run state (for RunBlock's Markdown)
}

// maxFirstLine bounds evalOpts.firstLine (the offset is implemented by
// padding the source with newlines).
const maxFirstLine = 1 << 22

func (ip *Interpreter) eval(ctx context.Context, name, src string, o evalOpts) *Result {
	start := time.Now()
	res := &Result{}
	fail := func(e *Error) *Result {
		res.Err = e
		res.Duration = time.Since(start)
		return res
	}
	if !ip.ok() {
		return fail(&Error{Kind: InternalError, cause: ErrNotInitialized, Message: ErrNotInitialized.Error()})
	}
	capture := !ip.cfg.noCapture || o.capture
	pad := 0
	if o.firstLine > 1 {
		pad = min(o.firstLine, maxFirstLine) - 1
		src = strings.Repeat("\n", pad) + src
	}
	f, perrs := parser.ParseWithOptions(name, []byte(src), parser.Options{KnownVars: ip.in.Vars()})
	if len(perrs) > 0 {
		res.Diagnostics = diagnosticsOf(perrs)
		for i := range res.Diagnostics {
			res.Diagnostics[i].Offset -= pad
			res.Diagnostics[i].EndOffset -= pad
		}
		d := res.Diagnostics[0]
		e := &Error{
			Kind:       ParseError,
			Identifier: "Octave:parse-error",
			Message:    fmt.Sprintf("parse error near line %d, column %d: %s", d.Line, d.Col, d.Message),
			Line:       d.Line, Column: d.Col, EndLine: d.EndLine,
		}
		ev := Event{Kind: EventError, Text: e.Error(), Err: e, Line: e.Line, EndLine: e.EndLine}
		if capture {
			res.Events = []Event{ev}
		}
		if ip.cfg.handler != nil {
			ip.cfg.handler(ev)
		}
		return fail(e)
	}
	res.Err = ip.exec(ctx, name, f, res, capture, o)
	res.Duration = time.Since(start)
	return res
}

// EvalFile reads the file at path from the host file system and runs it
// like EvalNamed(ctx, path, contents). The path is the host's choice; it
// is not subject to WithScriptPathAccess.
func (ip *Interpreter) EvalFile(ctx context.Context, path string) (*Result, error) {
	if !ip.ok() {
		return ip.EvalNamed(ctx, path, "")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		e := &Error{Kind: InternalError, Message: err.Error(), cause: err}
		return &Result{Err: e}, e
	}
	return ip.EvalNamed(ctx, path, string(src))
}

func (ip *Interpreter) exec(ctx context.Context, name string, f *ast.File, res *Result, capture bool, o evalOpts) *Error {
	ctx, end, busy := ip.begin(ctx, capture, o.timeout)
	if busy != nil {
		if capture {
			res.Events = []Event{{Kind: EventError, Text: busy.Error(), Err: busy}}
		}
		return busy
	}
	defer end()
	rs := ip.run
	if o.rs != nil {
		*o.rs = rs
	}
	ansBefore, _ := ip.in.GetVar("ans")

	err := ip.in.EvalFile(ctx, f)
	ip.flushFigures()
	rs.closeOutput()
	rs.closeValue()

	e, quit, status := convertError(err, name)
	res.Quit, res.ExitStatus = quit, status
	if e != nil {
		if e.Kind == CancelledError && context.Cause(ctx) == ErrInterrupted {
			e.cause = ErrInterrupted
			e.Message = "interrupted"
		}
		if e.Line == 0 && e.Kind != ParseError {
			e.Line, e.Column = rs.stmt.Line, rs.stmt.Col
		}
		if e.Line == rs.stmt.Line {
			e.EndLine = rs.stmt.EndLine
		}
		ev := Event{Kind: EventError, Text: e.Error(), Err: e, Line: e.Line, EndLine: e.EndLine}
		if capture {
			rs.events = append(rs.events, ev)
		}
		if ip.cfg.handler != nil {
			ip.cfg.handler(ev)
		}
	}
	if capture {
		if ip.cfg.stderr != nil {
			res.Output = rs.out.String()
		} else {
			res.Output = rs.all.String()
		}
		all := rs.all.String()
		for i := range rs.values {
			rs.values[i].Text = all[rs.spans[i][0]:rs.spans[i][1]]
		}
		res.Values = rs.values
	}
	if rs.dropped {
		kept := rs.events[:0]
		for _, ev := range rs.events {
			if ev.Kind != EventFigure || ev.Figure != nil {
				kept = append(kept, ev)
			}
		}
		rs.events = kept
	}
	res.Events = rs.events
	last := map[int]int{}
	for i, ev := range res.Events {
		if ev.Kind == EventFigure {
			last[ev.Figure.Number] = i
		}
	}
	for _, i := range last {
		res.Events[i].Final = true
	}
	for _, n := range rs.figOrder {
		res.Figures = append(res.Figures, rs.figs[n])
	}
	if ans, ok := ip.in.GetVar("ans"); ok && ans != ansBefore {
		res.Ans = ans
	}
	return e
}

// Call calls the named function (built-in, host function, load-path
// function or a function defined by evaluated code) with Go arguments
// converted by FromGo, and returns up to max(nargout, 1) values.
//
// Output printed during the call goes to the WithStdout writer and the
// event handler; without a writer it is discarded. Figures changed by the
// call are delivered to the figure sink and event handler. The error is
// nil or an *Error.
func (ip *Interpreter) Call(ctx context.Context, name string, nargout int, args ...any) ([]Value, error) {
	vals := make([]Value, len(args))
	for i, a := range args {
		v, err := FromGo(a)
		if err != nil {
			return nil, &Error{Kind: InternalError, Message: fmt.Sprintf("argument %d: %v", i+1, err), cause: err}
		}
		vals[i] = v
	}
	ctx, end, busy := ip.begin(ctx, false, 0)
	if busy != nil {
		return nil, busy
	}
	defer end()
	out, err := ip.in.CallByName(ctx, name, vals, nargout)
	ip.flushFigures()
	if e, quit, _ := convertError(err, ""); e != nil {
		if e.Kind == CancelledError && context.Cause(ctx) == ErrInterrupted {
			e.cause = ErrInterrupted
			e.Message = "interrupted"
		}
		return nil, e
	} else if quit {
		return nil, nil
	}
	return out, nil
}

// Reset returns the interpreter to its initial state: it clears all
// variables, globals and functions defined by evaluated code, closes all
// figures, re-seeds the random number generator and restores the display
// format and warning state. Host functions, the load path and the options
// given to New stay.
func (ip *Interpreter) Reset() {
	if !ip.ok() {
		return
	}
	ip.in.ClearVars()
	ip.in.ClearGlobals()
	ip.in.ClearFunctions()
	ip.in.Plots().CloseAll()
	ip.in.Plots().MarkClean()
	ip.in.SetWarningState("all", true)
	ip.in.SetLastError(nil)
	ip.in.SetLastWarning("", "")
	ip.applyConfig()
}

// ----- workspace -----

// Set assigns a workspace variable from a Go value (see FromGo). The name
// must be a valid Octave identifier and not a keyword.
func (ip *Interpreter) Set(name string, v any) error {
	if !ip.ok() {
		return ErrNotInitialized
	}
	if !isIdent(name) {
		return fmt.Errorf("goctave: %q is not a valid variable name", name)
	}
	if isKeyword(name) {
		return fmt.Errorf("goctave: %q is a keyword and cannot be a variable name", name)
	}
	val, err := FromGo(v)
	if err != nil {
		return err
	}
	ip.in.SetVar(name, val)
	return nil
}

// Get returns the value of a workspace variable. Convert it with ToGo,
// ToFloat64, ToFloat64s, ToMatrix, ToString or Format.
func (ip *Interpreter) Get(name string) (Value, bool) {
	if !ip.ok() {
		return nil, false
	}
	return ip.in.GetVar(name)
}

// Delete removes a workspace variable.
func (ip *Interpreter) Delete(name string) {
	if ip.ok() {
		ip.in.ClearVar(name)
	}
}

// Vars returns the sorted names of the workspace variables.
func (ip *Interpreter) Vars() []string {
	if !ip.ok() {
		return nil
	}
	return ip.in.Vars()
}

// Functions returns the sorted names of all callable functions: built-ins,
// host functions, functions defined by evaluated code and the functions on
// the load path.
func (ip *Interpreter) Functions() []string {
	if !ip.ok() {
		return nil
	}
	names := ip.in.FunctionNames()
	extra := ip.resolver.Names()
	if len(extra) == 0 {
		return names
	}
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		seen[n] = true
	}
	for _, n := range extra {
		if !seen[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// HasFunction reports whether name can be called as a function.
func (ip *Interpreter) HasFunction(name string) bool { return ip.ok() && ip.in.Exists(name) }

// Figures returns snapshots of all open figures, in figure-number order,
// regardless of when they were last changed.
func (ip *Interpreter) Figures() []*Figure {
	if !ip.ok() {
		return nil
	}
	var out []*Figure
	for _, f := range ip.in.Plots().Figures() {
		fig := snapshotFigure(f)
		fig.maxSVG = ip.cfg.limits.MaxSVGBytes
		out = append(out, fig)
	}
	return out
}

// Check parses src without running it and returns its syntax errors (nil
// when there are none).
func Check(src string) []Diagnostic {
	_, errs := parser.Parse("", []byte(src))
	return diagnosticsOf(errs)
}

// Check is like the package-level Check but knows the workspace variables,
// which matters for command syntax ("a -1" is a subtraction when a is a
// variable and the command a('-1') otherwise).
func (ip *Interpreter) Check(src string) []Diagnostic {
	if !ip.ok() {
		return Check(src)
	}
	_, errs := parser.ParseWithOptions("", []byte(src), parser.Options{KnownVars: ip.in.Vars()})
	return diagnosticsOf(errs)
}

// IsIncomplete reports whether src, taken as interactive input, is not
// finished yet: it fails to parse only because it ends too early (an open
// block, bracket or parenthesis), or it defines a function that is not
// closed by end / endfunction. A REPL uses it to decide between evaluating
// the input and prompting for another line.
func IsIncomplete(src string) bool {
	f, errs := parser.Parse("", []byte(src))
	if len(errs) == 0 {
		for _, fd := range f.Functions {
			if !fd.Terminated {
				return true
			}
		}
		return false
	}
	end := len(src)
	for end > 0 && (src[end-1] == ' ' || src[end-1] == '\t' || src[end-1] == '\n' || src[end-1] == '\r') {
		end--
	}
	return errs[0].Span.Start.Offset >= end
}
