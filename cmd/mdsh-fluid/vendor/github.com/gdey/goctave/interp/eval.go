package interp

import (
	"math"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// binOps maps binary operator tokens to value operators.
var binOps = map[token.Kind]value.Op{
	token.Plus: value.OpAdd, token.Minus: value.OpSub,
	token.Star: value.OpMul, token.Slash: value.OpDiv, token.Backslash: value.OpLeftDiv,
	token.Caret: value.OpPow, token.Pow: value.OpPow,
	token.DotStar: value.OpElMul, token.DotSlash: value.OpElDiv, token.DotBackslash: value.OpElLeftDiv,
	token.DotCaret: value.OpElPow, token.DotPow: value.OpElPow,
	token.Eq: value.OpEq, token.Ne: value.OpNe, token.Lt: value.OpLt, token.Le: value.OpLe,
	token.Gt: value.OpGt, token.Ge: value.OpGe,
	token.And: value.OpElAnd, token.Or: value.OpElOr,
}

// binOpTab is binOps as a slice indexed by token kind (a map lookup per
// binary operation is measurable under wasm).
var binOpTab = func() []binOpEntry {
	n := 0
	for k := range binOps {
		n = max(n, int(k)+1)
	}
	t := make([]binOpEntry, n)
	for k, op := range binOps {
		t[k] = binOpEntry{op, true}
	}
	return t
}()

type binOpEntry struct {
	op value.Op
	ok bool
}

func lookupBinOp(k token.Kind) (value.Op, bool) {
	if k >= 0 && int(k) < len(binOpTab) {
		e := binOpTab[k]
		return e.op, e.ok
	}
	return 0, false
}

// compoundOps maps compound assignment tokens to value operators.
var compoundOps = map[token.Kind]value.Op{
	token.AddAssign: value.OpAdd, token.SubAssign: value.OpSub,
	token.MulAssign: value.OpMul, token.DivAssign: value.OpDiv,
	token.PowAssign: value.OpPow, token.OrAssign: value.OpElOr, token.AndAssign: value.OpElAnd,
	token.ElMulAssign: value.OpElMul, token.ElDivAssign: value.OpElDiv,
	token.ElLDivAssign: value.OpElLeftDiv, token.ElPowAssign: value.OpElPow,
}

// maxEvalNest (eval_nest_*.go) bounds the nesting of expression
// evaluations summed over all active function calls, which bounds the Go
// stack the evaluator uses whatever the script does.

func errEvalNest() *Error {
	return &Error{Identifier: "Octave:recursion-depth",
		Message: "max_recursion_depth exceeded: expression nested too deeply"}
}

// eval evaluates an expression that must produce exactly one value.
func (in *Interp) eval(e ast.Expr) (value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.getID(e); ok {
			return value.Share(v), nil
		}
	case *ast.Number:
		return literalNumber(e), nil
	}
	in.nest++
	if in.nest > maxEvalNest {
		in.nest--
		return nil, errEvalNest()
	}
	v, err := in.eval1(e)
	in.nest--
	return v, err
}

func (in *Interp) eval1(e ast.Expr) (value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.getID(e); ok {
			return value.Share(v), nil
		}
		return in.single(in.evalChain(e, 1))
	case *ast.Number:
		return literalNumber(e), nil
	case *ast.String:
		return stringValue(e), nil
	case *ast.BinaryExpr:
		return in.evalBinary(e)
	case *ast.UnaryExpr:
		switch e.Op {
		case token.Inc, token.Dec:
			return in.incDec(e.X, e.Op, false)
		}
		x, err := in.eval(e.X)
		if err != nil {
			return nil, err
		}
		switch e.Op {
		case token.Minus:
			return value.Unary(value.OpUMinus, x)
		case token.Plus:
			return value.Unary(value.OpUPlus, x)
		case token.Not:
			return value.Unary(value.OpNot, x)
		}
		return nil, Errorf("", "internal error: unknown unary operator %v", e.Op)
	case *ast.PostfixExpr:
		switch e.Op {
		case token.Inc, token.Dec:
			// Post-increment yields the old value.
			old, err := in.eval(e.X)
			if err != nil {
				return nil, err
			}
			if _, err := in.incDec(e.X, e.Op, false); err != nil {
				return nil, err
			}
			return old, nil
		}
		x, err := in.eval(e.X)
		if err != nil {
			return nil, err
		}
		if e.Op == token.Transpose {
			return value.Unary(value.OpHermitian, x)
		}
		return value.Unary(value.OpTranspose, x)
	case *ast.ParenExpr:
		return in.eval(e.X)
	case *ast.IndexExpr, *ast.FieldExpr:
		return in.single(in.evalChain(e, 1))
	case *ast.RangeExpr:
		return in.evalRange(e)
	case *ast.MatrixExpr:
		return in.evalMatrix(e)
	case *ast.CellExpr:
		return in.evalCell(e)
	case *ast.AnonFunc:
		return in.makeClosure(e)
	case *ast.FuncHandle:
		return in.makeHandle(e)
	case *ast.MagicColon:
		return value.Str(":"), nil
	case *ast.EndExpr:
		if len(in.ends) == 0 {
			return nil, Errorf("", "invalid use of 'end': may only be used to index existing value")
		}
		return value.Scalar(float64(in.ends[len(in.ends)-1].value())), nil
	case *ast.AssignExpr:
		v, err := in.execAssign(e.LHS, e.Bracketed, e.Op, e.RHS, false)
		return value.Share(v), err
	case *ast.Placeholder:
		return nil, Errorf("", "invalid use of empty argument (~) in expression")
	case *ast.BadExpr:
		return nil, Errorf("Octave:parse-error", "parse error")
	}
	return nil, Errorf("", "internal error: unknown expression %T", e)
}

// csListErr is the error of a comma-separated list (c{:}, s.f on a struct
// array) that does not hold exactly one value where one value is needed.
// Contexts with their own rule (assignment, operators, conditions) test
// for it.
type csListErr struct{ vals []value.Value }

func (e *csListErr) Error() string {
	if len(e.vals) == 0 {
		return "indexing produces no results"
	}
	return "some elements undefined in return list"
}

// errUndefinedRHS is the error for a call that leaves its result
// undefined where a value is needed.
func errUndefinedRHS() *Error {
	return Errorf("", "value on right hand side of assignment is undefined")
}

// single reduces a value list to the one value an expression context
// needs.
func (in *Interp) single(vals []value.Value, err error) (value.Value, error) {
	if err != nil {
		return nil, err
	}
	if len(vals) == 1 && vals[0] != nil {
		return vals[0], nil
	}
	if in.csList {
		return nil, &csListErr{vals: vals}
	}
	return nil, errUndefinedRHS()
}

// evalRHS evaluates the right-hand side of a single assignment: of a
// comma-separated list the first value is taken.
func (in *Interp) evalRHS(e ast.Expr) (value.Value, error) {
	return rhsResult(in.eval(e))
}

// rhsResult is the value evalRHS makes of an evaluation's result.
func rhsResult(v value.Value, err error) (value.Value, error) {
	if err != nil {
		if cs, ok := err.(*csListErr); ok {
			if len(cs.vals) > 0 && cs.vals[0] != nil {
				return cs.vals[0], nil
			}
			return nil, Errorf("", "invalid number of elements on RHS of assignment")
		}
		return nil, err
	}
	return v, nil
}

// evalMulti evaluates an expression that may produce any number of values
// (a call or a cs-list); nargout is passed to a call at the end of the
// expression.
func (in *Interp) evalMulti(e ast.Expr, nargout int) ([]value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.getID(e); ok {
			return []value.Value{value.Share(v)}, nil
		}
		return in.evalChain(e, nargout)
	case *ast.IndexExpr, *ast.FieldExpr:
		return in.evalChain(e, nargout)
	case *ast.ParenExpr:
		// A parenthesised call still receives nargout=0 so that a
		// function without a result can be called as "(f(x));".
		if nargout == 0 {
			in.pendingIgnored = nil
			return in.evalMulti(e.X, 0)
		}
	}
	in.pendingIgnored = nil
	v, err := in.eval(e)
	if err != nil {
		return nil, err
	}
	return []value.Value{v}, nil
}

// evalInto appends the values of e (one, or a cs-list) to dst.
func (in *Interp) evalInto(dst []value.Value, e ast.Expr) ([]value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.getID(e); ok {
			return append(dst, value.Share(v)), nil
		}
		vals, err := in.evalChain(e, 1)
		if err != nil {
			return dst, err
		}
		return appendDefined(dst, vals), nil
	case *ast.IndexExpr, *ast.FieldExpr:
		vals, err := in.evalChain(e, 1)
		if err != nil {
			return dst, err
		}
		return appendDefined(dst, vals), nil
	}
	v, err := in.eval(e)
	if err != nil {
		return dst, err
	}
	return append(dst, v), nil
}

// appendDefined appends the defined values of a value list (a call may
// leave its output undefined, which contributes nothing to an argument
// list or a matrix).
func appendDefined(dst, vals []value.Value) []value.Value {
	for _, v := range vals {
		if v != nil {
			dst = append(dst, v)
		}
	}
	return dst
}

// literalNumber is the value of a number literal, computed once per node:
// literals are evaluated on every pass of a loop. The cached value is
// marked shared, so nothing ever modifies it in place (Own copies it).
func literalNumber(n *ast.Number) value.Value {
	if v, ok := n.EvalCache().(value.Value); ok {
		return v
	}
	v := value.Share(numberValue(n))
	n.SetEvalCache(v)
	return v
}

// stringValue is literalNumber for string literals.
func stringValue(e *ast.String) value.Value {
	if v, ok := e.EvalCache().(value.Value); ok {
		return v
	}
	var v value.Value
	if e.DoubleQuoted {
		v = value.StrDQ(e.Value)
	} else {
		v = value.Str(e.Value)
	}
	v = value.Share(v)
	e.SetEvalCache(v)
	return v
}

func numberValue(n *ast.Number) value.Value {
	if n.IsImag {
		return value.Complex(0, n.Value)
	}
	if n.Base == 16 || n.Base == 2 {
		// A hexadecimal or binary literal has the smallest unsigned
		// integer class that holds its digits, or the class its suffix
		// names (0x1Fs8 is int8).
		digits := 0
		for _, c := range n.Text[2:] {
			if c == 'u' || c == 's' {
				break
			}
			if c != '_' {
				digits++
			}
		}
		bits := digits
		if n.Base == 16 {
			bits = digits * 4
		}
		cls := value.UInt64
		switch {
		case bits <= 8:
			cls = value.UInt8
		case bits <= 16:
			cls = value.UInt16
		case bits <= 32:
			cls = value.UInt32
		}
		if n.Suffix != "" {
			name := "int" + n.Suffix[1:]
			if n.Suffix[0] == 'u' {
				name = "u" + name
			}
			if c, ok := value.ClassByName(name); ok {
				cls = c
			}
		}
		if n.Exact {
			if v, err := value.Convert(value.New([]int{1, 1}, []uint64{n.Uint}), cls); err == nil {
				return v
			}
		}
		return value.ScalarOf(cls, n.Value)
	}
	// A decimal integer literal too large for a double to hold exactly is
	// an int64 constant (beyond the int64 range it is a double again).
	if n.IsInt && n.Exact && n.Uint >= 1<<53 && n.Uint <= math.MaxInt64 {
		return value.New([]int{1, 1}, []int64{int64(n.Uint)})
	}
	return value.Scalar(n.Value)
}

func (in *Interp) evalBinary(e *ast.BinaryExpr) (value.Value, error) {
	switch e.Op {
	case token.AndAnd, token.OrOr:
		a, err := in.eval(e.X)
		if err != nil {
			return nil, err
		}
		ta, err := truth(a)
		if err != nil {
			return nil, err
		}
		if ta == (e.Op == token.OrOr) {
			return value.Bool(ta), nil
		}
		b, err := in.eval(e.Y)
		if err != nil {
			return nil, err
		}
		tb, err := truth(b)
		if err != nil {
			return nil, err
		}
		return value.Bool(tb), nil
	}
	// A long left-associative chain (a + b + c + ...) is a tree as deep as
	// the chain is long; walk its left spine iteratively.
	if x, ok := e.X.(*ast.BinaryExpr); ok && x.Op != token.AndAnd && x.Op != token.OrOr {
		spine := []*ast.BinaryExpr{e}
		for {
			spine = append(spine, x)
			nx, ok := x.X.(*ast.BinaryExpr)
			if !ok || nx.Op == token.AndAnd || nx.Op == token.OrOr {
				break
			}
			x = nx
		}
		n := len(spine) - 1
		a, err := in.eval(spine[n].X)
		for i := n; i >= 0; i-- {
			if i != n && i&0xff == 0 {
				if perr := in.poll(); perr != nil {
					return nil, perr
				}
			}
			a, err = in.binaryStep(spine[i], a, err)
			if err != nil {
				return nil, err
			}
		}
		return a, nil
	}
	a, err := in.eval(e.X)
	return in.binaryStep(e, a, err)
}

// binaryStep applies the (non short-circuit) operator of e to the already
// evaluated left operand a (or its evaluation error err) and e.Y.
func (in *Interp) binaryStep(e *ast.BinaryExpr, a value.Value, err error) (value.Value, error) {
	op, ok := lookupBinOp(e.Op)
	if !ok {
		return nil, Errorf("", "internal error: unknown binary operator %v", e.Op)
	}
	if err != nil {
		return nil, in.binaryLeftErr(e, op, err)
	}
	b, err := in.eval(e.Y)
	if err != nil {
		return nil, binaryRightErr(op, a, err)
	}
	return in.binaryValues(op, a, b)
}

// binaryLeftErr is the error of a binary operation whose left operand
// failed with err: a cs-list operand still evaluates the right one, for
// the error message.
func (in *Interp) binaryLeftErr(e *ast.BinaryExpr, op value.Op, err error) error {
	if _, ok := err.(*csListErr); ok {
		b, err2 := in.eval(e.Y)
		if err2 != nil {
			if _, ok := err2.(*csListErr); !ok {
				return err2
			}
		}
		return csListOpErr(op, nil, b)
	}
	return err
}

// binaryRightErr is the error of a binary operation whose right operand
// failed with err, the left one being a.
func binaryRightErr(op value.Op, a value.Value, err error) error {
	if _, ok := err.(*csListErr); ok {
		return csListOpErr(op, a, nil)
	}
	return err
}

// binaryValues applies op to evaluated operands.
func (in *Interp) binaryValues(op value.Op, a, b value.Value) (value.Value, error) {
	// Fast path for real double scalars in the hot arithmetic operators.
	if aa, ok := a.(*value.Array); ok && op <= value.OpSub {
		if ba, ok := b.(*value.Array); ok && aa.Numel() == 1 && ba.Numel() == 1 &&
			aa.Class() == value.Double && ba.Class() == value.Double &&
			!aa.IsComplex() && !ba.IsComplex() && len(aa.Dims()) == 2 && len(ba.Dims()) == 2 {
			if op == value.OpAdd {
				return value.Scalar(aa.Float(0) + ba.Float(0)), nil
			}
			return value.Scalar(aa.Float(0) - ba.Float(0)), nil
		}
	}
	return in.Binary(op, a, b)
}

// csListOpErr is the error of a binary operator with a comma-separated
// list as an operand (the nil one, or both).
func csListOpErr(op value.Op, a, b value.Value) *Error {
	name := func(v value.Value) string {
		if v == nil {
			return "cs-list"
		}
		return value.TypeName(v)
	}
	return Errorf(value.IDUndefined, "binary operator '%s' not implemented for '%s' by '%s' operations", op, name(a), name(b))
}

// evalCond evaluates an if/while condition. As in Matlab, | and & at the
// top of an if or while condition (not of an until condition)
// short-circuit when the left operand is a scalar that decides the
// result; Octave warns when that happens.
func (in *Interp) evalCond(e ast.Expr, shortCircuit bool) (bool, error) {
	if in.cur.freeze == 0 {
		in.cur.pos = exprPos(e)
	}
	var v value.Value
	var err error
	if shortCircuit {
		v, err = in.evalBarCond(e)
	} else {
		v, err = in.eval(e)
	}
	if err != nil {
		if _, ok := err.(*csListErr); ok {
			return false, nil
		}
		return false, err
	}
	return truth(v)
}

// evalBarCond evaluates a condition expression with Matlab-style
// short-circuiting of | and &.
func (in *Interp) evalBarCond(e ast.Expr) (value.Value, error) {
	x := e
	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			break
		}
		x = p.X
	}
	b, ok := x.(*ast.BinaryExpr)
	if !ok || (b.Op != token.Or && b.Op != token.And) {
		return in.eval(e)
	}
	a, err := in.evalBarCond(b.X)
	if err != nil {
		return nil, err
	}
	if arr, ok := a.(*value.Array); ok && arr.Numel() == 1 {
		ta, err := truth(a)
		if err != nil {
			return nil, err
		}
		if ta == (b.Op == token.Or) {
			opName := "|"
			if b.Op == token.And {
				opName = "&"
			}
			in.Warn("Octave:possible-matlab-short-circuit",
				"Matlab-style short-circuit operation performed for operator %s", opName)
			return value.Bool(ta), nil
		}
	}
	bv, err := in.eval(b.Y)
	if err != nil {
		return nil, err
	}
	op := value.OpElOr
	if b.Op == token.And {
		op = value.OpElAnd
	}
	return in.Binary(op, a, bv)
}

// truth implements the truth test of conditions and of the operands of ||
// and &&: true when v is a non-empty array whose elements are all
// nonzero. Structs and function handles are false; a cell is an error.
func truth(v value.Value) (bool, error) {
	if a, ok := v.(*value.Array); ok && a.Numel() == 1 && a.Class() == value.Double && !a.IsComplex() {
		x := a.Float(0)
		if x == x {
			return x != 0, nil
		}
	}
	switch v.(type) {
	case *value.Array:
		return value.IsTrue(v)
	case *value.Cell:
		return false, Errorf("", "invalid conversion from cell array to logical value")
	}
	return false, nil
}

// rangeParts evaluates the operands of a range. lazy is true when all of
// them are real double scalars, so the range can be iterated without
// being materialised.
func (in *Interp) rangeParts(r *ast.RangeExpr) (base, step, limit float64, lazy bool, err error) {
	vals, cls, err := in.rangeOperands(r)
	if err != nil {
		return 0, 0, 0, false, err
	}
	if cls != value.Double || vals == nil {
		return 0, 0, 0, false, nil
	}
	return vals[0], vals[1], vals[2], true, nil
}

// rangeOperands evaluates base, step and limit. vals is nil when an
// operand is empty (the range is then empty). cls is the result class.
func (in *Interp) rangeOperands(r *ast.RangeExpr) (vals []float64, cls value.Class, err error) {
	exprs := [3]ast.Expr{r.Start, r.Step, r.Stop}
	out := []float64{0, 1, 0}
	cls = value.Double
	empty := false
	warned := false
	nchar := 0
	for i, x := range exprs {
		if x == nil {
			continue
		}
		v, err := in.eval(x)
		if err != nil {
			return nil, cls, err
		}
		a, ok := v.(*value.Array)
		if !ok || a.Class() == value.Logical {
			return nil, cls, Errorf("", "invalid types found in range expression")
		}
		if a.Numel() == 0 {
			empty = true
			continue
		}
		if a.Numel() > 1 && !warned {
			warned = true
			in.Warn("Octave:colon-nonscalar-argument", "colon arguments should be scalars")
		}
		if a.IsComplex() {
			// Octave uses the real part (with a warning).
			in.Warn("Octave:colon-complex-argument", "imaginary part of complex colon arguments is ignored")
		}
		out[i] = a.Float(0)
		switch c := a.Class(); {
		case c == value.Char:
			if i != 1 {
				nchar++
			}
		case c.IsInteger():
			if cls.IsInteger() && cls != c {
				return nil, cls, Errorf("", "colon operator lower bound invalid (not an integer or out of range for given integer type)")
			}
			cls = c
		case c == value.Single:
			if !cls.IsInteger() {
				cls = value.Single
			}
		}
	}
	if nchar > 0 && cls == value.Double {
		cls = value.Char // 'a':'e' and 1:'c' are char rows
	}
	if empty {
		return nil, cls, nil
	}
	return out, cls, nil
}

func (in *Interp) evalRange(r *ast.RangeExpr) (value.Value, error) {
	vals, cls, err := in.rangeOperands(r)
	if err != nil {
		return nil, err
	}
	if vals == nil {
		return value.Reshape(value.Empty(), 1, 0)
	}
	rng, err := value.Range(vals[0], vals[1], vals[2])
	if err != nil {
		return nil, err
	}
	if cls != value.Double {
		return value.Convert(rng, cls)
	}
	return rng, nil
}

func (in *Interp) evalMatrix(m *ast.MatrixExpr) (value.Value, error) {
	if len(m.Rows) == 0 {
		return value.Empty(), nil
	}
	var rowVals []value.Value
	var buf []value.Value
	for _, row := range m.Rows {
		buf = buf[:0]
		var err error
		for _, x := range row {
			buf, err = in.evalInto(buf, x)
			if err != nil {
				return nil, err
			}
		}
		var rv value.Value
		switch len(buf) {
		case 0:
			if len(m.Rows) == 1 {
				return value.Empty(), nil
			}
			continue
		case 1:
			if len(m.Rows) == 1 {
				if a, ok := buf[0].(*value.Array); ok {
					// [x] is x, except that a range becomes a matrix.
					return a.DropRange(), nil
				}
			}
			rv, err = value.MatHorzCat(buf[0])
		default:
			in.warnNumToStr(buf)
			rv, err = value.MatHorzCat(buf...)
		}
		if err != nil {
			return nil, err
		}
		rowVals = append(rowVals, rv)
	}
	switch len(rowVals) {
	case 0:
		return value.Empty(), nil
	case 1:
		return rowVals[0], nil
	}
	in.warnNumToStr(rowVals)
	return value.MatVertCat(rowVals...)
}

// warnNumToStr raises Octave's "implicit conversion from numeric to char"
// warning (Octave:num-to-str) when the operands of a concatenation mix
// char arrays with numeric or logical arrays.
//
// An empty numeric operand counts too (['ab', []] warns).
// UNVERIFIED: that logical operands warn like numeric ones.
func (in *Interp) warnNumToStr(vals []value.Value) {
	anyChar, anyNum := false, false
	for _, v := range vals {
		a, ok := v.(*value.Array)
		if !ok {
			return // cell or struct concatenation
		}
		if a.Class() == value.Char {
			anyChar = true
		} else {
			anyNum = true // an empty [] counts too
		}
	}
	if anyChar && anyNum {
		in.Warn("Octave:num-to-str", "implicit conversion from numeric to char")
	}
}

// WarnConcat raises the warnings Octave issues for the concatenation of
// vals (the operands of horzcat, vertcat or cat); built-ins call it before
// concatenating.
func (in *Interp) WarnConcat(vals []value.Value) { in.warnNumToStr(vals) }

func (in *Interp) evalCell(c *ast.CellExpr) (value.Value, error) {
	var elems [][]value.Value
	for _, row := range c.Rows {
		var buf []value.Value
		var err error
		for _, x := range row {
			buf, err = in.evalInto(buf, x)
			if err != nil {
				return nil, err
			}
		}
		if len(buf) == 0 {
			continue
		}
		elems = append(elems, buf)
	}
	if len(elems) == 0 {
		return value.NewCell(0, 0), nil
	}
	if len(elems) == 1 {
		return value.CellRow(elems[0]...), nil
	}
	n := len(elems[0])
	for _, r := range elems[1:] {
		if len(r) != n {
			return nil, Errorf("", "vertical dimensions mismatch (1x%d vs 1x%d)", n, len(r))
		}
	}
	nr := len(elems)
	flat := make([]value.Value, nr*n)
	for i, r := range elems {
		for j, v := range r {
			flat[j*nr+i] = v
		}
	}
	return value.CellFrom([]int{nr, n}, flat), nil
}

// makeClosure builds an anonymous function handle, capturing by value the
// variables its body refers to.
// closureBytes approximates the memory of one anonymous-function value
// with n captured variables (handle, closure, environment map), not
// counting the captured values themselves.
func closureBytes(n int) int64 { return 512 + 96*int64(n) }

func (in *Interp) makeClosure(a *ast.AnonFunc) (value.Value, error) {
	cl := &closure{params: a.Params, body: a.Body, file: in.cur.file}
	if n := len(a.Params); n > 0 && a.Params[n-1].Name == "varargin" {
		cl.varargin = true
	}
	params := make(map[string]bool, len(a.Params))
	for _, p := range a.Params {
		params[p.Name] = true
	}
	captureIdents(a.Body, params, func(name string) {
		if v, ok := in.cur.get(name); ok {
			if cl.captured == nil {
				cl.captured = make(map[string]value.Value)
			}
			cl.captured[name] = value.Share(v)
		}
	})
	text := unparseAnon(a)
	if in.memOn {
		if err := in.budget.Charge(closureBytes(len(cl.captured)) + int64(len(text))); err != nil {
			return nil, outOfMemory()
		}
	}
	return value.NewAnonFunc(text, cl), nil
}

// captureIdents calls visit for every identifier used in e that is not a
// parameter of the function (or of an enclosing nested anonymous function
// parameter list).
func captureIdents(e ast.Node, bound map[string]bool, visit func(string)) {
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if !bound[n.Name] {
				visit(n.Name)
			}
		case *ast.AnonFunc:
			inner := make(map[string]bool, len(bound)+len(n.Params))
			for k := range bound {
				inner[k] = true
			}
			for _, p := range n.Params {
				inner[p.Name] = true
			}
			captureIdents(n.Body, inner, visit)
			return false
		}
		return true
	})
}

func (in *Interp) makeHandle(h *ast.FuncHandle) (value.Value, error) {
	return in.FuncHandle(h.Name), nil
}

// FuncHandle returns a handle to the named function as "@name" would in
// the current scope. A subfunction of the running file is bound
// immediately; any other name is resolved when the handle is called.
func (in *Interp) FuncHandle(name string) *value.FuncHandle {
	if ff := in.cur.file; ff != nil {
		if fn, ok := ff.funcs[name]; ok {
			return value.NewFuncHandle(name, fn)
		}
	}
	return value.NewFuncHandle(name, nil)
}
