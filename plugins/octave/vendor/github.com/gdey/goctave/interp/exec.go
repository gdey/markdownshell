package interp

import (
	"fmt"
	"runtime"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// ctrl is the control-flow signal a statement produces.
type ctrl uint8

const (
	ctrlNone ctrl = iota
	ctrlBreak
	ctrlContinue
	ctrlReturn
)

// step accounts for one statement or loop iteration and enforces the step
// limit, the output limit and cancellation.
func (in *Interp) step() error {
	in.steps++
	if in.limits.MaxSteps > 0 && in.steps > in.limits.MaxSteps {
		return &Error{Message: fmt.Sprintf("step limit exceeded (%d steps)", in.limits.MaxSteps),
			fatal: true, cause: ErrStepLimit}
	}
	if in.outTripped {
		return &Error{Message: fmt.Sprintf("output limit exceeded (%d bytes)", in.limits.MaxOutputBytes),
			fatal: true, cause: ErrOutputLimit}
	}
	if in.steps&0xff == 0 {
		if err := in.ctx.Err(); err != nil {
			return in.cancelErr(err)
		}
		if yieldEvery != 0 && in.steps&(yieldEvery-1) == 0 {
			runtime.Gosched()
		}
	}
	return nil
}

// poll is the check behind Poll.
func (in *Interp) poll() error {
	if in.outTripped {
		return &Error{Message: fmt.Sprintf("output limit exceeded (%d bytes)", in.limits.MaxOutputBytes),
			fatal: true, cause: ErrOutputLimit}
	}
	if err := in.ctx.Err(); err != nil {
		return in.cancelErr(err)
	}
	return nil
}

func (in *Interp) cancelErr(err error) *Error {
	return &Error{Message: "evaluation interrupted: " + err.Error(), fatal: true, cause: err}
}

// decorate converts an error to *Error, records the call stack the first
// time the error is seen and updates the lasterr state.
func (in *Interp) decorate(err error) *Error {
	e := AsError(err)
	if e.Stack == nil {
		e.Stack = in.captureStack()
		if !e.fatal {
			in.lastErr = e
		}
	}
	return e
}

// execFile runs the statements of a parsed file in the current scope.
// Function definitions are installed as command-line functions: the first
// definition of each name before anything runs (so a script may call a
// function defined further down), and every definition again when
// execution reaches it (so later definitions replace earlier ones).
func (in *Interp) execFile(f *ast.File) error {
	seen := make(map[string]bool, len(f.Functions))
	for _, d := range f.Functions {
		if !seen[d.Name] {
			seen[d.Name] = true
			if _, exists := in.userFuncs[d.Name]; !exists {
				in.defineCommandLine(d, f.Name)
			}
		}
	}
	top := in.topUnit
	in.topUnit = false
	for _, s := range f.Body {
		var info StatementInfo
		if top {
			// Cancellation is honoured between top-level statements even
			// when the statements themselves are trivial.
			if err := in.ctx.Err(); err != nil {
				return in.cancelErr(err)
			}
			sp := s.Span()
			info = StatementInfo{File: f.Name, Line: sp.Start.Line, Col: sp.Start.Col,
				EndLine: sp.End.Line, EndCol: sp.End.Col}
			in.topLine = info.Line
			if in.stmtBefore != nil {
				in.stmtBefore(info)
			}
		}
		if d, ok := s.(*ast.FunctionDef); ok {
			in.defineCommandLine(d, f.Name)
			if top && in.stmtAfter != nil {
				in.stmtAfter(info)
			}
			continue
		}
		c, err := in.execStmt(s)
		if top && in.stmtAfter != nil {
			in.stmtAfter(info)
		}
		if err != nil {
			return err
		}
		if c == ctrlReturn {
			break
		}
	}
	return nil
}

func (in *Interp) execBlock(stmts []ast.Stmt) (ctrl, error) {
	for _, s := range stmts {
		c, err := in.execStmt(s)
		if err != nil || c != ctrlNone {
			return c, err
		}
	}
	return ctrlNone, nil
}

func (in *Interp) execStmt(s ast.Stmt) (ctrl, error) {
	if err := in.step(); err != nil {
		return ctrlNone, err
	}
	if in.cur.freeze == 0 {
		if es, ok := s.(*ast.ExprStmt); ok {
			in.cur.pos = exprPos(es.X)
		} else {
			in.cur.pos = s.Span().Start
		}
	}
	if f := in.cur; f.noGuard > 0 && f.freeze == 0 && len(f.scripts) == f.noGuardScripts {
		return in.execStmtHoisted(s)
	}
	if in.memOn {
		// Values in flight do not outlive the statement that made them.
		t0 := in.budget.Temp()
		c, err := in.execStmtGuarded(s)
		in.budget.SetTemp(t0)
		if err != nil {
			return ctrlNone, in.decorate(err)
		}
		return c, nil
	}
	c, err := in.execStmtGuarded(s)
	if err != nil {
		return ctrlNone, in.decorate(err)
	}
	return c, nil
}

// execStmtHoisted is the rest of execStmt for a statement covered by a
// loop guard (hoistGuard): no guard of its own, which under WebAssembly
// costs as much as a simple statement. Should the statement fail with a
// rejected allocation, the loop guard restores the state the statement
// started with (the loop's, but for the statement's position, which
// stmtPos keeps) and reports the error at the statement, exactly as the
// statement's own guard would have.
func (in *Interp) execStmtHoisted(s ast.Stmt) (ctrl, error) {
	f := in.cur
	prev := f.stmtPos
	f.stmtPos = f.pos
	var c ctrl
	var err error
	if in.memOn {
		t0 := in.budget.Temp()
		c, err = in.execStmt1(s)
		in.budget.SetTemp(t0)
	} else {
		c, err = in.execStmt1(s)
	}
	f.stmtPos = prev
	if err != nil {
		return ctrlNone, in.decorate(err)
	}
	return c, nil
}

// hoistGuard runs a loop under one guard for all the statements of its
// body (see execStmtHoisted). The body must consist of statements that
// only pass errors on (hoistable), so that an error caught here, at the
// loop, is what the failing statement's own guard would have produced
// and passed up to the loop.
func (in *Interp) hoistGuard(run func() (ctrl, error)) (c ctrl, err error) {
	st := in.saveState()
	f := in.cur
	savedScripts, savedPos := f.noGuardScripts, f.stmtPos
	f.noGuard++
	f.noGuardScripts = len(f.scripts)
	f.stmtPos = f.pos
	defer func() {
		f.noGuard--
		f.noGuardScripts = savedScripts
		failed := f.stmtPos
		f.stmtPos = savedPos
		if r := recover(); r != nil {
			e, ok := allocError(r)
			if !ok {
				panic(r)
			}
			in.restoreState(st)
			in.cur.pos = failed
			c, err = ctrlNone, in.decorate(e)
		}
	}()
	return run()
}

// hoistable reports whether every statement of body (recursively) only
// passes the errors of its parts on, so a loop over body may use
// hoistGuard. try and unwind_protect act on errors; the other excluded
// statements are rare in loops.
func hoistable(body []ast.Stmt) bool {
	for _, s := range body {
		switch s := s.(type) {
		case *ast.AssignStmt, *ast.ExprStmt, *ast.IncDecStmt, *ast.BreakStmt, *ast.ContinueStmt, *ast.ReturnStmt:
		case *ast.IfStmt:
			for _, cl := range s.Clauses {
				if !hoistable(cl.Body) {
					return false
				}
			}
			if !hoistable(s.Else) {
				return false
			}
		case *ast.WhileStmt:
			if !hoistable(s.Body) {
				return false
			}
		case *ast.ForStmt:
			if !hoistable(s.Body) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// execStmtGuarded is execStmt1 that turns a rejected allocation (which
// package value signals with a panic when it has no error result to use)
// into the Octave out-of-memory error of the statement.
func (in *Interp) execStmtGuarded(s ast.Stmt) (c ctrl, err error) {
	st := in.saveState()
	defer func() {
		if r := recover(); r != nil {
			e, ok := allocError(r)
			if !ok {
				panic(r)
			}
			in.restoreState(st)
			c, err = ctrlNone, e
		}
	}()
	return in.execStmt1(s)
}

func (in *Interp) execStmt1(s ast.Stmt) (ctrl, error) {
	if c := compiledStmt(s); c != nil {
		return c(in)
	}
	switch s := s.(type) {
	case *ast.ExprStmt:
		return ctrlNone, in.execExprStmt(s)
	case *ast.AssignStmt:
		_, err := in.execAssign(s.LHS, s.Bracketed, s.Op, s.RHS, !s.Suppressed)
		return ctrlNone, err
	case *ast.IncDecStmt:
		return ctrlNone, in.execIncDec(s.X, s.Op, s.Prefix, !s.Suppressed)
	case *ast.IfStmt:
		for _, cl := range s.Clauses {
			ok, err := in.evalCond(cl.Cond, true)
			if err != nil {
				return ctrlNone, err
			}
			if ok {
				return in.execBlock(cl.Body)
			}
		}
		return in.execBlock(s.Else)
	case *ast.WhileStmt:
		return in.execWhile(s)
	case *ast.DoUntilStmt:
		return in.execDoUntil(s)
	case *ast.ForStmt:
		return in.execFor(s)
	case *ast.SwitchStmt:
		return in.execSwitch(s)
	case *ast.BreakStmt:
		return ctrlBreak, nil
	case *ast.ContinueStmt:
		return ctrlContinue, nil
	case *ast.ReturnStmt:
		return ctrlReturn, nil
	case *ast.DeclStmt:
		return ctrlNone, in.execDecl(s)
	case *ast.TryStmt:
		return in.execTry(s)
	case *ast.UnwindProtectStmt:
		return in.execUnwind(s)
	case *ast.CommandStmt:
		return ctrlNone, in.execCommand(s)
	case *ast.FunctionDef:
		if in.cur.fn == nil && !in.cur.isAnon {
			file, _, _ := in.CurrentPos()
			in.defineCommandLine(s, file)
		}
		return ctrlNone, nil
	case *ast.Classdef:
		return ctrlNone, &Error{Identifier: "Octave:not-implemented", Message: "classdef is not implemented"}
	}
	return ctrlNone, Errorf("", "internal error: unknown statement %T", s)
}

// show prints an unsuppressed result.
func (in *Interp) show(name string, v value.Value) error {
	if v == nil {
		return nil
	}
	// The value itself carries the display hints Octave needs
	// ((*value.Array).IsRange / RangeParams / IsDiagMatrix), so package
	// display can read them without an extra option.
	if in.dispHook != nil {
		in.dispHook(DisplayInfo{Name: name, Value: value.Share(v), Line: in.topLine})
	}
	err := in.displayTo(name, v)
	if in.dispDone != nil {
		in.dispDone(DisplayInfo{Name: name, Value: value.Share(v), Line: in.topLine})
	}
	return err
}

// Display prints v the way an unsuppressed statement "name = ..." does,
// to the output writer, honouring the display options.
func (in *Interp) Display(name string, v value.Value) error { return in.show(name, v) }

func (in *Interp) execExprStmt(s *ast.ExprStmt) error {
	// A bare variable, also in parentheses, is displayed under its name.
	bare := s.X
	for {
		p, ok := bare.(*ast.ParenExpr)
		if !ok {
			break
		}
		bare = p.X
	}
	if id, ok := bare.(*ast.Ident); ok {
		if v, ok := in.cur.get(id.Name); ok {
			if s.Suppressed {
				return nil
			}
			return in.show(id.Name, v)
		}
	}
	switch x := s.X.(type) {
	case *ast.AssignExpr:
		_, err := in.execAssign(x.LHS, x.Bracketed, x.Op, x.RHS, !s.Suppressed)
		return err
	case *ast.PostfixExpr:
		if x.Op == token.Inc || x.Op == token.Dec {
			return in.execIncDec(x.X, x.Op, false, !s.Suppressed)
		}
	case *ast.UnaryExpr:
		if x.Op == token.Inc || x.Op == token.Dec {
			return in.execIncDec(x.X, x.Op, true, !s.Suppressed)
		}
	}
	vals, err := in.evalMulti(s.X, 0)
	if err != nil {
		return err
	}
	for _, v := range vals {
		if v == nil {
			continue
		}
		in.cur.set("ans", v)
		if !s.Suppressed {
			if err := in.show("ans", v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (in *Interp) execCommand(s *ast.CommandStmt) error {
	args := make([]value.Value, len(s.Args))
	for i, a := range s.Args {
		args[i] = value.Str(a.Value)
	}
	name := s.Name.Name
	if _, isVar := in.cur.get(name); isVar {
		return Errorf("", "variable \"%s\" used as function in command style expression\nCheck whitespace around potential binary operator.", name)
	}
	// An empty quoted word ('') contributes no argument.
	n := 0
	for i, a := range s.Args {
		if a.Value == "" {
			continue
		}
		args[n] = args[i]
		n++
	}
	args = args[:n]
	ref, ok := in.lookupFunc(name)
	if !ok {
		return in.undefinedAt(s.Name)
	}
	vals, err := in.call(ref, args, 0, nil)
	if err != nil {
		return err
	}
	if len(vals) > 0 && vals[0] != nil {
		in.cur.set("ans", vals[0])
		if !s.Suppressed {
			return in.show("ans", vals[0])
		}
	}
	return nil
}

func (in *Interp) execWhile(s *ast.WhileStmt) (ctrl, error) {
	t0 := in.budget.Temp()
	for {
		if err := in.step(); err != nil {
			return ctrlNone, err
		}
		in.budget.SetTemp(t0)
		ok, err := in.evalCond(s.Cond, true)
		if err != nil {
			return ctrlNone, err
		}
		if !ok {
			return ctrlNone, nil
		}
		c, err := in.execBlock(s.Body)
		if err != nil {
			return ctrlNone, err
		}
		switch c {
		case ctrlBreak:
			return ctrlNone, nil
		case ctrlReturn:
			return c, nil
		}
	}
}

func (in *Interp) execDoUntil(s *ast.DoUntilStmt) (ctrl, error) {
	t0 := in.budget.Temp()
	for {
		if err := in.step(); err != nil {
			return ctrlNone, err
		}
		in.budget.SetTemp(t0)
		c, err := in.execBlock(s.Body)
		if err != nil {
			return ctrlNone, err
		}
		switch c {
		case ctrlBreak:
			return ctrlNone, nil
		case ctrlReturn:
			return c, nil
		}
		ok, err := in.evalCond(s.Cond, false)
		if err != nil {
			return ctrlNone, err
		}
		if ok {
			return ctrlNone, nil
		}
	}
}

// loopBody runs one iteration body; done reports that the loop must stop.
func (in *Interp) loopBody(body []ast.Stmt) (c ctrl, done bool, err error) {
	if err := in.step(); err != nil {
		return ctrlNone, true, err
	}
	if in.memOn {
		// What one iteration left in flight is gone at the next: only the
		// loop's iterator value stays (counted when the first iteration
		// starts; the loop variable itself lives in the workspace).
		if in.loopTemp < 0 {
			in.loopTemp = in.budget.Temp()
		}
		t0 := in.loopTemp
		defer in.budget.SetTemp(t0)
	}
	c, err = in.execBlock(body)
	if err != nil {
		return ctrlNone, true, err
	}
	switch c {
	case ctrlBreak:
		return ctrlNone, true, nil
	case ctrlReturn:
		return ctrlReturn, true, nil
	}
	return ctrlNone, false, nil
}

// loopBlock is loopBody for a compiled body.
func (in *Interp) loopBlock(b *cblock) (c ctrl, done bool, err error) {
	if err := in.step(); err != nil {
		return ctrlNone, true, err
	}
	if in.memOn {
		if in.loopTemp < 0 {
			in.loopTemp = in.budget.Temp()
		}
		t0 := in.loopTemp
		defer in.budget.SetTemp(t0)
	}
	c, err = in.runBlock(b)
	if err != nil {
		return ctrlNone, true, err
	}
	switch c {
	case ctrlBreak:
		return ctrlNone, true, nil
	case ctrlReturn:
		return ctrlReturn, true, nil
	}
	return ctrlNone, false, nil
}

func (in *Interp) execFor(s *ast.ForStmt) (ctrl, error) {
	saved := in.loopTemp
	in.loopTemp = -1
	var c ctrl
	var err error
	if fi := forInfoOf(s); fi.hoist && in.cur.noGuard == 0 {
		c, err = in.hoistGuard(func() (ctrl, error) { return in.execFor1(s) })
	} else {
		c, err = in.execFor1(s)
	}
	in.loopTemp = saved
	return c, err
}

// forInfo is what a for loop computes once: whether its body may run
// under a loop guard, and the compiled body.
type forInfo struct {
	hoist bool
	body  *cblock
	off   bool // compileOff when computed (tests switch it)
}

func forInfoOf(s *ast.ForStmt) *forInfo {
	if fi, ok := s.EvalCache().(*forInfo); ok && fi.off == compileOff {
		return fi
	}
	fi := &forInfo{hoist: hoistable(s.Body) && !compileOff, body: compileBlock(s.Body), off: compileOff}
	s.SetEvalCache(fi)
	return fi
}

func (in *Interp) execFor1(s *ast.ForStmt) (ctrl, error) {
	body := forInfoOf(s).body
	if len(s.Vars) == 2 {
		return in.execForStruct(s)
	}
	if len(s.Vars) != 1 {
		return ctrlNone, Errorf("", "invalid for loop")
	}
	target := s.Vars[0]
	setVar := func(v value.Value) error { return in.assignTo(target, v, false) }
	setNum := func(x float64) error { return setVar(value.Scalar(x)) }
	if id, ok := target.(*ast.Ident); ok {
		setVar = func(v value.Value) error { in.cur.setID(id, v); return nil }
		// The loop variable's scalar is reused while nothing else refers
		// to it.
		if !compileOff {
			setNum = func(x float64) error { in.storeScalar(id, cres{f: x, k: kNum}); return nil }
		}
	}

	iter := s.Iter
	for {
		p, ok := iter.(*ast.ParenExpr)
		if !ok {
			break
		}
		iter = p.X
	}
	// Lazy numeric range: no materialisation.
	if r, ok := iter.(*ast.RangeExpr); ok {
		base, step, limit, lazy, err := in.rangeParts(r)
		if err != nil {
			return ctrlNone, err
		}
		if lazy {
			n := value.RangeLen(base, step, limit)
			if n <= 0 {
				empty, _ := value.Reshape(value.Empty(), 1, 0)
				return ctrlNone, setVar(empty)
			}
			for k := 0.0; k < n; k++ {
				if err := setNum(value.RangeElem(base, step, int(k))); err != nil {
					return ctrlNone, err
				}
				c, done, err := in.loopBlock(body)
				if done || err != nil {
					return c, err
				}
			}
			return ctrlNone, nil
		}
	}

	v, err := in.eval(s.Iter)
	if err != nil {
		return ctrlNone, err
	}
	if _, isFH := v.(*value.FuncHandle); isFH {
		p := s.Span().Start
		return ctrlNone, Errorf("", "invalid type in for loop expression near line %d, column %d", p.Line, p.Col)
	}
	dims := v.Dims()
	rows := dims[0]
	cols := 1
	for _, d := range dims[1:] {
		cols *= d
	}
	if cols == 0 || (rows == 0 && len(dims) == 2 && dims[1] == 0) {
		return ctrlNone, setVar(v)
	}
	if rows == 1 && cols == 1 {
		if err := setVar(v); err != nil {
			return ctrlNone, err
		}
		c, _, err := in.loopBlock(body)
		return c, err
	}
	// Fast path: real double row vector.
	if a, ok := v.(*value.Array); ok && rows == 1 && len(dims) == 2 && a.Class() == value.Double && !a.IsComplex() {
		xs := a.Float64s()
		for _, x := range xs {
			if err := setNum(x); err != nil {
				return ctrlNone, err
			}
			c, done, err := in.loopBlock(body)
			if done || err != nil {
				return c, err
			}
		}
		return ctrlNone, nil
	}
	if len(dims) > 2 {
		v, err = value.Reshape(v, rows, cols)
		if err != nil {
			return ctrlNone, err
		}
	}
	idx := []value.Idx{value.Colon(), value.Colon()}
	for j := 1; j <= cols; j++ {
		idx[1] = value.IdxInt(j)
		col, err := value.Index(v, idx)
		if err != nil {
			return ctrlNone, err
		}
		if err := setVar(col); err != nil {
			return ctrlNone, err
		}
		c, done, err := in.loopBlock(body)
		if done || err != nil {
			return c, err
		}
	}
	return ctrlNone, nil
}

// execForStruct runs "for [val, key] = s".
func (in *Interp) execForStruct(s *ast.ForStmt) (ctrl, error) {
	v, err := in.eval(s.Iter)
	if err != nil {
		return ctrlNone, err
	}
	st, ok := v.(*value.Struct)
	if !ok {
		return ctrlNone, Errorf("", "in statement 'for [X, Y] = VAL', VAL must be a structure")
	}
	for _, key := range st.Fields() {
		var val value.Value
		if st.Numel() == 1 {
			val, _ = st.Get(key)
		} else {
			vals, err := value.GetField(st, key)
			if err != nil {
				return ctrlNone, err
			}
			val = value.CellFrom(st.Dims(), vals)
		}
		if err := in.assignTo(s.Vars[0], val, false); err != nil {
			return ctrlNone, err
		}
		if err := in.assignTo(s.Vars[1], value.Str(key), false); err != nil {
			return ctrlNone, err
		}
		c, done, err := in.loopBody(s.Body)
		if done || err != nil {
			return c, err
		}
	}
	return ctrlNone, nil
}

func (in *Interp) execSwitch(s *ast.SwitchStmt) (ctrl, error) {
	subj, err := in.eval(s.Subject)
	if err != nil {
		return ctrlNone, err
	}
	for _, cl := range s.Cases {
		label, err := in.eval(cl.Value)
		if err != nil {
			return ctrlNone, err
		}
		ok, err := switchMatch(subj, label)
		if err != nil {
			return ctrlNone, err
		}
		if ok {
			return in.execBlock(cl.Body)
		}
	}
	return in.execBlock(s.Default)
}

// switchMatch implements the case-label test. A cell label matches when
// any of its elements does. Two strings compare with strcmp semantics, two
// empty values match, and everything else is compared with == (so 'a'
// matches 97); values == is not defined for are an error.
func switchMatch(subj, label value.Value) (bool, error) {
	if c, ok := label.(*value.Cell); ok {
		for i := 0; i < c.Numel(); i++ {
			ok, err := switchMatch(subj, c.Peek(i))
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	}
	sa, ok1 := subj.(*value.Array)
	la, ok2 := label.(*value.Array)
	if !ok1 || !ok2 {
		_, err := value.Binary(value.OpEq, subj, label)
		if err != nil {
			return false, err
		}
		return false, nil
	}
	if sa.Class() == value.Char && la.Class() == value.Char {
		a, err1 := value.StringValue(sa)
		b, err2 := value.StringValue(la)
		if err1 == nil && err2 == nil {
			return a == b, nil
		}
	}
	if sa.Numel() == 0 || la.Numel() == 0 {
		return sa.Numel() == 0 && la.Numel() == 0, nil
	}
	if sa.Numel() != 1 && la.Numel() != 1 && !value.DimsEqual(sa.Dims(), la.Dims()) {
		return false, nil
	}
	r, err := value.Binary(value.OpEq, sa, la)
	if err != nil {
		return false, nil
	}
	return value.IsTrue(r)
}

func (in *Interp) execDecl(s *ast.DeclStmt) error {
	for _, d := range s.Decls {
		name := d.Name.Name
		var st *store
		if s.Kind == token.KwGlobal {
			st = in.globals
		} else {
			st = in.persistStore()
		}
		if cur, ok := in.cur.links[name]; ok && cur == st {
			continue // already declared in this scope
		}
		fresh := st.vars[name] == nil
		in.cur.link(name, st)
		if d.Init != nil && fresh {
			v, err := in.eval(d.Init)
			if err != nil {
				return err
			}
			st.vars[name] = value.Share(v)
		}
	}
	return nil
}

// persistStore returns the persistent-variable storage of the running
// function (a per-interpreter store for top-level code).
func (in *Interp) persistStore() *store {
	if fn := in.cur.fn; fn != nil {
		if fn.persist == nil {
			fn.persist = &store{vars: make(map[string]value.Value)}
		}
		return fn.persist
	}
	if in.basePersist == nil {
		in.basePersist = &store{vars: make(map[string]value.Value)}
	}
	return in.basePersist
}

func (in *Interp) execTry(s *ast.TryStmt) (ctrl, error) {
	nframes, nends := len(in.frames), len(in.ends)
	fr := in.cur
	nscripts, frozen := len(fr.scripts), fr.freeze
	c, err := in.execBlock(s.Body)
	if err == nil {
		return c, nil
	}
	e := in.decorate(err)
	if e.fatal {
		return ctrlNone, e
	}
	// Unwind to the frame of the try statement.
	in.frames = in.frames[:nframes]
	in.cur = in.frames[nframes-1]
	in.ends = in.ends[:nends]
	fr.scripts, fr.freeze = fr.scripts[:nscripts], frozen
	in.lastErr = e
	if s.Ident != nil {
		in.cur.set(s.Ident.Name, ErrorValue(e))
	}
	return in.execBlock(s.Catch)
}

func (in *Interp) execUnwind(s *ast.UnwindProtectStmt) (ctrl, error) {
	nframes, nends := len(in.frames), len(in.ends)
	fr := in.cur
	nscripts, frozen := len(fr.scripts), fr.freeze
	c, err := in.execBlock(s.Body)
	if err != nil {
		e := in.decorate(err)
		if e.fatal {
			return ctrlNone, e
		}
		in.frames = in.frames[:nframes]
		in.cur = in.frames[nframes-1]
		in.ends = in.ends[:nends]
		fr.scripts, fr.freeze = fr.scripts[:nscripts], frozen
		if _, cerr := in.execBlock(s.Cleanup); cerr != nil {
			return ctrlNone, cerr
		}
		return ctrlNone, e
	}
	c2, cerr := in.execBlock(s.Cleanup)
	if cerr != nil {
		return ctrlNone, cerr
	}
	if c2 != ctrlNone {
		return c2, nil
	}
	return c, nil
}

// ErrorValue converts an error into the value bound by "catch err": a
// struct with the fields message, identifier and stack (a struct array
// with file, name, line and column).
func ErrorValue(e *Error) value.Value {
	st := value.NewStruct()
	st.Set("message", value.Str(e.Message))
	st.Set("identifier", value.Str(e.Identifier))
	// Top-level code that did not come from a script file is not part of
	// Octave's stack.
	var frames []Frame
	for _, fr := range e.Stack {
		if fr.TraceName() != "" {
			frames = append(frames, fr)
		}
	}
	n := len(frames)
	stack := value.NewStructArray([]int{n, 1}, "file", "name", "line", "column")
	for i, fr := range frames {
		stack.SetAt(i, "file", value.Str(fr.File))
		stack.SetAt(i, "name", value.Str(fr.TraceName()))
		stack.SetAt(i, "line", value.Scalar(float64(fr.Line)))
		stack.SetAt(i, "column", value.Scalar(float64(fr.Column)))
	}
	st.Set("stack", stack)
	return st
}

// ErrorFromValue is the inverse of ErrorValue: it builds an error from a
// struct with message / identifier (/ stack) fields, as rethrow(err) and
// error(struct) need.
func ErrorFromValue(v value.Value) (*Error, bool) {
	st, ok := v.(*value.Struct)
	if !ok || st.Numel() != 1 {
		return nil, false
	}
	e := &Error{}
	if m, ok := st.Get("message"); ok {
		e.Message, _ = value.StringValue(m)
	} else {
		return nil, false
	}
	if id, ok := st.Get("identifier"); ok {
		e.Identifier, _ = value.StringValue(id)
	}
	if sv, ok := st.Get("stack"); ok {
		if ss, ok := sv.(*value.Struct); ok {
			for i := 0; i < ss.Numel(); i++ {
				var fr Frame
				if x, ok := ss.GetAt(i, "name"); ok {
					fr.Name, _ = value.StringValue(x)
				}
				if x, ok := ss.GetAt(i, "file"); ok {
					fr.File, _ = value.StringValue(x)
				}
				if x, ok := ss.GetAt(i, "line"); ok {
					if f, err := value.ScalarFloat(x); err == nil {
						fr.Line = int(f)
					}
				}
				if x, ok := ss.GetAt(i, "column"); ok {
					if f, err := value.ScalarFloat(x); err == nil {
						fr.Column = int(f)
					}
				}
				e.Stack = append(e.Stack, fr)
			}
		}
	}
	return e, true
}

// exprPos returns the position Octave reports for an expression
// statement: the start of its leftmost operand, looking through
// parentheses ("(1:3):(4:5)" is reported at the 1).
func exprPos(e ast.Expr) token.Pos {
	for {
		switch t := e.(type) {
		case *ast.ParenExpr:
			e = t.X
		case *ast.RangeExpr:
			e = t.Start
		case *ast.BinaryExpr:
			e = t.X
		case *ast.PostfixExpr:
			e = t.X
		default:
			return e.Span().Start
		}
	}
}

// execIncDec runs x++ / x-- / ++x / --x as a statement. Suppressed, it
// only updates x. Otherwise the value of the expression (the old value
// for the postfix forms, the new one for the prefix forms) is displayed
// as "ans", as Octave does.
func (in *Interp) execIncDec(target ast.Expr, op token.Kind, prefix, show bool) error {
	if !show {
		_, err := in.incDec(target, op, false)
		return err
	}
	var result value.Value
	if !prefix {
		if err := in.checkDefinedTarget(target, "in x++ or ++x, x must be defined first",
			"in x++ or ++x, x must be defined first"); err != nil {
			return err
		}
		old, err := in.eval(target)
		if err != nil {
			return err
		}
		result = old
	}
	nv, err := in.incDec(target, op, false)
	if err != nil {
		return err
	}
	if prefix {
		result = nv
	}
	in.cur.set("ans", value.Share(result))
	return in.show("ans", result)
}
