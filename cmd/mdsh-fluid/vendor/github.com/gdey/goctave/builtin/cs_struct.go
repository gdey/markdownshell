package builtin

import (
	"sort"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCsStruct registers the struct construction and field access
// functions.
func registerCsStruct(in *interp.Interp) {
	reg(in, csStruct, "struct")
	reg(in, csFieldnames, "fieldnames")
	reg(in, csRmfield, "rmfield")
	reg(in, csSetfield, "setfield")
	reg(in, csGetfield, "getfield")
	reg(in, csOrderfields, "orderfields")
	reg(in, csNumfields, "numfields")
	reg(in, csSubstruct, "substruct")
	reg(in, csSubsrefFn, "subsref")
	reg(in, csSubsasgnFn, "subsasgn")
	in.MarkNonRetaining("numfields")
}

func csStruct(c *interp.Call) ([]value.Value, error) {
	args := c.Args
	if len(args) == 0 {
		return one(value.NewStruct()), nil
	}
	if len(args) == 1 {
		if s, ok := args[0].(*value.Struct); ok {
			return one(s), nil
		}
		// struct ([]) is the 0x0 struct array without fields.
		if a, ok := args[0].(*value.Array); ok && a.Numel() == 0 && a.Class() != value.Char {
			return one(value.NewStructArray([]int{0, 0})), nil
		}
	}
	pairErr := func() error {
		return c.Errorf("additional arguments must occur as \"field\", VALUE pairs")
	}
	if len(args)%2 != 0 {
		return nil, pairErr()
	}
	names := make([]string, 0, len(args)/2)
	var dims []int
	dimsArg := 0
	for i := 0; i < len(args); i += 2 {
		if !value.IsString(args[i]) {
			return nil, pairErr()
		}
		name, err := value.StringValue(args[i])
		if err != nil {
			return nil, pairErr()
		}
		names = append(names, name)
		cell, ok := args[i+1].(*value.Cell)
		if !ok || cell.Numel() == 1 {
			continue
		}
		if dims == nil {
			dims, dimsArg = cell.Dims(), i+2
		} else if !csSameDims(dims, cell.Dims()) {
			return nil, c.Errorf("dimensions of parameter %d do not match those of parameter %d", dimsArg, i+2)
		}
	}
	if dims == nil {
		dims = []int{1, 1}
	}
	out := value.NewStructArray(csCopyDims(dims), names...)
	n := out.Numel()
	for k, name := range names {
		v := args[2*k+1]
		cell, isCell := v.(*value.Cell)
		for i := 0; i < n; i++ {
			switch {
			case !isCell:
				out.SetAt(i, name, value.Share(v))
			case cell.Numel() == 1:
				out.SetAt(i, name, cell.At(0))
			default:
				out.SetAt(i, name, cell.At(i))
			}
		}
	}
	return one(out), nil
}

func csFieldnames(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	s, ok := c.Args[0].(*value.Struct)
	if !ok {
		return nil, c.Errorf("Invalid input argument")
	}
	return one(csCellCol(s.Fields())), nil
}

func csNumfields(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if s, ok := c.Args[0].(*value.Struct); ok {
		return one(num(float64(s.NumFields()))), nil
	}
	return nil, c.Errorf("argument must be a struct")
}

func csRmfield(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	s, ok := c.Args[0].(*value.Struct)
	if !ok {
		return nil, c.Errorf("first argument must be a struct")
	}
	names, ok := csNames(c.Args[1])
	if !ok {
		return nil, c.Errorf("second argument must be a cellstr or character string")
	}
	var v value.Value = s
	for _, name := range names {
		if !value.IsField(v, name) {
			return nil, c.Errorf("structure does not contain field %s", name)
		}
		var err error
		if v, err = value.RmField(v, name); err != nil {
			return nil, err
		}
	}
	return one(v), nil
}

// csOrderStruct returns s with its fields in the given order.
func csOrderStruct(s *value.Struct, order []string) *value.Struct {
	out := value.NewStructArray(csCopyDims(s.Dims()), order...)
	n := s.Numel()
	for _, f := range order {
		for i := 0; i < n; i++ {
			v, _ := s.GetAt(i, f)
			out.SetAt(i, f, v)
		}
	}
	return out
}

func csOrderfields(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	s, ok := c.Args[0].(*value.Struct)
	if !ok {
		return nil, c.Errorf("S1 must be a struct")
	}
	fields := s.Fields()
	nf := len(fields)
	pos := make(map[string]int, nf)
	for i, f := range fields {
		pos[f] = i
	}
	perm := make([]int, nf)
	fromNames := func(names []string) error {
		if len(names) != nf {
			return c.Errorf("FIELDS do not match the fieldnames of S1")
		}
		seen := make(map[string]bool, nf)
		for i, name := range names {
			p, ok := pos[name]
			if !ok || seen[name] {
				return c.Errorf("FIELDS do not match the fieldnames of S1")
			}
			seen[name] = true
			perm[i] = p
		}
		return nil
	}
	switch {
	case len(c.Args) == 1:
		for i := range perm {
			perm[i] = i
		}
		sort.SliceStable(perm, func(a, b int) bool { return fields[perm[a]] < fields[perm[b]] })
	default:
		switch t := c.Args[1].(type) {
		case *value.Struct:
			if err := fromNames(t.Fields()); err != nil {
				return nil, err
			}
		case *value.Cell:
			names, err := value.CellStrings(t)
			if err != nil {
				return nil, c.Errorf("second argument must be a struct, cellstr, or permutation vector")
			}
			if err := fromNames(names); err != nil {
				return nil, err
			}
		default:
			ps, err := value.AsInts(c.Args[1])
			if err != nil || value.IsString(c.Args[1]) {
				return nil, c.Errorf("second argument must be a struct, cellstr, or permutation vector")
			}
			seen := make([]bool, nf)
			if len(ps) != nf {
				return nil, c.Errorf("invalid permutation vector P")
			}
			for i, p := range ps {
				if p < 1 || p > nf || seen[p-1] {
					return nil, c.Errorf("invalid permutation vector P")
				}
				seen[p-1] = true
				perm[i] = p - 1
			}
		}
	}
	order := make([]string, nf)
	pv := make([]float64, nf)
	for i, p := range perm {
		order[i] = fields[p]
		pv[i] = float64(p + 1)
	}
	return []value.Value{csOrderStruct(s, order), value.Matrix(nf, 1, pv)}, nil
}

// ----- generic subscript chains (getfield, setfield, subsref, subsasgn) -----

// csSub is one link of a subscript chain: v(idx...), v{idx...} or v.name.
type csSub struct {
	kind byte // '(', '{' or '.'
	idx  []value.Value
	name string
}

// csIdx converts subscript values to value.Idx; the string ":" is the
// magic colon.
func csIdx(vals []value.Value) ([]value.Idx, error) {
	out := make([]value.Idx, len(vals))
	for i, v := range vals {
		if value.IsString(v) {
			if s, err := value.StringValue(v); err == nil && s == ":" {
				out[i] = value.Colon()
				continue
			}
		}
		ix, err := value.IdxOf(v)
		if err != nil {
			return nil, err
		}
		out[i] = ix
	}
	return out, nil
}

// csRef applies one subscript to v and returns the resulting cs-list.
func csRef(c *interp.Call, v value.Value, sub csSub, nargout int) ([]value.Value, error) {
	switch sub.kind {
	case '.':
		return value.GetField(v, sub.name)
	case '{':
		idx, err := csIdx(sub.idx)
		if err != nil {
			return nil, err
		}
		return value.CellIndex(v, idx)
	}
	if fh, ok := v.(*value.FuncHandle); ok {
		return c.Interp.CallFunction(c.Interp.Context(), fh, sub.idx, nargout)
	}
	idx, err := csIdx(sub.idx)
	if err != nil {
		return nil, err
	}
	r, err := value.Index(v, idx)
	if err != nil {
		return nil, err
	}
	return []value.Value{r}, nil
}

// csRefChain applies a whole chain; every intermediate step must produce
// exactly one value.
func csRefChain(c *interp.Call, v value.Value, chain []csSub, nargout int) ([]value.Value, error) {
	vals := []value.Value{v}
	for i, sub := range chain {
		if len(vals) != 1 {
			return nil, interp.Errorf("Octave:index-out-of-bounds",
				"a cs-list cannot be further indexed")
		}
		n := 1
		if i == len(chain)-1 {
			n = nargout
		}
		var err error
		if vals, err = csRef(c, vals[0], sub, n); err != nil {
			return nil, err
		}
	}
	return vals, nil
}

// csIsNull reports whether v is the empty matrix [] (0x0 double).
func csIsNull(v value.Value) bool {
	a, ok := v.(*value.Array)
	if !ok || a.Class() != value.Double {
		return false
	}
	d := a.Dims()
	return len(d) == 2 && d[0] == 0 && d[1] == 0
}

// csAssignChain implements v<chain> = rhs and returns the new v. v may be
// nil (undefined). deleteNull makes "v(idx) = []" delete elements, as the
// assignment operator does.
func csAssignChain(c *interp.Call, v value.Value, chain []csSub, rhs value.Value, deleteNull bool) (value.Value, error) {
	sub := chain[0]
	if len(chain) == 1 {
		switch sub.kind {
		case '.':
			return value.SetField(v, sub.name, rhs)
		case '{':
			idx, err := csIdx(sub.idx)
			if err != nil {
				return nil, err
			}
			if v == nil {
				v = value.NewCell(0, 0)
			}
			return value.CellAssign(v, idx, rhs)
		}
		idx, err := csIdx(sub.idx)
		if err != nil {
			return nil, err
		}
		if v == nil {
			v = value.Empty()
		}
		if deleteNull && csIsNull(rhs) {
			return value.Delete(v, idx)
		}
		return value.IndexAssign(v, idx, rhs)
	}
	// s(idx).name<rest> = rhs on a struct array (or an undefined value).
	if _, isStruct := v.(*value.Struct); sub.kind == '(' && chain[1].kind == '.' && (isStruct || v == nil || csIsNull(v)) {
		idx, err := csIdx(sub.idx)
		if err != nil {
			return nil, err
		}
		val := rhs
		if len(chain) > 2 {
			var child value.Value
			if isStruct {
				if elem, err := value.Index(v, idx); err == nil {
					if vals, err := value.GetField(elem, chain[1].name); err == nil && len(vals) == 1 {
						child = vals[0]
					}
				}
			}
			if val, err = csAssignChain(c, child, chain[2:], rhs, deleteNull); err != nil {
				return nil, err
			}
		}
		return value.SetFieldIndexed(v, idx, chain[1].name, val)
	}
	var child value.Value
	if v != nil {
		exists := true
		if sub.kind == '.' {
			exists = value.IsField(v, sub.name)
			if _, isStruct := v.(*value.Struct); !isStruct && !csIsNull(v) {
				exists = true // let GetField report the type error
			}
		}
		if exists {
			vals, err := csRef(c, v, sub, 1)
			switch {
			case err != nil && sub.kind == '.':
				return nil, err
			case err != nil:
				// Out-of-range element: it is created by the assignment.
			case len(vals) == 1:
				child = vals[0]
			default:
				return nil, interp.Errorf("", "invalid number of elements on RHS of cs-list assignment")
			}
		}
	}
	nv, err := csAssignChain(c, child, chain[1:], rhs, deleteNull)
	if err != nil {
		return nil, err
	}
	return csAssignChain(c, v, chain[:1], nv, false)
}

// csFieldChain parses the subscript arguments of getfield / setfield:
// strings are field names and cell arrays are index lists.
func csFieldChain(c *interp.Call, args []value.Value) ([]csSub, error) {
	chain := make([]csSub, 0, len(args))
	for _, a := range args {
		switch t := a.(type) {
		case *value.Cell:
			chain = append(chain, csSub{kind: '(', idx: t.Elems()})
		default:
			if !value.IsString(a) {
				return nil, c.Errorf("invalid index")
			}
			name, err := value.StringValue(a)
			if err != nil {
				return nil, c.Errorf("invalid index")
			}
			chain = append(chain, csSub{kind: '.', name: name})
		}
	}
	return chain, nil
}

func csGetfield(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	chain, err := csFieldChain(c, c.Args[1:])
	if err != nil {
		return nil, err
	}
	// A missing field is reported by name (unlike s.name in an expression).
	cur := c.Args[0]
	for _, sub := range chain {
		if st, ok := cur.(*value.Struct); ok && sub.kind == '.' && !st.Has(sub.name) {
			return nil, interp.Errorf("", "structure has no member '%s'", sub.name)
		}
		one, err := csRef(c, cur, sub, 1)
		if err != nil || len(one) != 1 {
			break
		}
		cur = one[0]
	}
	vals, err := csRefChain(c, c.Args[0], chain, 1)
	if err != nil {
		return nil, err
	}
	if len(vals) == 0 {
		return nil, c.Errorf("indexing produces no results")
	}
	return vals[:1], nil
}

func csSetfield(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) < 3 {
		return nil, c.InvalidCall()
	}
	n := len(c.Args)
	chain, err := csFieldChain(c, c.Args[1:n-1])
	if err != nil {
		return nil, err
	}
	return oneErr(csAssignChain(c, c.Args[0], chain, c.Args[n-1], false))
}

func csSubstruct(c *interp.Call) ([]value.Value, error) {
	n := len(c.Args)
	if n < 2 || n%2 != 0 {
		return nil, c.InvalidCall()
	}
	out := value.NewStructArray([]int{1, n / 2}, "type", "subs")
	for i := 0; i < n; i += 2 {
		typ, err := value.StringValue(c.Args[i])
		if err != nil || !value.IsString(c.Args[i]) || (typ != "()" && typ != "{}" && typ != ".") {
			return nil, c.Errorf("TYPE must be one of \"()\", \"{}\", or \".\"")
		}
		subs := c.Args[i+1]
		_, isCell := subs.(*value.Cell)
		isStr := value.IsString(subs)
		if typ == "." && !isStr {
			return nil, c.Errorf("for TYPE == ., SUBS must be a character string")
		}
		if typ != "." && !isCell {
			s, _ := value.StringValue(subs)
			if !isStr || s != ":" {
				return nil, c.Errorf("for TYPE == () or {}, SUBS must be a cell array or \":\"")
			}
		}
		out.SetAt(i/2, "type", c.Args[i])
		out.SetAt(i/2, "subs", value.Share(subs))
	}
	return one(out), nil
}

// csSubsChain converts a substruct-style struct array (fields type and
// subs) to a subscript chain.
func csSubsChain(c *interp.Call, v value.Value) ([]csSub, error) {
	s, ok := v.(*value.Struct)
	if !ok || !s.Has("type") || !s.Has("subs") {
		return nil, c.Errorf("IDX must be a struct array with fields 'type' and 'subs'")
	}
	chain := make([]csSub, s.Numel())
	for i := range chain {
		tv, _ := s.GetAt(i, "type")
		sv, _ := s.GetAt(i, "subs")
		typ, err := value.StringValue(tv)
		if err != nil {
			return nil, c.Errorf("type must be a string")
		}
		switch typ {
		case ".":
			name, err := value.StringValue(sv)
			if err != nil || !value.IsString(sv) {
				return nil, c.Errorf("subs must be a string for the \".\" type")
			}
			chain[i] = csSub{kind: '.', name: name}
		case "()", "{}":
			var idx []value.Value
			if cell, ok := sv.(*value.Cell); ok {
				idx = cell.Elems()
			} else if value.IsString(sv) {
				idx = []value.Value{sv}
			} else {
				return nil, c.Errorf("subs must be a cell array or \":\"")
			}
			chain[i] = csSub{kind: typ[0], idx: idx}
		default:
			return nil, c.Errorf("type must be one of \"()\", \"{}\", or \".\"")
		}
	}
	return chain, nil
}

func csSubsrefFn(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	chain, err := csSubsChain(c, c.Args[1])
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return one(c.Args[0]), nil
	}
	return csRefChain(c, c.Args[0], chain, c.Nargout)
}

func csSubsasgnFn(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	chain, err := csSubsChain(c, c.Args[1])
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return one(c.Args[2]), nil
	}
	return oneErr(csAssignChain(c, c.Args[0], chain, c.Args[2], true))
}
