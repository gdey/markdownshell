package interp

import (
	"strings"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// lhsOp is one step of an assignment target chain.
type lhsOp struct {
	kind byte // '(' , '{' or '.'
	args []ast.Expr
	fld  *ast.FieldExpr
}

// flattenLHS splits a target such as s.a(2).b{3} into its root variable
// and the chain of index operations, outermost container first.
func flattenLHS(e ast.Expr) (root *ast.Ident, ops []lhsOp, err error) {
	n := 0
	for x := e; ; {
		switch t := x.(type) {
		case *ast.IndexExpr:
			n++
			x = t.X
			continue
		case *ast.FieldExpr:
			n++
			x = t.X
			continue
		case *ast.ParenExpr:
			x = t.X
			continue
		}
		break
	}
	ops = make([]lhsOp, n)
	x := e
	for i := n - 1; ; {
		switch t := x.(type) {
		case *ast.IndexExpr:
			k := byte('(')
			if t.Kind == ast.IndexBrace {
				k = '{'
			}
			ops[i] = lhsOp{kind: k, args: t.Args}
			i--
			x = t.X
			continue
		case *ast.FieldExpr:
			ops[i] = lhsOp{kind: '.', fld: t}
			i--
			x = t.X
			continue
		case *ast.ParenExpr:
			x = t.X
			continue
		case *ast.Ident:
			return t, ops, nil
		}
		return nil, nil, Errorf("", "invalid lvalue function called in expression")
	}
}

// isEmptyLiteral reports whether e is the literal [] (the deletion form
// of an indexed assignment).
func isEmptyLiteral(e ast.Expr) bool {
	m, ok := e.(*ast.MatrixExpr)
	if !ok {
		return false
	}
	for _, r := range m.Rows {
		if len(r) > 0 {
			return false
		}
	}
	return true
}

// execAssign runs an assignment statement or expression and returns the
// (first) assigned value.
func (in *Interp) execAssign(lhs []ast.Expr, bracketed bool, op token.Kind, rhs ast.Expr, show bool) (value.Value, error) {
	if len(lhs) == 1 && !bracketed || len(lhs) == 1 && op != token.Assign {
		target := lhs[0]
		if op != token.Assign {
			bop, ok := compoundOps[op]
			if !ok {
				return nil, Errorf("", "internal error: unknown assignment operator %v", op)
			}
			if err := in.checkDefinedTarget(target, "in computed assignment A OP= X, A must be defined first",
				"in computed assignment A(index) OP= X, A must be defined first"); err != nil {
				return nil, err
			}
			// The right-hand side is evaluated first: "t += t += 1"
			// adds the updated t.
			r, err := in.eval(rhs)
			if err != nil {
				return nil, err
			}
			cur, err := in.eval(target)
			if err != nil {
				return nil, err
			}
			v, err := in.Binary(bop, cur, r)
			if err != nil {
				return nil, err
			}
			if err := in.assignTo(target, v, false); err != nil {
				return nil, err
			}
			return v, in.showTarget(target, show)
		}
		// Hot path: x = expr.
		if id, ok := target.(*ast.Ident); ok {
			v, err := in.evalRHS(rhs)
			if err != nil {
				return nil, err
			}
			in.cur.set(id.Name, v)
			if show {
				return v, in.show(id.Name, v)
			}
			return v, nil
		}
		del := isEmptyLiteral(rhs)
		v, err := in.evalRHS(rhs)
		if err != nil {
			return nil, err
		}
		if err := in.assignTo(target, v, del); err != nil {
			return nil, err
		}
		return v, in.showTarget(target, show)
	}
	if op != token.Assign {
		return nil, Errorf("", "computed multiple assignment not allowed")
	}
	return in.multiAssign(lhs, rhs, show)
}

// showTarget displays the variable an assignment target belongs to.
func (in *Interp) showTarget(target ast.Expr, show bool) error {
	if !show {
		return nil
	}
	root, _, err := flattenLHS(target)
	if err != nil {
		return nil
	}
	if v, ok := in.cur.get(root.Name); ok {
		return in.show(root.Name, v)
	}
	return nil
}

// checkDefinedTarget reports plainMsg (indexedMsg for an indexed target)
// when the root variable of a compound-assignment or increment target is
// not defined.
func (in *Interp) checkDefinedTarget(target ast.Expr, plainMsg, indexedMsg string) error {
	root, ops, err := flattenLHS(target)
	if err != nil {
		return nil
	}
	if _, ok := in.cur.get(root.Name); ok {
		return nil
	}
	if len(ops) > 0 {
		return Errorf("", "%s", indexedMsg)
	}
	return Errorf("", "%s", plainMsg)
}

// isConstantExpr reports whether e is a literal (number, string, matrix,
// cell or range), which cannot produce several outputs.
func isConstantExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return isConstantExpr(x.X)
	case *ast.Number, *ast.String, *ast.MatrixExpr, *ast.CellExpr, *ast.RangeExpr:
		return true
	}
	return false
}

// multiAssign runs [a, b, ~] = rhs. The targets are assigned (and
// displayed) from left to right; running out of values is an error at the
// first target left without one.
func (in *Interp) multiAssign(lhs []ast.Expr, rhs ast.Expr, show bool) (value.Value, error) {
	// Count the values each target takes (cs-list targets take several).
	counts := make([]int, len(lhs))
	total := 0
	ignored := make([]bool, 0, len(lhs))
	anyIgnored := false
	for i, t := range lhs {
		n := 1
		if _, ok := t.(*ast.Placeholder); ok {
			anyIgnored = true
			ignored = append(ignored, true)
		} else {
			var err error
			n, err = in.targetCount(t)
			if err != nil {
				return nil, err
			}
			for k := 0; k < n; k++ {
				ignored = append(ignored, false)
			}
		}
		counts[i] = n
		total += n
	}
	if total > 1 && isConstantExpr(rhs) {
		return nil, Errorf("", "invalid number of output arguments for constant expression")
	}
	if anyIgnored {
		in.pendingIgnored = ignored
	} else {
		in.pendingIgnored = nil
	}
	vals, err := in.evalMulti(rhs, total)
	in.pendingIgnored = nil
	if err != nil {
		if cs, ok := err.(*csListErr); ok {
			vals = cs.vals
		} else {
			return nil, err
		}
	}
	if len(vals) > total {
		vals = vals[:total]
	}
	pos := 0
	var first value.Value
	for i, t := range lhs {
		n := counts[i]
		if _, ok := t.(*ast.Placeholder); ok {
			pos++
			continue
		}
		for k := pos; k < pos+n; k++ {
			if k >= len(vals) || vals[k] == nil {
				if total == 1 {
					return nil, errUndefinedRHS()
				}
				return nil, Errorf("", "element number %d undefined in return list", k+1)
			}
		}
		if n == 1 {
			v := vals[pos]
			if first == nil {
				first = v
			}
			// The same value may be returned in several outputs.
			for k := 0; k < pos; k++ {
				if vals[k] == v {
					value.Share(v)
					break
				}
			}
			if err := in.assignTo(t, v, false); err != nil {
				return nil, err
			}
		} else if err := in.assignList(t, vals[pos:pos+n]); err != nil {
			return nil, err
		}
		pos += n
		if err := in.showTarget(t, show); err != nil {
			return nil, err
		}
	}
	return first, nil
}

// targetCount returns how many values a multi-assignment target takes:
// more than one for c{idx} selecting several elements and for s.f on a
// struct array.
func (in *Interp) targetCount(t ast.Expr) (int, error) {
	switch x := t.(type) {
	case *ast.IndexExpr:
		if x.Kind != ast.IndexBrace {
			return 1, nil
		}
		obj, ok := in.peekTarget(x.X)
		if !ok {
			obj = nil
		}
		idx, err := in.evalIndices(obj, x.Args)
		if err != nil {
			return 0, err
		}
		return idxCount(obj, idx), nil
	case *ast.FieldExpr:
		obj, ok := in.peekTarget(x.X)
		if !ok {
			return 1, nil
		}
		if st, isStruct := obj.(*value.Struct); isStruct && st.Numel() != 1 {
			return st.Numel(), nil
		}
	}
	return 1, nil
}

// peekTarget evaluates the container part of an assignment target if it
// exists already (without side effects for simple chains).
func (in *Interp) peekTarget(e ast.Expr) (value.Value, bool) {
	root, _, err := flattenLHS(e)
	if err != nil {
		return nil, false
	}
	if _, ok := in.cur.get(root.Name); !ok {
		return nil, false
	}
	v, err := in.evalObj(e)
	if err != nil {
		return nil, false
	}
	return v, true
}

// idxCount returns the number of elements a subscript list selects.
func idxCount(obj value.Value, idx []value.Idx) int {
	var dims []int
	if obj != nil {
		dims = obj.Dims()
	}
	n := 1
	for k, ix := range idx {
		ext := endCtx{dims: dimsOrEmpty(dims), pos: k, n: len(idx)}.value()
		n *= ix.Len(ext)
	}
	return n
}

func dimsOrEmpty(d []int) []int {
	if d == nil {
		return []int{0, 0}
	}
	return d
}

// assignList assigns several values to a cs-list target: [c{1:2}] = ...
// or [s.f] = ... on a struct array.
func (in *Interp) assignList(t ast.Expr, vals []value.Value) error {
	switch x := t.(type) {
	case *ast.IndexExpr:
		obj, _ := in.peekTarget(x.X)
		idx, err := in.evalIndices(obj, x.Args)
		if err != nil {
			return err
		}
		// c{idx} = v for every selected element: assign c(idx) = {vals}.
		shape := []int{1, len(vals)}
		if len(idx) == 1 && obj != nil && value.IsColumn(obj) {
			shape = []int{len(vals), 1}
		}
		elems := make([]value.Value, len(vals))
		copy(elems, vals)
		for _, v := range elems {
			value.Share(v)
		}
		cell := value.CellFrom(shape, elems)
		if len(idx) > 1 {
			// Shape the right-hand side like the selection.
			dims := make([]int, len(idx))
			od := []int{0, 0}
			if obj != nil {
				od = obj.Dims()
			}
			for k, ix := range idx {
				dims[k] = ix.Len(endCtx{dims: od, pos: k, n: len(idx)}.value())
			}
			if r, err := value.Reshape(cell, dims...); err == nil {
				cell = r.(*value.Cell)
			}
		}
		paren := &ast.IndexExpr{Sp: x.Sp, X: x.X, Kind: ast.IndexParen, Args: x.Args}
		return in.assignTo(paren, cell, false)
	case *ast.FieldExpr:
		// [s.f] = ... assigns s(k).f; [s(idx).f] = ... assigns
		// s(p).f for every position p that idx selects.
		base := x.X
		var positions []int
		if ie, ok := x.X.(*ast.IndexExpr); ok && ie.Kind == ast.IndexParen {
			if obj, ok := in.peekTarget(ie.X); ok {
				idx, err := in.evalIndices(obj, ie.Args)
				if err != nil {
					return err
				}
				pos, err := value.LinearPositions(obj.Dims(), idx)
				if err != nil {
					return err
				}
				base, positions = ie.X, pos
			}
		}
		for k, v := range vals {
			p := k + 1
			if positions != nil {
				if k >= len(positions) {
					break
				}
				p = positions[k]
			}
			elem := &ast.IndexExpr{Sp: x.Sp, X: base, Kind: ast.IndexParen,
				Args: []ast.Expr{&ast.Number{Value: float64(p), IsInt: true, Base: 10}}}
			fe := &ast.FieldExpr{Sp: x.Sp, X: elem, Name: x.Name, NameSpan: x.NameSpan, Dyn: x.Dyn}
			if err := in.assignTo(fe, value.Share(v), false); err != nil {
				return err
			}
		}
		return nil
	}
	return Errorf("", "invalid assignment target")
}

// assignTo stores v into an assignment target. del selects the deletion
// form x(idx) = [].
func (in *Interp) assignTo(target ast.Expr, v value.Value, del bool) error {
	switch t := target.(type) {
	case *ast.Ident:
		in.cur.set(t.Name, v)
		return nil
	case *ast.Placeholder:
		return nil
	case *ast.IndexExpr:
		// Hot path: x(i) = v, x{i} = v on a plain variable.
		if id, ok := t.X.(*ast.Ident); ok {
			cur, _ := in.cur.get(id.Name)
			nv, err := in.assignLeaf(cur, lhsOp{kind: leafKind(t.Kind), args: t.Args}, v, del)
			if err != nil {
				return nameAssignErr(err, id.Name, del)
			}
			in.cur.set(id.Name, nv)
			return nil
		}
	}
	root, ops, err := flattenLHS(target)
	if err != nil {
		return err
	}
	cur, _ := in.cur.get(root.Name)
	nv, err := in.assignOps(cur, ops, v, del)
	if err != nil {
		return nameAssignErr(err, root.Name, del)
	}
	in.cur.set(root.Name, nv)
	return nil
}

// nameAssignErr puts the variable name into an index error raised by an
// indexed assignment. For a deletion with an invalid subscript Octave
// prints the name and the value run together ("x0: subscripts must be
// ..."), which is reproduced here.
func nameAssignErr(err error, name string, del bool) error {
	if ve, ok := err.(*value.Error); ok && del && ve.IdxVal != "" {
		if i := strings.Index(ve.Msg, "): "); i >= 0 && strings.HasPrefix(ve.Msg, "index (") {
			return &value.Error{ID: ve.ID, Msg: name + ve.IdxVal + ve.Msg[i+1:], IdxVal: ve.IdxVal}
		}
	}
	return value.WithVarName(err, name)
}

func leafKind(k ast.IndexKind) byte {
	if k == ast.IndexBrace {
		return '{'
	}
	return '('
}

// assignLeaf applies the last operation of a target chain to cur (nil when
// undefined) and returns the updated container, which the caller owns.
func (in *Interp) assignLeaf(cur value.Value, op lhsOp, rhs value.Value, del bool) (value.Value, error) {
	if mp, ok := cur.(*value.Map); ok {
		// Reference object: the map is updated for every holder and the
		// variable keeps pointing at it.
		if op.kind != '(' {
			return nil, Errorf("", "%s", value.MapErrIndex)
		}
		return cur, in.mapSet(mp, op.args, nil, rhs, del)
	}
	switch op.kind {
	case '(':
		idx, err := in.evalIndices(cur, op.args)
		if err != nil {
			return nil, err
		}
		if del {
			if cur == nil {
				return nil, Errorf("", "invalid use of a N_-D array in indexed assignment")
			}
			return value.DeleteInPlace(cur, idx)
		}
		if fh, ok := cur.(*value.FuncHandle); ok && fh != nil {
			return nil, Errorf("", "invalid use of a function handle in indexed assignment")
		}
		return value.IndexAssignInPlace(cur, idx, rhs)
	case '{':
		idx, err := in.evalIndices(cur, op.args)
		if err != nil {
			return nil, err
		}
		if cur != nil {
			if _, isCell := cur.(*value.Cell); !isCell && (cur.Numel() > 0 || !isPlainArray(cur)) {
				return nil, braceErr(cur)
			}
		}
		if idxCount(cur, idx) > 1 {
			return nil, Errorf("", "invalid assignment to cs-list outside multiple assignment")
		}
		return value.CellAssignInPlace(cur, idx, rhs)
	default:
		name, err := in.fieldName(op.fld)
		if err != nil {
			return nil, err
		}
		if err := checkStructTarget(cur); err != nil {
			return nil, err
		}
		if st, ok := cur.(*value.Struct); ok && st.Numel() != 1 {
			return nil, Errorf("", "invalid assignment to cs-list outside multiple assignment")
		}
		return value.SetFieldInPlace(cur, name, rhs)
	}
}

// isPlainArray reports whether v is a numeric, logical or char array
// (the kinds an empty value of which may turn into a cell or struct).
func isPlainArray(v value.Value) bool {
	_, ok := v.(*value.Array)
	return ok
}

// checkStructTarget rejects field assignment into a non-struct value.
func checkStructTarget(cur value.Value) error {
	if cur == nil {
		return nil
	}
	switch c := cur.(type) {
	case *value.Struct:
		return nil
	case *value.Array:
		if c.Numel() == 0 {
			return nil
		}
	}
	return Errorf("", "%s cannot be indexed with .", indexTypeName(cur))
}

// checkIndexedStructTarget rejects x(idx).name = v on a non-struct value.
func checkIndexedStructTarget(cur value.Value) error {
	if cur == nil {
		return nil
	}
	switch c := cur.(type) {
	case *value.Struct:
		return nil
	case *value.Array:
		if c.Numel() == 0 {
			return nil
		}
		// UNVERIFIED: the "rhs" wording for a scalar (Octave's scalar and
		// matrix types word this error differently).
		if c.Numel() == 1 && c.Class() != value.Char {
			return Errorf("", "in indexed assignment of %s, last rhs index must be ()", indexTypeName(cur))
		}
		return Errorf("", "in indexed assignment of %s, last lhs index must be ()", indexTypeName(cur))
	case *value.Cell:
		if c.Numel() == 0 {
			return nil
		}
	}
	return Errorf("", "invalid use of a N_-D array in indexed assignment")
}

// assignOps assigns rhs through a chain of index operations into cur and
// returns the updated container (owned by the caller). It follows the
// nested in-place recipe of package value.
func (in *Interp) assignOps(cur value.Value, ops []lhsOp, rhs value.Value, del bool) (value.Value, error) {
	if len(ops) == 0 {
		return rhs, nil
	}
	op := ops[0]
	if len(ops) == 1 {
		return in.assignLeaf(cur, op, rhs, del)
	}
	rest := ops[1:]
	if mp, ok := cur.(*value.Map); ok {
		if op.kind != '(' {
			return nil, Errorf("", "%s", value.MapErrIndex)
		}
		return cur, in.mapSet(mp, op.args, rest, rhs, del)
	}
	switch op.kind {
	case '.':
		name, err := in.fieldName(op.fld)
		if err != nil {
			return nil, err
		}
		if err := checkStructTarget(cur); err != nil {
			return nil, err
		}
		var elem value.Value
		st, isStruct := cur.(*value.Struct)
		if isStruct {
			if st.Numel() != 1 {
				return nil, Errorf("", "a cs-list cannot be further indexed")
			}
			cur = value.Own(cur)
			elem = cur.(*value.Struct).Peek(0, name)
		} else {
			cur = nil
		}
		ne, err := in.assignOps(elem, rest, rhs, del)
		if err != nil {
			return nil, err
		}
		return value.SetFieldInPlace(cur, name, ne)

	case '{':
		if cur != nil {
			if _, isCell := cur.(*value.Cell); !isCell {
				if cur.Numel() > 0 || !isPlainArray(cur) {
					return nil, braceErr(cur)
				}
				cur = nil
			}
		}
		idx, err := in.evalIndices(cur, op.args)
		if err != nil {
			return nil, err
		}
		var elem value.Value
		if c, ok := cur.(*value.Cell); ok {
			cur = value.Own(cur)
			c = cur.(*value.Cell)
			pos, err := scalarOffset(c.Dims(), idx)
			if err != nil {
				return nil, err
			}
			if pos >= 0 {
				elem = c.Peek(pos)
			}
		} else if _, err := scalarOffset([]int{0, 0}, idx); err != nil {
			return nil, err
		}
		ne, err := in.assignOps(elem, rest, rhs, del)
		if err != nil {
			return nil, err
		}
		return value.CellAssignInPlace(cur, idx, ne)

	default: // '('
		next := rest[0]
		if next.kind == '(' {
			return nil, Errorf("", "() must be followed by . or close the index chain")
		}
		idx, err := in.evalIndices(cur, op.args)
		if err != nil {
			return nil, err
		}
		if next.kind == '.' {
			name, err := in.fieldName(next.fld)
			if err != nil {
				return nil, err
			}
			if err := checkIndexedStructTarget(cur); err != nil {
				return nil, err
			}
			st, isStruct := cur.(*value.Struct)
			if !isStruct {
				cur = nil
			}
			if len(rest) == 1 {
				return value.SetFieldIndexedInPlace(cur, idx, name, rhs)
			}
			var elem value.Value
			if isStruct {
				cur = value.Own(cur)
				st = cur.(*value.Struct)
				pos, err := scalarOffset(st.Dims(), idx)
				if err != nil {
					return nil, err
				}
				if pos >= 0 {
					elem = st.Peek(pos, name)
				}
			}
			ne, err := in.assignOps(elem, rest[1:], rhs, del)
			if err != nil {
				return nil, err
			}
			return value.SetFieldIndexedInPlace(cur, idx, name, ne)
		}
		// c(i){j} = v: update the selected sub-container and store it back.
		var sub value.Value
		if cur != nil {
			if s, err := value.Index(cur, idx); err == nil {
				sub = s
			}
		}
		ne, err := in.assignOps(sub, rest, rhs, del)
		if err != nil {
			return nil, err
		}
		return value.IndexAssignInPlace(cur, idx, ne)
	}
}

// scalarOffset converts subscripts that select exactly one element into a
// 0-based linear offset into a container with the given dims. It returns
// -1 when the element lies outside the container (it will be created).
func scalarOffset(dims []int, idx []value.Idx) (int, error) {
	n := len(idx)
	if n == 0 {
		return 0, Errorf("", "invalid empty index list in indexed assignment")
	}
	off, stride := 0, 1
	inside := true
	for k, ix := range idx {
		ext := endCtx{dims: dims, pos: k, n: n}.value()
		if ix.IsColon() {
			if ext != 1 {
				return 0, Errorf("", "invalid number of elements on RHS of indexed assignment")
			}
			continue
		}
		if ix.Len(ext) != 1 {
			return 0, Errorf("", "invalid number of elements on RHS of indexed assignment")
		}
		p := ix.Max()
		if p < 1 {
			return 0, Errorf(value.IDBadIndex, "index (%d): out of bound; value %d out of bound %d", p, p, ext)
		}
		if p > ext {
			inside = false
		}
		off += (p - 1) * stride
		stride *= ext
	}
	if !inside {
		return -1, nil
	}
	return off, nil
}

// incDec implements x++ / x-- / ++x / --x and returns the new value.
func (in *Interp) incDec(target ast.Expr, op token.Kind, show bool) (value.Value, error) {
	if err := in.checkDefinedTarget(target, "in x++ or ++x, x must be defined first",
		"in x++ or ++x, x must be defined first"); err != nil {
		return nil, err
	}
	cur, err := in.eval(target)
	if err != nil {
		return nil, err
	}
	bop := value.OpAdd
	if op == token.Dec {
		bop = value.OpSub
	}
	if _, isArr := cur.(*value.Array); !isArr {
		name := "++"
		if op == token.Dec {
			name = "--"
		}
		return nil, Errorf("", "unary operator '%s' not implemented for '%s' operands", name, value.TypeName(cur))
	}
	v, err := value.Binary(bop, cur, value.Scalar(1))
	if err != nil {
		return nil, err
	}
	if err := in.assignTo(target, v, false); err != nil {
		return nil, err
	}
	return v, in.showTarget(target, show)
}
