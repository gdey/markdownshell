package interp

import (
	"math"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/display"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// ErrMemoryLimit is the cause of an out-of-memory error raised because of
// Limits.MaxBytes (or the hard allocation cap of package value). Unlike
// the other limit errors it is an ordinary Octave error that a script can
// catch with try/catch, as in Octave.
var ErrMemoryLimit = value.ErrOutOfMemory()

// Poll is the cheap check long-running built-ins call inside their outer
// loops (every few thousand inner iterations is enough): it returns the
// cancellation, timeout or output-limit error when the evaluation must
// stop, and nil otherwise. The returned error must be propagated
// unchanged. Poll does not count as a step.
func (in *Interp) Poll() error { return in.poll() }

// Step accounts for one unit of work against Limits.MaxSteps, exactly as
// one executed statement does, and performs the checks of Poll. Built-ins
// that call back into the interpreter per element (cellfun, arrayfun,
// structfun, ...) get this for free: every CallFunction counts a step.
func (in *Interp) Step() error { return in.step() }

// Alloc charges nbytes against the memory budget (Limits.MaxBytes) before
// a built-in allocates storage whose size depends on script data and that
// is not made by a constructor of package value (those charge by
// themselves). It returns Octave's "out of memory or dimension too large
// for Octave's index type" error when the request is negative, exceeds
// the hard cap of package value (value.MaxAllocBytes), or does not fit in
// the budget.
func (in *Interp) Alloc(nbytes int64) error {
	if nbytes < 0 || nbytes > value.MaxAllocBytes() {
		return outOfMemory()
	}
	if in.memOn {
		if err := in.budget.Charge(nbytes); err != nil {
			return outOfMemory()
		}
	}
	return nil
}

func outOfMemory() *Error {
	return &Error{Identifier: "Octave:out-of-memory",
		Message: "out of memory or dimension too large for Octave's index type", cause: ErrMemoryLimit}
}

// Poll is c.Interp.Poll().
func (c *Call) Poll() error { return c.Interp.poll() }

// Alloc is c.Interp.Alloc(nbytes).
func (c *Call) Alloc(nbytes int64) error { return c.Interp.Alloc(nbytes) }

// MemoryUsed returns the bytes of array, cell, struct and string storage
// reachable from the interpreter's workspaces (all scopes, globals,
// persistent variables and the variables captured by function handles),
// counting shared values once.
func (in *Interp) MemoryUsed() int64 { return in.recount() }

// StatementInfo locates one top-level statement of the evaluated source
// (1-based lines and columns; EndLine/EndCol is the position just past the
// statement).
type StatementInfo struct {
	File                       string
	Line, Col, EndLine, EndCol int
}

// SetStatementHook installs callbacks that run before and after each
// top-level statement of the source given to EvalString or EvalFile at
// the outermost host entry (not for statements of functions, loop bodies,
// eval strings or script files run by the source). Either may be nil. The
// after hook also runs when the statement failed.
func (in *Interp) SetStatementHook(before func(StatementInfo), after func(StatementInfo)) {
	in.stmtBefore, in.stmtAfter = before, after
}

// DisplayInfo describes one unsuppressed result that was auto-displayed
// ("x = 5" printed for `x = 5`).
type DisplayInfo struct {
	// Name is the name the value was displayed under ("ans", "x", ...).
	Name string
	// Value is the displayed value; it must not be modified.
	Value value.Value
	// Line is the line of the top-level statement being executed (0 when
	// the display did not come from evaluated source).
	Line int
}

// SetDisplayHook installs a callback that runs for each auto-displayed
// value, just before it is printed. nil removes it.
func (in *Interp) SetDisplayHook(h func(DisplayInfo)) { in.dispHook = h }

// SetDisplayDoneHook installs a callback that runs right after an
// auto-displayed value has been written (also when the write failed), so
// that a host can delimit the text of one displayed value. nil removes it.
func (in *Interp) SetDisplayDoneHook(h func(DisplayInfo)) { in.dispDone = h }

// ----- memory accounting -----

// recount measures what the workspaces hold; it is the Recount callback of
// the budget.
func (in *Interp) recount() int64 {
	s := in.walk()
	return s.Bytes()
}

func (in *Interp) walk() *value.Sizer {
	// The syntax tree of an anonymous function is shared by every handle
	// made from the same source text; it is counted once.
	bodies := map[ast.Expr]bool{}
	s := &value.Sizer{Dedup: true,
		Stop: func() bool { return in.ctx.Err() != nil }}
	s.Handle = func(s *value.Sizer, fh *value.FuncHandle) {
		cl, ok := fh.Impl.(*closure)
		if !ok {
			return
		}
		s.AddBytes(closureBytes(len(cl.captured)))
		if !bodies[cl.body] {
			bodies[cl.body] = true
			s.AddBytes(int64(len(fh.Text)) * astBytesPerSourceByte)
		}
		for _, v := range cl.captured {
			s.Add(v)
		}
	}
	// Figure data lives outside the value model: 16 bytes per plotted
	// point, as the plotting built-ins charge it.
	for _, f := range in.plots.Figures() {
		s.AddBytes(16 * int64(f.Points()))
	}
	// The interpreter's own tables that grow with what scripts do.
	for id := range in.warnOff {
		s.AddBytes(varBytes(id))
	}
	for name, fn := range in.userFuncs {
		s.AddBytes(varBytes(name) + funcBytes(fn.Def))
	}
	addStore := func(st *store) {
		if st == nil {
			return
		}
		for name, v := range st.vars {
			s.AddBytes(varBytes(name))
			s.Add(v)
		}
	}
	seenStore := map[*store]bool{}
	for _, f := range in.frames {
		if f == nil {
			continue
		}
		f.each(func(name string, v value.Value) {
			s.AddBytes(varBytes(name))
			s.Add(v)
		})
		for _, st := range f.links {
			if !seenStore[st] {
				seenStore[st] = true
				addStore(st)
			}
		}
	}
	for _, st := range []*store{in.globals, in.basePersist} {
		if st != nil && !seenStore[st] {
			seenStore[st] = true
			addStore(st)
		}
	}
	addFn := func(fn *Function) {
		if fn != nil && fn.persist != nil && !seenStore[fn.persist] {
			seenStore[fn.persist] = true
			addStore(fn.persist)
		}
	}
	for _, fn := range in.userFuncs {
		addFn(fn)
	}
	for _, ff := range in.fileCache {
		for _, fn := range ff.funcs {
			addFn(fn)
		}
	}
	for _, e := range in.ends {
		s.Add(e.obj)
	}
	return s
}

// recountThrottled is the Recount callback of the budget. A recount walks
// every value of every workspace, so it is not repeated until the script
// has done work in proportion to the size of the previous walk (steps) or
// has allocated a noticeable part of the budget since; in between, an
// estimate above the limit simply fails the allocation. That makes the
// effective limit up to 1/64 lower for an evaluation that sits right at
// it, and keeps the cost of the accounting linear.
func (in *Interp) recountThrottled() int64 {
	total := in.budget.Total()
	if in.recountNodes > 0 &&
		in.steps-in.recountSteps < int64(in.recountNodes/64) &&
		total-in.recountTotal < in.budget.Limit/64 {
		return -1
	}
	s := in.walk()
	in.recountNodes, in.recountSteps, in.recountTotal = s.Nodes(), in.steps, total
	return s.Bytes()
}

// varBytes approximates the memory of one entry of a name table.
func varBytes(name string) int64 { return 64 + int64(len(name)) }

// funcBytes approximates the memory of the syntax tree of a function
// defined by evaluated source.
func funcBytes(d *ast.FunctionDef) int64 {
	sp := d.Span()
	n := int64(sp.End.Offset - sp.Start.Offset)
	if n < 0 {
		n = 0
	}
	return 256 + n*astBytesPerSourceByte
}

// measureVals returns the bytes held by vals, or math.MaxInt64 when they
// are too many values to be worth counting.
func measureVals(vals []value.Value) int64 {
	var total int64
	for _, v := range vals {
		if v == nil {
			continue
		}
		n := value.SizeOf(v, 64)
		if n == math.MaxInt64 {
			return n
		}
		total += n
	}
	return total
}

// memScope is the accounting state at the start of a call.
type memScope struct {
	temp, total, moved int64
}

// memEnter opens the accounting scope of a call. bound are the argument
// values the callee binds to variables of its own frame: fresh (unshared)
// ones stop being values in flight, since the workspace walk now reaches
// them.
func (in *Interp) memEnter(bound []value.Value) memScope {
	b := &in.budget
	sc := memScope{temp: b.Temp(), total: b.Total()}
	for _, a := range bound {
		if a == nil || value.IsShared(a) {
			continue
		}
		if n := value.SizeOf(a, 16); n != math.MaxInt64 {
			sc.moved += n
		}
	}
	if sc.moved > sc.temp {
		sc.moved = sc.temp
	}
	sc.temp -= sc.moved
	b.SetTemp(sc.temp)
	return sc
}

// memLeave closes the scope: of everything the call allocated only its
// results are still in flight.
func (in *Interp) memLeave(sc memScope, out []value.Value) {
	b := &in.budget
	raw := b.Total() - sc.total + sc.moved
	if raw <= 0 || len(out) == 0 {
		b.SetTemp(sc.temp)
		return
	}
	if m := measureVals(out); m < raw {
		raw = m
	}
	b.SetTemp(sc.temp + raw)
}

// memLeaveBuiltin is memLeave for a built-in, with a safety net: storage
// a built-in allocated by itself (a plain make wrapped with value.New)
// without charging it is charged now, after the fact, when it shows up in
// a fresh (unshared) result.
func (in *Interp) memLeaveBuiltin(sc memScope, out []value.Value) error {
	b := &in.budget
	raw := b.Total() - sc.total
	var fresh int64
	for _, v := range out {
		if v == nil || value.IsShared(v) {
			continue
		}
		if n := value.SizeOf(v, 64); n != math.MaxInt64 {
			fresh += n
		}
	}
	if fresh > raw {
		if err := b.Charge(fresh - raw); err != nil {
			in.memLeave(sc, nil)
			return outOfMemory()
		}
	}
	in.memLeave(sc, out)
	return nil
}

// ----- unwinding after a rejected allocation -----

// evalState is what a rejected allocation (a panic raised inside package
// value, see value.AllocPanicError) may leave inconsistent while it
// unwinds through the evaluator.
type evalState struct {
	nframes  int
	cur      *frame
	ends     []endCtx
	nest     int
	hostNest int
	freeze   int
	nscripts int
	pos      token.Pos
	temp     int64
	loopTemp int64
}

func (in *Interp) saveState() evalState {
	return evalState{nframes: len(in.frames), cur: in.cur, ends: in.ends, nest: in.nest,
		hostNest: in.hostNest, freeze: in.cur.freeze, nscripts: len(in.cur.scripts),
		pos: in.cur.pos, temp: in.budget.Temp(), loopTemp: in.loopTemp}
}

func (in *Interp) restoreState(st evalState) {
	for i := st.nframes; i < len(in.frames); i++ {
		in.frames[i] = nil
	}
	if st.nframes <= len(in.frames) {
		in.frames = in.frames[:st.nframes]
	}
	in.cur = st.cur
	in.ends = st.ends
	in.nest = st.nest
	in.hostNest = st.hostNest
	in.cur.freeze = st.freeze
	if st.nscripts <= len(in.cur.scripts) {
		in.cur.scripts = in.cur.scripts[:st.nscripts]
	}
	in.cur.pos = st.pos
	in.pendingIgnored = nil
	in.budget.SetTemp(st.temp)
	in.loopTemp = st.loopTemp
}

// allocError converts a recovered panic value into the Octave error of a
// rejected allocation; ok is false for any other panic.
func allocError(r any) (*Error, bool) {
	err, ok := value.AllocPanicError(r)
	if !ok {
		return nil, false
	}
	if _, isAlloc := err.(*value.Error); isAlloc {
		return outOfMemory(), true
	}
	// A stop request relayed by package value: the error of poll.
	return AsError(err), true
}

// displayTo prints v under name to the output writer. The text is
// streamed, so an output limit ends the formatting of a huge value early.
func (in *Interp) displayTo(name string, v value.Value) error {
	return display.Display(in.out, name, v, in.dispOpts)
}

// TopLevel returns the frame of the top-level statement that was running
// when the error was raised: the statement of the source given to
// EvalString, whatever functions it called. ok is false when the error
// has no stack.
func (e *Error) TopLevel() (f Frame, ok bool) {
	if len(e.Stack) == 0 {
		return Frame{}, false
	}
	return e.Stack[len(e.Stack)-1], true
}

// Innermost returns the frame the error was raised in: the statement of
// the innermost function (or of the top-level code when no function was
// running). ok is false when the error has no stack.
func (e *Error) Innermost() (f Frame, ok bool) {
	if len(e.Stack) == 0 {
		return Frame{}, false
	}
	return e.Stack[0], true
}
