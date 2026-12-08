package interp

import (
	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// Compiled statements.
//
// The hottest statements of numeric scripts (simple assignments, if and
// while) are compiled once into Go closures, cached on their syntax node,
// and run by execStmt1 in place of the tree walk. Their expressions keep
// real double and logical scalars unboxed: x = a*b + c computes in float64
// and, when x already holds a scalar no one else refers to, writes the
// result into it, so a scalar loop allocates nothing per step. Everything
// outside the compiled subset (calls, indexing, matrices, strings, cs-lists,
// any operand that is not a real scalar) goes through the tree walker's own
// functions, so behaviour, errors and their order are the tree walker's.
//
// A compiled form depends only on its syntax node: parsed files may be
// shared between interpreters, and each run reads the interpreter it is
// given.

// cres is the result of a compiled expression: a value (k == kVal), or a
// real double (kNum) or logical (kBool, f is 0 or 1) scalar kept unboxed
// in f. An unboxed result may still have its box at hand in v: the value
// of a variable (own false: it must be marked shared where it is kept,
// as the tree walker does) or the fresh result of an ordinary evaluation
// (own true), so boxing it again allocates nothing.
type cres struct {
	v   value.Value
	f   float64
	k   uint8
	own bool
	// free: v is the output of a user function call, held by no one
	// else, so it may go back to the free list once its number is used.
	free bool
}

const (
	kVal uint8 = iota
	kNum
	kBool
)

// box returns r as a value.
func (r cres) box() value.Value {
	switch {
	case r.k == kVal || r.own:
		return r.v
	case r.v != nil:
		return value.Share(r.v)
	case r.k == kNum:
		return value.Scalar(r.f)
	}
	return value.BoolScalar(r.f != 0)
}

// argBox is boxIn for an argument of a user function: a variable's scalar
// is copied rather than shared, so the variable can still be updated in
// place after the call (the copy goes back to the free list when the
// callee's frame ends).
func (r cres) argBox(in *Interp) value.Value {
	if r.k == kNum && !r.own {
		return in.newScalar(r.f)
	}
	return r.boxIn(in)
}

// boxIn is box taking a new scalar from in's free list.
func (r cres) boxIn(in *Interp) value.Value {
	if r.k == kNum && r.v == nil {
		return in.newScalar(r.f)
	}
	return r.box()
}

// unbox turns a value result that is a real double scalar into kNum.
func (r cres) unbox() cres {
	if r.k == kVal {
		if f, ok := value.ScalarF64(r.v); ok {
			return cres{v: r.v, f: f, k: kNum, own: true, free: r.free}
		}
	}
	return r
}

type cexpr func(in *Interp) (cres, error)

// maxCompileDepth bounds the depth of compiled expressions, so compiled
// code never recurses deeply (deeper expressions run on the tree walker,
// which accounts for nesting).
const maxCompileDepth = 32

// compileExpr returns the compiled form of e, or nil when e (at its root)
// is outside the compiled subset: number literals, variables, and the
// arithmetic and comparison operators applied to compiled operands.
// Operands outside the subset are evaluated by in.eval.
func compileExpr(e ast.Expr, depth int) cexpr {
	if depth > maxCompileDepth {
		return nil
	}
	switch e := e.(type) {
	case *ast.Number:
		// Exactly the literals numberValue makes a double scalar of.
		if e.IsImag || e.Base != 10 || (e.IsInt && e.Exact && e.Uint >= 1<<53) {
			return nil
		}
		r := cres{f: e.Value, k: kNum}
		return func(*Interp) (cres, error) { return r, nil }
	case *ast.Ident:
		return func(in *Interp) (cres, error) {
			if v, ok := in.cur.getID(e); ok {
				if f, ok := value.ScalarF64(v); ok {
					return cres{v: v, f: f, k: kNum}, nil
				}
				return cres{v: value.Share(v)}, nil
			}
			v, err := in.eval(e)
			return cres{v: v}, err
		}
	case *ast.ParenExpr:
		return compileExpr(e.X, depth+1)
	case *ast.UnaryExpr:
		if e.Op != token.Minus && e.Op != token.Not {
			return nil
		}
		x := compileExpr(e.X, depth+1)
		if x == nil {
			return nil
		}
		return compileUnary(e.Op, x)
	case *ast.BinaryExpr:
		return compileBinary(e, depth)
	case *ast.IndexExpr:
		return compileCall(e, depth)
	}
	return nil
}

// compileCall compiles f(args) by name. At run time, when f is not a
// variable, it is resolved once: a built-in with a scalar form is called
// on real double scalar arguments without allocating (the arguments must
// then be side-effect free, see compilePure), a user function is called
// with the arguments and its output in stack buffers (userCall), and
// anything else is left to eval.
func compileCall(e *ast.IndexExpr, depth int) cexpr {
	id, ok := e.X.(*ast.Ident)
	if !ok || e.Kind != ast.IndexParen || len(e.Args) > 8 {
		return nil
	}
	var pargs []cpure
	if n := len(e.Args); n >= 1 && n <= 2 {
		pargs = make([]cpure, n)
		for i, a := range e.Args {
			if pargs[i] = compilePure(a, depth+1); pargs[i] == nil {
				pargs = nil
				break
			}
		}
	}
	// User-call arguments: compiled when their root is an expression
	// evalInto would hand to eval anyway (a single value), otherwise
	// evaluated by evalArgs' own code (variables, calls, cs-lists, ":").
	uargs := make([]cexpr, len(e.Args))
	for i, a := range e.Args {
		switch a.(type) {
		case *ast.Number, *ast.BinaryExpr, *ast.UnaryExpr, *ast.ParenExpr:
			uargs[i] = compileExpr(a, depth+1)
		}
	}
	return func(in *Interp) (cres, error) {
		if _, isVar := in.cur.getID(id); !isVar {
			if ref, ok := in.lookupFuncAt(id); ok {
				if s := ref.scalar; s != nil && pargs != nil {
					if x, ok := scalarCall(in, s, pargs); ok {
						return cres{f: x, k: kNum}, nil
					}
				}
				if ref.user != nil && ref.builtin == nil {
					// eval and evalChain each count a level of nesting.
					in.nest += 2
					r, err := in.userCall(e, ref.user, uargs)
					in.nest -= 2
					return r, err
				}
			}
		}
		v, err := in.eval(e)
		return cres{v: v}, err
	}
}

// scalarCall calls the scalar form s on the values of args, or reports
// false (having done nothing) when it does not apply.
func scalarCall(in *Interp, s *scalarFn, args []cpure) (float64, bool) {
	if len(args) == 1 {
		if s.f1 == nil {
			return 0, false
		}
		x, ok := args[0](in)
		if !ok {
			return 0, false
		}
		return s.f1(x)
	}
	if s.f2 == nil {
		return 0, false
	}
	x, ok := args[0](in)
	if !ok {
		return 0, false
	}
	y, ok := args[1](in)
	if !ok {
		return 0, false
	}
	return s.f2(x, y)
}

// userCall is the call of a compiled user-function call node.
func (in *Interp) userCall(e *ast.IndexExpr, fn *Function, args []cexpr) (cres, error) {
	{
		if in.nest > maxEvalNest {
			return cres{}, errEvalNest()
		}
		ignored := in.takeIgnored()
		var buf [8]value.Value
		vals := buf[:0]
		var err error
		for i, a := range e.Args {
			if c := args[i]; c != nil {
				var r cres
				if r, err = c(in); err != nil {
					return cres{}, err
				}
				vals = append(vals, r.argBox(in))
				continue
			}
			// evalArgs (not pure) via evalInto, written out so that the
			// buffer does not escape through the evaluator's recursion.
			switch a := a.(type) {
			case *ast.MagicColon:
				vals = append(vals, value.Str(":"))
				continue
			case *ast.Ident:
				if v, ok := in.cur.getID(a); ok {
					if x, ok := value.ScalarF64(v); ok {
						// The callee gets a scalar of its own, so the
						// caller's stays updatable in place.
						vals = append(vals, in.newScalar(x))
						continue
					}
					vals = append(vals, value.Share(v))
					continue
				}
			}
			switch a.(type) {
			case *ast.Ident, *ast.IndexExpr, *ast.FieldExpr:
				vs, err := in.evalChain(a, 1)
				if err != nil {
					return cres{}, err
				}
				vals = appendDefined(vals, vs)
			default:
				v, err := in.eval(a)
				if err != nil {
					return cres{}, err
				}
				vals = append(vals, v)
			}
		}
		v, err := in.callUser1(fn, vals, ignored)
		in.csList = false
		if err != nil {
			return cres{}, err
		}
		if v != nil {
			// A scalar output of a function with fixed outputs is held by
			// no one else once the callee's frame is gone.
			free := !(fn.varargout && len(fn.Def.Outputs) == 1) && value.OwnedScalarF64(v)
			return cres{v: v, free: free}, nil
		}
		return cres{}, errUndefinedRHS()
	}
}

// cpure is a compiled expression without side effects that yields a real
// double scalar, or ok == false (having done nothing) when the operands
// are not real double scalars, so the caller can evaluate the expression
// the ordinary way instead.
type cpure func(in *Interp) (float64, bool)

// compilePure compiles e into a cpure, or returns nil when e is not made of
// number literals, variables, + - * / .* ./, unary minus and calls of
// built-ins with a scalar form.
func compilePure(e ast.Expr, depth int) cpure {
	if depth > maxCompileDepth {
		return nil
	}
	switch e := e.(type) {
	case *ast.Number:
		if e.IsImag || e.Base != 10 || (e.IsInt && e.Exact && e.Uint >= 1<<53) {
			return nil
		}
		f := e.Value
		return func(*Interp) (float64, bool) { return f, true }
	case *ast.Ident:
		return func(in *Interp) (float64, bool) {
			v, ok := in.cur.getID(e)
			if !ok {
				return 0, false
			}
			return value.ScalarF64(v)
		}
	case *ast.ParenExpr:
		return compilePure(e.X, depth+1)
	case *ast.UnaryExpr:
		if e.Op != token.Minus {
			return nil
		}
		x := compilePure(e.X, depth+1)
		if x == nil {
			return nil
		}
		return func(in *Interp) (float64, bool) {
			f, ok := x(in)
			return -f, ok
		}
	case *ast.BinaryExpr:
		op, ok := lookupBinOp(e.Op)
		if !ok {
			return nil
		}
		switch op {
		case value.OpAdd, value.OpSub, value.OpMul, value.OpElMul, value.OpDiv, value.OpElDiv:
		default:
			return nil
		}
		x, y := compilePure(e.X, depth+1), compilePure(e.Y, depth+1)
		if x == nil || y == nil {
			return nil
		}
		return func(in *Interp) (float64, bool) {
			p, ok := x(in)
			if !ok {
				return 0, false
			}
			q, ok := y(in)
			if !ok || !in.scalarOpDirect(op) {
				return 0, false
			}
			switch op {
			case value.OpAdd:
				return p + q, true
			case value.OpSub:
				return p - q, true
			case value.OpMul, value.OpElMul:
				return p * q, true
			}
			return p / q, true
		}
	case *ast.IndexExpr:
		return compilePureCall(e, depth)
	}
	return nil
}

// compilePureCall compiles f(x) or f(x, y) for a built-in f with a scalar
// form: at run time f must not be a variable and must resolve to such a
// built-in, and the arguments must be real double scalars.
func compilePureCall(e *ast.IndexExpr, depth int) cpure {
	id, ok := e.X.(*ast.Ident)
	if !ok || e.Kind != ast.IndexParen || len(e.Args) < 1 || len(e.Args) > 2 {
		return nil
	}
	args := make([]cpure, len(e.Args))
	for i, a := range e.Args {
		if args[i] = compilePure(a, depth+1); args[i] == nil {
			return nil
		}
	}
	fn := func(in *Interp) *scalarFn {
		if _, isVar := in.cur.getID(id); isVar {
			return nil
		}
		ref, ok := in.lookupFuncAt(id)
		if !ok {
			return nil
		}
		return ref.scalar
	}
	if len(args) == 1 {
		a := args[0]
		return func(in *Interp) (float64, bool) {
			s := fn(in)
			if s == nil || s.f1 == nil {
				return 0, false
			}
			x, ok := a(in)
			if !ok {
				return 0, false
			}
			return s.f1(x)
		}
	}
	a, b := args[0], args[1]
	return func(in *Interp) (float64, bool) {
		s := fn(in)
		if s == nil || s.f2 == nil {
			return 0, false
		}
		x, ok := a(in)
		if !ok {
			return 0, false
		}
		y, ok := b(in)
		if !ok {
			return 0, false
		}
		return s.f2(x, y)
	}
}

func compileUnary(tok token.Kind, x cexpr) cexpr {
	op := value.OpUMinus
	if tok == token.Not {
		op = value.OpNot
	}
	return func(in *Interp) (cres, error) {
		r, err := x(in)
		if err != nil {
			return cres{}, err
		}
		r = r.unbox()
		if r.k != kVal {
			if op == value.OpUMinus {
				return cres{f: -r.f, k: kNum}, nil
			}
			if r.f == r.f { // ! of NaN is an error, left to value.Unary
				return cres{f: b2f(r.f == 0), k: kBool}, nil
			}
		}
		v, err := value.Unary(op, r.box())
		return cres{v: v}, err
	}
}

// operand compiles e, or evaluates it with in.eval when it is outside the
// compiled subset.
func operand(e ast.Expr, depth int) (cexpr, bool) {
	if c := compileExpr(e, depth); c != nil {
		return c, true
	}
	return func(in *Interp) (cres, error) {
		v, err := in.eval(e)
		return cres{v: v}, err
	}, false
}

func compileBinary(e *ast.BinaryExpr, depth int) cexpr {
	op, ok := lookupBinOp(e.Op)
	if !ok {
		return nil
	}
	switch op {
	case value.OpAdd, value.OpSub, value.OpMul, value.OpElMul, value.OpDiv, value.OpElDiv,
		value.OpLt, value.OpLe, value.OpGt, value.OpGe, value.OpEq, value.OpNe:
	default:
		return nil
	}
	x, okx := operand(e.X, depth+1)
	y, oky := operand(e.Y, depth+1)
	if !okx && !oky {
		return nil
	}
	general := func(in *Interp) (cres, error) {
		a, err := x(in)
		if err != nil {
			return cres{}, in.binaryLeftErr(e, op, err)
		}
		b, err := y(in)
		if err != nil {
			return cres{}, binaryRightErr(op, a.box(), err)
		}
		a, b = a.unbox(), b.unbox()
		if a.k != kVal && b.k != kVal && in.scalarOpDirect(op) {
			if a.free {
				in.freeScalar(a.v)
			}
			if b.free {
				in.freeScalar(b.v)
			}
			// The IEEE operation value.Binary performs on two scalars
			// (logical operands count as 0 and 1, results of arithmetic
			// on them are double).
			return scalarOp(op, a.f, b.f), nil
		}
		v, err := in.binaryValues(op, a.box(), b.box())
		return cres{v: v}, err
	}
	// Fused forms of the commonest shapes, a variable with a constant or
	// with another variable: one closure instead of three, which matters
	// under WebAssembly, where calls are costly. When the variables are
	// not real double scalars they do what general does.
	id, xIsID := e.X.(*ast.Ident)
	if xIsID {
		if c, ok := numLiteral(e.Y); ok {
			return func(in *Interp) (cres, error) {
				if v, ok := in.cur.getID(id); ok && in.scalarOpDirect(op) {
					if p, ok := value.ScalarF64(v); ok {
						return scalarOp(op, p, c), nil
					}
				}
				return general(in)
			}
		}
		if id2, ok := e.Y.(*ast.Ident); ok {
			return func(in *Interp) (cres, error) {
				if v, ok := in.cur.getID(id); ok && in.scalarOpDirect(op) {
					if p, ok := value.ScalarF64(v); ok {
						if w, ok := in.cur.getID(id2); ok {
							if q, ok := value.ScalarF64(w); ok {
								return scalarOp(op, p, q), nil
							}
						}
					}
				}
				return general(in)
			}
		}
	}
	return general
}

// numLiteral returns the value of a number literal that is a real double.
func numLiteral(e ast.Expr) (float64, bool) {
	n, ok := e.(*ast.Number)
	if !ok || n.IsImag || n.Base != 10 || (n.IsInt && n.Exact && n.Uint >= 1<<53) {
		return 0, false
	}
	return n.Value, true
}

// scalarOp is op (one compileBinary compiles) on two real double scalars.
func scalarOp(op value.Op, p, q float64) cres {
	switch op {
	case value.OpAdd:
		return cres{f: p + q, k: kNum}
	case value.OpSub:
		return cres{f: p - q, k: kNum}
	case value.OpMul, value.OpElMul:
		return cres{f: p * q, k: kNum}
	case value.OpDiv, value.OpElDiv:
		return cres{f: p / q, k: kNum}
	case value.OpLt:
		return cres{f: b2f(p < q), k: kBool}
	case value.OpLe:
		return cres{f: b2f(p <= q), k: kBool}
	case value.OpGt:
		return cres{f: b2f(p > q), k: kBool}
	case value.OpGe:
		return cres{f: b2f(p >= q), k: kBool}
	case value.OpEq:
		return cres{f: b2f(p == q), k: kBool}
	}
	return cres{f: b2f(p != q), k: kBool} // OpNe
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// cstmt is a compiled statement: execStmt1 for one statement.
type cstmt func(in *Interp) (ctrl, error)

// compileOff disables compiled statements (for tests comparing them with
// the tree walker).
var compileOff bool

// notCompiled marks a statement outside the compiled subset.
type notCompiled struct{}

// compiledStmt returns the compiled form of s, compiling it on first use,
// or nil.
func compiledStmt(s ast.Stmt) cstmt {
	if compileOff {
		return nil
	}
	var node interface {
		EvalCache() any
		SetEvalCache(any)
	}
	switch s := s.(type) {
	case *ast.AssignStmt:
		node = s
	case *ast.IfStmt:
		node = s
	case *ast.WhileStmt:
		node = s
	default:
		return nil
	}
	switch c := node.EvalCache().(type) {
	case cstmt:
		return c
	case notCompiled:
		return nil
	}
	c := compileStmt(s)
	if c == nil {
		node.SetEvalCache(notCompiled{})
		return nil
	}
	node.SetEvalCache(c)
	return c
}

func compileStmt(s ast.Stmt) cstmt {
	switch s := s.(type) {
	case *ast.AssignStmt:
		return compileAssign(s)
	case *ast.IfStmt:
		return compileIf(s)
	case *ast.WhileStmt:
		return compileWhile(s)
	}
	return nil
}

// compileAssign compiles "x = expr;" (the hot path of execAssign).
func compileAssign(s *ast.AssignStmt) cstmt {
	if !s.Suppressed || s.Bracketed || len(s.LHS) != 1 || s.Op != token.Assign {
		return nil
	}
	id, ok := s.LHS[0].(*ast.Ident)
	if !ok {
		return nil
	}
	rhs := compileExpr(s.RHS, 0)
	if rhs == nil {
		return nil
	}
	return func(in *Interp) (ctrl, error) {
		r, err := rhs(in)
		if err != nil {
			// evalRHS's handling of a cs-list on the right.
			v, err := rhsResult(nil, err)
			if err != nil {
				return ctrlNone, err
			}
			in.cur.setID(id, v)
			return ctrlNone, nil
		}
		in.storeScalar(id, r)
		return ctrlNone, nil
	}
}

// storeScalar assigns r to the variable id, reusing the variable's current
// scalar when no one else refers to it.
func (in *Interp) storeScalar(id *ast.Ident, r cres) {
	if r.k == kVal {
		// The variable's unshared scalar, overwritten, has no holder
		// left: it goes to the free list.
		if cur, ok := in.cur.getID(id); ok && cur != r.v && value.OwnedScalarF64(cur) {
			in.freeScalar(cur)
		}
		in.cur.setID(id, r.v)
		return
	}
	if r.k == kNum {
		if cur, ok := in.cur.getID(id); ok {
			if value.SetScalarF64(cur, r.f) {
				return
			}
			if !r.own {
				// A defined variable whose scalar is shared: give it a
				// scalar of its own, which later assignments (the next
				// pass of a loop) update in place, rather than sharing
				// the source's and keeping both from being reused.
				in.cur.setID(id, in.newScalar(r.f))
				return
			}
		}
	}
	// An undefined variable (a fresh call frame) takes a scalar of its own
	// (a variable's is copied, not shared, so both can still be updated in
	// place and recycled), or the fresh box at hand.
	in.cur.setID(id, r.argBox(in))
}

// ccond is a compiled if/while condition (evalCond with short-circuit).
type ccond func(in *Interp) (bool, error)

func compileCond(e ast.Expr) ccond {
	c := compileExpr(e, 0)
	if c == nil {
		return func(in *Interp) (bool, error) { return in.evalCond(e, true) }
	}
	pos := exprPos(e)
	return func(in *Interp) (bool, error) {
		if in.cur.freeze == 0 {
			in.cur.pos = pos
		}
		r, err := c(in)
		if err != nil {
			if _, ok := err.(*csListErr); ok {
				return false, nil
			}
			return false, err
		}
		switch r.k {
		case kBool:
			return r.f != 0, nil
		case kNum:
			if r.f == r.f {
				return r.f != 0, nil
			}
		}
		return truth(r.box())
	}
}

func compileIf(s *ast.IfStmt) cstmt {
	conds := make([]ccond, len(s.Clauses))
	bodies := make([]*cblock, len(s.Clauses))
	for i, cl := range s.Clauses {
		conds[i] = compileCond(cl.Cond)
		bodies[i] = compileBlock(cl.Body)
	}
	els := compileBlock(s.Else)
	return func(in *Interp) (ctrl, error) {
		for i := range conds {
			ok, err := conds[i](in)
			if err != nil {
				return ctrlNone, err
			}
			if ok {
				return in.runBlock(bodies[i])
			}
		}
		return in.runBlock(els)
	}
}

func compileWhile(s *ast.WhileStmt) cstmt {
	cond := compileCond(s.Cond)
	hoist := hoistable(s.Body)
	body := compileBlock(s.Body)
	var run cstmt
	run = func(in *Interp) (ctrl, error) {
		if hoist && in.cur.noGuard == 0 {
			return in.hoistGuard(func() (ctrl, error) { return run(in) })
		}
		t0 := in.budget.Temp()
		for {
			if err := in.step(); err != nil {
				return ctrlNone, err
			}
			in.budget.SetTemp(t0)
			ok, err := cond(in)
			if err != nil {
				return ctrlNone, err
			}
			if !ok {
				return ctrlNone, nil
			}
			c, err := in.runBlock(body)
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
	return run
}

// cblock is a compiled statement list: each statement with its position
// and its compiled form (or execStmt1).
type cblock struct {
	stmts []ast.Stmt
	items []citem
}

type citem struct {
	pos token.Pos
	run cstmt
}

func compileBlock(stmts []ast.Stmt) *cblock {
	b := &cblock{stmts: stmts, items: make([]citem, len(stmts))}
	for i, st := range stmts {
		it := &b.items[i]
		if es, ok := st.(*ast.ExprStmt); ok {
			it.pos = exprPos(es.X)
		} else {
			it.pos = st.Span().Start
		}
		if c := compiledStmt(st); c != nil {
			it.run = c
		} else {
			st := st
			it.run = func(in *Interp) (ctrl, error) { return in.execStmt1(st) }
		}
	}
	return b
}

// runBlock runs a compiled block. Under a loop guard (hoistGuard) it does
// for each statement what execStmt and execStmtHoisted do, without
// looking anything up; otherwise it is execBlock.
func (in *Interp) runBlock(b *cblock) (ctrl, error) {
	f := in.cur
	if f.noGuard == 0 || f.freeze != 0 || len(f.scripts) != f.noGuardScripts {
		return in.execBlock(b.stmts)
	}
	for i := range b.items {
		it := &b.items[i]
		if err := in.step(); err != nil {
			return ctrlNone, err
		}
		f.pos = it.pos
		prev := f.stmtPos
		f.stmtPos = it.pos
		var c ctrl
		var err error
		if in.memOn {
			t0 := in.budget.Temp()
			c, err = it.run(in)
			in.budget.SetTemp(t0)
		} else {
			c, err = it.run(in)
		}
		f.stmtPos = prev
		if err != nil {
			return ctrlNone, in.decorate(err)
		}
		if c != ctrlNone {
			return c, nil
		}
	}
	return ctrlNone, nil
}
