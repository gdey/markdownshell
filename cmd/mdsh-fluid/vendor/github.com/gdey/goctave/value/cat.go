package value

import "math"

// HorzCat implements horzcat(a, b, ...); see MatHorzCat for [a, b, ...].
func HorzCat(vals ...Value) (Value, error) { return Cat(2, vals...) }

// VertCat implements vertcat(a, b, ...); see MatVertCat for [a; b; ...].
func VertCat(vals ...Value) (Value, error) { return Cat(1, vals...) }

// MatHorzCat implements the matrix expression [a, b, ...]. It differs
// from HorzCat only in the error for mismatched dimensions, which names
// them ("horizontal dimensions mismatch (1x2 vs 2x1)") where the function
// form says "cat: dimension mismatch".
func MatHorzCat(vals ...Value) (Value, error) { return catImpl(1, true, vals) }

// MatVertCat implements the matrix expression [a; b; ...]; see
// MatHorzCat.
func MatVertCat(vals ...Value) (Value, error) { return catImpl(0, true, vals) }

func isNull2D(v Value) bool {
	d := v.Dims()
	return len(d) == 2 && d[0] == 0 && d[1] == 0
}

// catSelect decides which operands take part in a concatenation along the
// 0-based dimension dim and returns their indices and the result dimensions.
// 0x0 operands are always skipped (in a matrix expression 1x0 and 0x1
// operands too); every other operand must fit. bracket selects the rules
// and error wording of a matrix expression.
func catSelect(dim int, dimsList [][]int, bracket bool) (sel []int, rd []int, err error) {
	k := dim + 1
	for _, d := range dimsList {
		k = max(k, len(d))
	}
	fits := func(acc, d []int) bool {
		for i := 0; i < k; i++ {
			if i != dim && acc[i] != d[i] {
				return false
			}
		}
		return true
	}
	var acc []int
	for i, d0 := range dimsList {
		if len(d0) == 2 && d0[0] == 0 && d0[1] == 0 {
			continue
		}
		if bracket && len(d0) == 2 && d0[0]+d0[1] == 1 {
			continue // [zeros(1,0); x] is x, cat(1, zeros(1,0), x) is not
		}
		d := padDims(d0, k)
		if acc == nil {
			acc = append([]int(nil), d...)
			sel = append(sel, i)
			continue
		}
		if fits(acc, d) {
			acc[dim] += d[dim]
			sel = append(sel, i)
			continue
		}
		if bracket {
			a, b := DimsString(normDims(acc)), DimsString(d0)
			switch dim {
			case 0:
				return nil, nil, errf("vertical dimensions mismatch (%s vs %s)", a, b)
			case 1:
				return nil, nil, errf("horizontal dimensions mismatch (%s vs %s)", a, b)
			}
		}
		return nil, nil, errf("cat: dimension mismatch")
	}
	if acc == nil {
		return nil, []int{0, 0}, nil
	}
	return sel, normDims(acc), nil
}

// catChunks calls emit(i, off, n) for every contiguous run of n elements
// starting at off in operand sel[i], in the order the runs appear in the
// column-major result.
func catChunks(dim int, rd []int, sel []int, dimsList [][]int, emit func(i, off, n int)) {
	k := max(len(rd), dim+1)
	r := padDims(rd, k)
	inner := numelOf(r[:dim])
	outer := numelOf(r[dim+1:])
	for o := 0; o < outer; o++ {
		for _, i := range sel {
			n := inner * padDims(dimsList[i], k)[dim]
			if n > 0 {
				emit(i, o*n, n)
			}
		}
	}
}

func catErr(a, b Value) *Error {
	name := func(v Value) string {
		if _, ok := v.(*Struct); ok {
			return "struct"
		}
		return TypeName(v)
	}
	if _, ok := a.(*FuncHandle); ok {
		return errf("octave_base_value::resize (): wrong type argument 'function handle'")
	}
	if _, ok := b.(*FuncHandle); ok {
		return errf("octave_base_value::resize (): wrong type argument 'function handle'")
	}
	return errf("concatenation operator not implemented for '%s' by '%s' operations", name(a), name(b))
}

// Cat concatenates along dimension dim (1-based; 1 is vertical, 2 is
// horizontal) with Octave's promotion rules: any char operand makes the
// result char; otherwise an integer class wins (the leftmost one), then
// single; the result is logical only if every operand is logical; a cell
// operand makes the result a cell (non-cell operands are wrapped); struct
// arrays must have identical field sets. Empty [] operands are skipped.
func Cat(dim int, vals ...Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if dim < 1 {
		return nil, errf("cat: DIM must be a valid dimension")
	}
	return catImpl(dim-1, false, vals)
}

func catImpl(dim int, bracket bool, vals []Value) (Value, error) {
	if len(vals) == 0 {
		return Empty(), nil
	}
	anyCell, anyStruct, anyMap := false, false, false
	for _, v := range vals {
		switch v.(type) {
		case nil:
			return nil, errf("invalid use of undefined value")
		case *Map:
			anyMap = true
		case *Cell:
			anyCell = true
		case *Struct:
			anyStruct = true
		}
	}
	if anyCell {
		return catCells(dim, bracket, vals)
	}
	if anyStruct {
		return catStructs(dim, bracket, vals)
	}
	if anyMap {
		return catMaps(dim, vals)
	}
	arrs := make([]*Array, len(vals))
	for i, v := range vals {
		a, ok := v.(*Array)
		if !ok {
			other := v
			if len(vals) > 1 {
				other = vals[(i+1)%len(vals)]
				if i > 0 {
					return nil, catErr(vals[i-1], v)
				}
			}
			return nil, catErr(v, other)
		}
		arrs[i] = a
	}
	return catArrays(dim, bracket, arrs)
}

func catArrays(dim int, bracket bool, arrs []*Array) (Value, error) {
	// Result class.
	rc := Class(-1)
	allLogical, anyChar, anySingle, cplx, dq := true, false, false, false, false
	for _, a := range arrs {
		if a.class != Logical {
			allLogical = false
		}
		if a.class == Char {
			anyChar = true
			dq = dq || a.dq
		}
		if a.class == Single {
			anySingle = true
		}
		if a.class.IsInteger() && rc < 0 {
			rc = a.class
		}
		cplx = cplx || a.IsComplex()
	}
	switch {
	case anyChar:
		rc = Char
	case rc >= 0:
	case anySingle:
		rc = Single
	case allLogical:
		rc = Logical
	default:
		rc = Double
	}
	if cplx && rc == Char {
		for _, a := range arrs {
			if a.IsComplex() {
				return nil, errf("octave_base_value::char_array_value(): wrong type argument '%s'", TypeName(a))
			}
		}
	}
	if cplx && !rc.IsFloat() {
		for i, a := range arrs {
			if a.IsComplex() {
				j := i - 1
				if i == 0 {
					j = min(1, len(arrs)-1)
					return nil, catErr(a, arrs[j])
				}
				return nil, catErr(arrs[j], a)
			}
		}
	}
	if dim == 0 && anyChar {
		arrs = padCharRows(arrs)
	}
	dimsList := make([][]int, len(arrs))
	for i, a := range arrs {
		dimsList[i] = a.dims
	}
	sel, rd, err := catSelect(dim, dimsList, bracket)
	if err != nil {
		return nil, err
	}
	conv := make([]store, len(arrs))
	for _, i := range sel {
		a := arrs[i]
		switch {
		case a.class == rc && a.IsComplex() == cplx:
			conv[i] = a.data
		case rc == Char:
			conv[i] = catCharStore(a)
		default:
			conv[i] = convertStore(a, rc, cplx)
		}
	}
	var out store
	if cplx {
		out = fromC128(rc, nil).alloc(numelOf(rd))
	} else {
		out = newStore(rc, 0).alloc(numelOf(rd))
	}
	catChunks(dim, rd, sel, dimsList, func(i, off, n int) {
		out = out.appendRange(conv[i], off, n)
	})
	res := newArray(rc, rd, out)
	res.dq = dq
	if cplx {
		// A concatenation whose imaginary parts are all zero is real.
		if n := narrowArr(res); n != nil {
			return n, nil
		}
	}
	return res, nil
}

func catCells(dim int, bracket bool, vals []Value) (Value, error) {
	cells := make([]*Cell, 0, len(vals))
	for _, v := range vals {
		switch x := v.(type) {
		case *Cell:
			cells = append(cells, x)
		default:
			if isNull2D(v) {
				if _, isArr := v.(*Array); isArr {
					continue
				}
			}
			cells = append(cells, &Cell{dims: []int{1, 1}, data: []Value{v}})
		}
	}
	dimsList := make([][]int, len(cells))
	for i, c := range cells {
		dimsList[i] = c.dims
	}
	sel, rd, err := catSelect(dim, dimsList, bracket)
	if err != nil {
		return nil, err
	}
	out := mkCap[Value](0, numelOf(rd))
	catChunks(dim, rd, sel, dimsList, func(i, off, n int) {
		out = append(out, cells[i].data[off:off+n]...)
	})
	shareAll(out)
	return &Cell{dims: rd, data: out}, nil
}

func catStructs(dim int, bracket bool, vals []Value) (Value, error) {
	var ss []*Struct
	for i, v := range vals {
		switch x := v.(type) {
		case *Struct:
			ss = append(ss, x)
		default:
			if _, isArr := v.(*Array); isArr && isNull2D(v) {
				continue
			}
			if i == 0 {
				return nil, catErr(v, vals[min(1, len(vals)-1)])
			}
			return nil, catErr(vals[i-1], v)
		}
	}
	first := ss[0]
	for _, s := range ss[1:] {
		if !first.sameFields(s) {
			return nil, errf("cat: field names mismatch in concatenating structs")
		}
	}
	dimsList := make([][]int, len(ss))
	for i, s := range ss {
		dimsList[i] = s.dims
	}
	sel, rd, err := catSelect(dim, dimsList, bracket)
	if err != nil {
		return nil, err
	}
	out := &Struct{dims: rd, keys: append([]string(nil), first.keys...), vals: make([][]Value, len(first.keys))}
	for f, k := range first.keys {
		col := mkCap[Value](0, numelOf(rd))
		catChunks(dim, rd, sel, dimsList, func(i, off, n int) {
			col = append(col, ss[i].vals[ss[i].fieldIndex(k)][off:off+n]...)
		})
		shareAll(col)
		out.vals[f] = col
	}
	return out, nil
}

// padCharRows implements Octave's rule for vertical concatenation of
// strings: when every operand is a 2-D char array, shorter ones are padded
// on the right with blanks so that ['abc'; 'de'] is a 2x3 char matrix.
// Operands of any other class leave the list unchanged (and a width
// mismatch is then an error as usual).
func padCharRows(arrs []*Array) []*Array {
	w, differ := -1, false
	for _, a := range arrs {
		if a.class != Char || len(a.dims) != 2 {
			return arrs
		}
		if a.dims[0] == 0 && a.dims[1] == 0 {
			continue
		}
		if w >= 0 && a.dims[1] != w {
			differ = true
		}
		w = max(w, a.dims[1])
	}
	if !differ {
		return arrs
	}
	out := make([]*Array, len(arrs))
	for i, a := range arrs {
		r, c := a.dims[0], a.dims[1]
		if c == w || (r == 0 && c == 0) {
			out[i] = a
			continue
		}
		src, _ := Data[uint8](a)
		dst := mk[uint8](satMul(r, w))
		for k := range dst {
			dst[k] = ' '
		}
		copy(dst, src)
		p := newArray(Char, []int{r, w}, vec[uint8](dst))
		p.dq = a.dq
		out[i] = p
	}
	return out
}

// catCharStore converts a numeric or logical operand of a char
// concatenation to characters the way Octave does: the value is truncated
// to a 32-bit integer (saturating; NaN is 0) and its low byte kept, so
// ['a' 66.7] is "aB", 300 becomes 44 and -1 becomes 255.
func catCharStore(a *Array) store {
	xs := storeF64(a.data)
	out := mkVec[uint8](len(xs))
	for i, x := range xs {
		var n int32
		switch {
		case x != x:
			n = 0
		case x >= math.MaxInt32:
			n = math.MaxInt32
		case x <= math.MinInt32:
			n = math.MinInt32
		default:
			n = int32(x)
		}
		out[i] = uint8(n)
	}
	return out
}
