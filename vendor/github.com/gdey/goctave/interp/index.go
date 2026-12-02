package interp

import (
	"strings"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/value"
)

// evalChain evaluates an identifier, index/call or field expression and
// returns its value list: one value, the outputs of a call, or a
// comma-separated list (c{:}, s.f on a struct array).
func (in *Interp) evalChain(e ast.Expr, nargout int) ([]value.Value, error) {
	// Chains recurse through their base expression without passing
	// through eval, so they count towards the nesting limit here.
	in.nest++
	if in.nest > maxEvalNest {
		in.nest--
		return nil, errEvalNest()
	}
	vals, err := in.evalChain1(e, nargout)
	in.nest--
	// Record whether the values are a comma-separated list (c{...}, s.f)
	// or the outputs of a call; see single.
	switch t := e.(type) {
	case *ast.IndexExpr:
		in.csList = t.Kind == ast.IndexBrace
	case *ast.FieldExpr:
		in.csList = true
	default:
		in.csList = false
	}
	return vals, err
}

func (in *Interp) evalChain1(e ast.Expr, nargout int) ([]value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.get(e.Name); ok {
			return []value.Value{value.Share(v)}, nil
		}
		ref, ok := in.lookupFunc(e.Name)
		if !ok {
			return nil, in.undefinedAt(e)
		}
		return in.call(ref, nil, nargout, in.takeIgnored())

	case *ast.IndexExpr:
		var obj value.Value
		varName := in.chainRoot(e.X)
		if id, ok := e.X.(*ast.Ident); ok {
			if v, ok := in.cur.get(id.Name); ok {
				obj = v
			} else if e.Kind == ast.IndexParen {
				ref, ok := in.lookupFunc(id.Name)
				if !ok {
					if len(in.ends) == 0 && usesEnd(e.Args) {
						return nil, Errorf("", "invalid use of 'end': may only be used to index existing value")
					}
					return nil, in.undefinedAt(id)
				}
				ignored := in.takeIgnored()
				args, err := in.evalArgs(e.Args, ref.pure)
				if err != nil {
					return nil, err
				}
				if ref.builtin != nil && len(args) == len(e.Args) {
					return in.callBuiltin(ref, args, nargout, e.Args)
				}
				return in.call(ref, args, nargout, ignored)
			}
		} else if e.Kind == ast.IndexParen {
			if ref, ok := in.packageFunc(e.X); ok {
				ignored := in.takeIgnored()
				args, err := in.evalArgs(e.Args, ref.pure)
				if err != nil {
					return nil, err
				}
				return in.call(ref, args, nargout, ignored)
			}
		}
		if obj == nil {
			ignored := in.takeIgnored()
			var v value.Value
			var err error
			if fe, ok := e.X.(*ast.FieldExpr); ok && e.Kind == ast.IndexParen && fe.Dyn == nil {
				// base.name(args): a method call when base is a
				// containers.Map, otherwise a field access.
				base, err := in.evalObj(fe.X)
				if err != nil {
					return nil, err
				}
				if mp, ok := base.(*value.Map); ok {
					args, err := in.evalArgs(e.Args, false)
					if err != nil {
						return nil, err
					}
					r, err := MapMethod(mp, fe.Name, args)
					if err != nil {
						return nil, err
					}
					return []value.Value{r}, nil
				}
				vals, err := in.fieldOf(base, fe)
				if err != nil {
					return nil, err
				}
				v, err = objSingle(vals)
			} else {
				v, err = in.evalObj(e.X)
			}
			if err != nil {
				return nil, err
			}
			obj = v
			in.pendingIgnored = ignored
		}
		if mp, ok := obj.(*value.Map); ok {
			in.pendingIgnored = nil
			if e.Kind != ast.IndexParen {
				return nil, Errorf("", "%s", value.MapErrIndex)
			}
			return in.mapGet(mp, e.Args)
		}
		if fh, ok := obj.(*value.FuncHandle); ok && e.Kind == ast.IndexParen {
			ignored := in.takeIgnored()
			// "end" in the arguments of a call through a handle variable
			// refers to the handle itself (a 1x1 object).
			in.ends = append(in.ends, endCtx{obj: obj, pos: 0, n: 1})
			args, err := in.evalArgs(e.Args, false)
			in.ends = in.ends[:len(in.ends)-1]
			if err != nil {
				return nil, err
			}
			if _, isBuiltin := fh.Impl.(*closure); isBuiltin || fh.Impl != nil {
				// A magic colon cannot be bound to a parameter of a
				// function written in Octave code.
				for i, a := range e.Args {
					if _, ok := a.(*ast.MagicColon); ok {
						return nil, Errorf("", "no default value for argument %d", i+1)
					}
				}
			}
			return in.callHandle(fh, args, nargout, ignored)
		}
		in.pendingIgnored = nil
		if e.Kind == ast.IndexBrace {
			if _, isCell := obj.(*value.Cell); !isCell {
				return nil, braceErr(obj)
			}
			if len(e.Args) == 0 {
				return nil, Errorf("", "invalid empty index expression {}, use {:} instead")
			}
		}
		idx, err := in.evalIndicesNamed(obj, e.Args, varName)
		if err != nil {
			return nil, err
		}
		if e.Kind == ast.IndexBrace {
			vals, err := value.CellIndex(obj, idx)
			if err != nil {
				return nil, in.nameIndexErr(err, varName)
			}
			return vals, nil
		}
		if len(idx) == 0 {
			if _, isFH := obj.(*value.FuncHandle); !isFH {
				in.Warn("Octave:empty-index", "'%s' object indexed with empty index list", indexTypeName(obj))
			}
		}
		r, err := value.Index(obj, idx)
		if err != nil {
			return nil, in.nameIndexErr(err, varName)
		}
		if r == obj {
			value.Share(r)
		}
		return []value.Value{r}, nil

	case *ast.FieldExpr:
		if ref, ok := in.packageFunc(e); ok {
			return in.call(ref, nil, nargout, in.takeIgnored())
		}
		in.pendingIgnored = nil
		obj, err := in.evalObj(e.X)
		if err != nil {
			return nil, err
		}
		return in.fieldOf(obj, e)
	}
	v, err := in.eval(e)
	if err != nil {
		return nil, err
	}
	return []value.Value{v}, nil
}

// fieldOf evaluates obj.name for an already evaluated obj.
func (in *Interp) fieldOf(obj value.Value, e *ast.FieldExpr) ([]value.Value, error) {
	name, err := in.fieldName(e)
	if err != nil {
		return nil, err
	}
	if mp, ok := obj.(*value.Map); ok {
		r, err := MapMethod(mp, name, nil)
		if err != nil {
			return nil, err
		}
		return []value.Value{r}, nil
	}
	st, ok := obj.(*value.Struct)
	if !ok {
		return nil, Errorf("", "%s cannot be indexed with .", indexTypeName(obj))
	}
	if !st.Has(name) {
		return nil, Errorf("", "structure has no member '%s'", name)
	}
	return value.GetField(st, name)
}

// takeIgnored returns and clears the ~ flags a multi-assignment left for
// the call at the end of its right-hand side.
func (in *Interp) takeIgnored() []bool {
	ig := in.pendingIgnored
	in.pendingIgnored = nil
	return ig
}

// nameIndexErr puts the name of the indexed variable into an index error
// of package value. Octave adds a note to an out-of-bound error when the
// variable hides a function of the same name.
func (in *Interp) nameIndexErr(err error, varName string) error {
	if varName == "" {
		return err
	}
	ve, ok := err.(*value.Error)
	if !ok || !strings.HasPrefix(ve.Msg, "index (") {
		return err
	}
	named := value.WithVarName(err, varName).(*value.Error)
	if ve.ID == value.IDOutOfBounds {
		if _, isFunc := in.lookupFunc(varName); isFunc {
			named.Msg += " (note: variable '" + varName + "' shadows function)"
		}
	}
	return named
}

// chainRoot returns the name of the variable at the root of an index or
// field chain (x in x.f{2}(3)), or "" when the chain does not start at a
// variable.
func (in *Interp) chainRoot(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.IndexExpr:
			e = t.X
		case *ast.FieldExpr:
			e = t.X
		case *ast.Ident:
			if _, ok := in.cur.get(t.Name); ok {
				return t.Name
			}
			return ""
		default:
			return ""
		}
	}
}

// indexTypeName names a value the way Octave's "X cannot be indexed with
// ." errors do: its internal type name, where a single-quoted string is
// "sq_string".
func indexTypeName(v value.Value) string {
	switch a := v.(type) {
	case *value.Array:
		if a.Class() == value.Char {
			if a.IsDQ() {
				return "string"
			}
			return "sq_string"
		}
	case *value.Struct:
		// A struct that is indexed with {} is always named "struct".
		return "struct"
	}
	return value.TypeName(v)
}

func braceErr(v value.Value) error {
	return Errorf("", "%s cannot be indexed with {", indexTypeName(v))
}

// evalObj evaluates the container part of an index or field expression to
// exactly one value. A variable is returned WITHOUT the shared mark; the
// caller only reads from it.
func (in *Interp) evalObj(e ast.Expr) (value.Value, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := in.cur.get(e.Name); ok {
			return v, nil
		}
		vals, err := in.evalChain(e, 1)
		if err != nil {
			return nil, err
		}
		return objSingle(vals)
	case *ast.IndexExpr, *ast.FieldExpr:
		vals, err := in.evalChain(e, 1)
		if err != nil {
			return nil, err
		}
		return objSingle(vals)
	}
	return in.eval(e)
}

func objSingle(vals []value.Value) (value.Value, error) {
	switch len(vals) {
	case 1:
		if vals[0] != nil {
			return vals[0], nil
		}
		fallthrough
	case 0:
		return nil, Errorf("", "indexing produces no results")
	}
	return nil, Errorf("", "a cs-list cannot be further indexed")
}

// fieldName returns the (static or dynamic) field name of a field access.
func (in *Interp) fieldName(e *ast.FieldExpr) (string, error) {
	if e.Dyn == nil {
		return e.Name, nil
	}
	v, err := in.eval(e.Dyn)
	if err != nil {
		return "", err
	}
	name, err := value.StringValue(v)
	if err != nil || !value.IsString(v) {
		return "", Errorf("", "dynamic structure field names must be strings")
	}
	return name, nil
}

// evalArgs evaluates call arguments; cs-lists expand and a magic colon is
// passed as the string ":". When pure is set (a non-retaining built-in),
// plain variables are passed without the shared mark.
func (in *Interp) evalArgs(args []ast.Expr, pure bool) ([]value.Value, error) {
	if len(args) == 0 {
		return nil, nil
	}
	out := make([]value.Value, 0, len(args))
	var err error
	for _, a := range args {
		switch a := a.(type) {
		case *ast.MagicColon:
			out = append(out, value.Str(":"))
			continue
		case *ast.Ident:
			if pure {
				if v, ok := in.cur.get(a.Name); ok {
					out = append(out, v)
					continue
				}
			}
		}
		out, err = in.evalInto(out, a)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// evalIndices evaluates subscripts against obj (which may be nil for an
// undefined variable on the left of an assignment), resolving "end".
func (in *Interp) evalIndices(obj value.Value, args []ast.Expr) ([]value.Idx, error) {
	return in.evalIndicesNamed(obj, args, "")
}

// evalIndicesNamed is evalIndices that names the indexed variable in the
// error for an invalid subscript value.
func (in *Interp) evalIndicesNamed(obj value.Value, args []ast.Expr, name string) ([]value.Idx, error) {
	idx := make([]value.Idx, 0, len(args))
	n := len(args)
	var buf [1]value.Value
	for k, a := range args {
		if _, ok := a.(*ast.MagicColon); ok {
			idx = append(idx, value.Colon())
			continue
		}
		// Fast path: integer literal.
		if num, ok := a.(*ast.Number); ok && !num.IsImag && num.Base == 10 {
			if i := int(num.Value); float64(i) == num.Value {
				idx = append(idx, value.IdxInt(i))
				continue
			}
		}
		in.ends = append(in.ends, endCtx{obj: obj, pos: k, n: n})
		vals, err := in.evalInto(buf[:0], a)
		in.ends = in.ends[:len(in.ends)-1]
		if err != nil {
			return nil, err
		}
		for _, v := range vals {
			ix, err := toIdx(v)
			if err != nil {
				return nil, in.nameIndexErr(value.IdxErrAt(err, k, n), name)
			}
			idx = append(idx, ix)
		}
	}
	return idx, nil
}

// toIdx converts an evaluated subscript to a value.Idx.
func toIdx(v value.Value) (value.Idx, error) {
	if a, ok := v.(*value.Array); ok {
		if a.Numel() == 1 {
			switch a.Class() {
			case value.Double:
				if !a.IsComplex() {
					x := a.Float(0)
					if i := int(x); float64(i) == x && i > -1<<40 && i < 1<<40 {
						return value.IdxInt(i), nil
					}
				}
			case value.Char:
				if a.Float(0) == ':' {
					return value.Colon(), nil
				}
			}
		}
	}
	return value.IdxOf(v)
}

// packageFunc resolves a package call: e is a chain of static field
// accesses "pkg.sub.fn" whose root identifier is neither a variable nor a
// function, and the dotted name resolves as a function (a resolver maps
// "pkg.fn" to +pkg/fn.m).
func (in *Interp) packageFunc(e ast.Expr) (funcRef, bool) {
	fe, ok := e.(*ast.FieldExpr)
	if !ok {
		return funcRef{}, false
	}
	// Find the root first: a chain that starts at a variable (the common
	// case, s.a.b.c) or at a function is not a package call, and nothing
	// needs to be built for it.
	var x ast.Expr = fe
	depth := 0
	var root *ast.Ident
	for root == nil {
		switch t := x.(type) {
		case *ast.FieldExpr:
			if t.Dyn != nil || t.Name == "" {
				return funcRef{}, false
			}
			depth++
			x = t.X
		case *ast.Ident:
			root = t
		default:
			return funcRef{}, false
		}
	}
	// A package path has a handful of components at most.
	if depth > 64 {
		return funcRef{}, false
	}
	if _, isVar := in.cur.get(root.Name); isVar {
		return funcRef{}, false
	}
	if _, isFunc := in.lookupFunc(root.Name); isFunc {
		return funcRef{}, false
	}
	parts := make([]string, depth+1)
	parts[0] = root.Name
	x = fe
	for i := depth; i > 0; i-- {
		t := x.(*ast.FieldExpr)
		parts[i] = t.Name
		x = t.X
	}
	ref, ok := in.lookupFunc(strings.Join(parts, "."))
	return ref, ok
}

// usesEnd reports whether any of the argument expressions contains the
// index keyword "end" outside a nested index expression.
func usesEnd(args []ast.Expr) bool {
	found := false
	for _, a := range args {
		ast.Inspect(a, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.EndExpr:
				found = true
			case *ast.IndexExpr, *ast.AnonFunc:
				return false
			}
			return !found
		})
	}
	return found
}
