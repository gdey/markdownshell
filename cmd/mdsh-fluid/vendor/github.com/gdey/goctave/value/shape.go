package value

import "math"

// restructure builds a value of v's kind with new dimensions rd, transforming
// each storage column with the given functions.
func restructure(v Value, rd []int, fs func(store) store, fv func([]Value) []Value) Value {
	switch x := v.(type) {
	case *Array:
		out := newArray(x.class, rd, fs(x.data))
		out.dq = x.dq
		return out
	case *Cell:
		data := fv(x.data)
		shareAll(data)
		return &Cell{dims: rd, data: data}
	case *Struct:
		out := &Struct{dims: rd, keys: append([]string(nil), x.keys...), vals: make([][]Value, len(x.keys))}
		for f := range x.keys {
			out.vals[f] = fv(x.vals[f])
			shareAll(out.vals[f])
		}
		return out
	}
	return v
}

// ReshapeDims resolves a reshape dimension list for an array of numel
// elements. At most one entry may be -1 (Octave's [] placeholder); it is
// computed from the others.
func ReshapeDims(numel int, dims []int) ([]int, error) {
	out := append([]int(nil), dims...)
	hole, known := -1, 1
	for i, d := range out {
		switch {
		case d == -1:
			if hole >= 0 {
				return nil, errf("reshape: only one dimension can be unknown")
			}
			hole = i
		case d < 0:
			return nil, errf("reshape: SIZE must be non-negative")
		default:
			known *= d
		}
	}
	if hole >= 0 {
		if known == 0 || numel%known != 0 {
			return nil, errf("reshape: SIZE is not divisible by the product of known dimensions (= %d)", known)
		}
		out[hole] = numel / known
	}
	return out, nil
}

// Reshape returns v with new dimensions and the same elements in
// column-major order. One dimension may be -1 (computed). The element count
// must be preserved: "reshape: can't reshape 2x3 array to 4x2 array".
func Reshape(v Value, dims ...int) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if _, ok := v.(*FuncHandle); ok || v == nil {
		return nil, errf("reshape: invalid argument")
	}
	if len(dims) == 1 {
		dims = []int{dims[0], 1}
	}
	d, err := ReshapeDims(v.Numel(), dims)
	if err != nil {
		return nil, err
	}
	rd := normDims(d)
	if numelOf(rd) != v.Numel() {
		return nil, errf("reshape: can't reshape %s array to %s array", DimsString(v.Dims()), DimsString(d))
	}
	return restructure(v, rd,
		func(s store) store { return s.clone() },
		func(e []Value) []Value { return cpSlice(e) }), nil
}

// Flatten returns v(:), a column with all elements.
func Flatten(v Value) Value {
	r, err := Reshape(v, v.Numel(), 1)
	if err != nil {
		return v
	}
	return r
}

// Permute rearranges the dimensions of v; perm is a 1-based permutation of
// 1..n with n >= ndims(v), as for Octave's permute.
func Permute(v Value, perm []int) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if _, ok := v.(*FuncHandle); ok || v == nil {
		return nil, errf("permute: invalid argument")
	}
	k := len(perm)
	bad := errf("permute: PERM is not a valid permutation vector")
	if k < len(v.Dims()) {
		return nil, bad
	}
	seen := mk[bool](k)
	p0 := make([]int, k)
	for i, p := range perm {
		if p < 1 || p > k || seen[p-1] {
			return nil, bad
		}
		seen[p-1] = true
		p0[i] = p - 1
	}
	d := padDims(v.Dims(), k)
	rd := make([]int, k)
	for i := range rd {
		rd[i] = d[p0[i]]
	}
	return restructure(v, normDims(rd),
		func(s store) store { return s.permute(d, p0) },
		func(e []Value) []Value { return permuteSlice(e, d, p0) }), nil
}

// Squeeze removes singleton dimensions (a 2-d value is returned unchanged).
func Squeeze(v Value) Value {
	d := v.Dims()
	if len(d) <= 2 {
		return v
	}
	var rd []int
	for _, x := range d {
		if x != 1 {
			rd = append(rd, x)
		}
	}
	if len(rd) == 1 {
		// Octave: a 1x1xN array squeezes to Nx1.
		rd = []int{rd[0], 1}
	}
	r, err := Reshape(v, rd...)
	if err != nil {
		return v
	}
	return r
}

// Resize returns v resized to dims like Octave's resize: elements keep their
// subscripts, the array is truncated or padded with the class's zero.
func Resize(v Value, dims ...int) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if _, ok := v.(*FuncHandle); ok || v == nil {
		return nil, errf("resize: invalid argument")
	}
	for _, d := range dims {
		if d < 0 {
			return nil, errf("resize: SIZE must be non-negative")
		}
	}
	rd := ctorDims(dims)
	od := v.Dims()
	return restructure(v, rd,
		func(s store) store { return s.clone().resize(od, rd) },
		func(e []Value) []Value {
			return resizeSlice(cpSlice(e), od, rd, Value(nullMatrix))
		}), nil
}

// Real returns the real part of a numeric array (the array itself when it is
// not complex).
func Real(v Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("real", v)
	if err != nil {
		return nil, err
	}
	if !a.IsComplex() {
		return a, nil
	}
	return newArray(a.class, append([]int(nil), a.dims...), fromF64(a.class, storeF64(a.data))), nil
}

// Imag returns the imaginary part of a numeric array (zeros of the same
// class for a real array; double for logical and char).
func Imag(v Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("imag", v)
	if err != nil {
		return nil, err
	}
	c := a.class
	if c == Logical || c == Char {
		c = Double
	}
	if !a.IsComplex() {
		return Zeros(c, a.dims...), nil
	}
	zs := storeC128(a.data)
	out := mk[float64](len(zs))
	for i, z := range zs {
		out[i] = imag(z)
	}
	return newArray(c, append([]int(nil), a.dims...), fromF64(c, out)), nil
}

// Conj returns the complex conjugate (the array itself when it is real).
func Conj(v Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("conj", v)
	if err != nil {
		return nil, err
	}
	if !a.IsComplex() {
		return a, nil
	}
	out := a.cloneArr()
	conjInPlace(out)
	return out, nil
}

// Abs returns the element-wise absolute value (complex modulus). Integer
// classes keep their class and saturate (abs(int8(-128)) is 127); logical
// and char give double.
func Abs(v Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	r, err := absValue(v)
	if err != nil {
		return nil, err
	}
	// The absolute value of a diagonal matrix is a diagonal matrix.
	if src, ok := v.(*Array); ok && src.diag {
		if out, ok := r.(*Array); ok && out != src && len(out.dims) == 2 && out.Numel() > 1 {
			out.diag = true
		}
	}
	return r, nil
}

func absValue(v Value) (Value, error) {
	a, err := asArray("abs", v)
	if err != nil {
		return nil, err
	}
	dims := append([]int(nil), a.dims...)
	if a.IsComplex() {
		zs := storeC128(a.data)
		out := mk[float64](len(zs))
		for i, z := range zs {
			out[i] = math.Hypot(real(z), imag(z))
		}
		return newArray(a.class, dims, fromF64(a.class, out)), nil
	}
	switch d := a.data.(type) {
	case vec[int64]:
		out := mkVec[int64](len(d))
		for i, x := range d {
			switch {
			case x == math.MinInt64:
				out[i] = math.MaxInt64
			case x < 0:
				out[i] = -x
			default:
				out[i] = x
			}
		}
		return newArray(a.class, dims, out), nil
	case vec[uint64]:
		return a, nil
	}
	xs := storeF64(a.data)
	out := mk[float64](len(xs))
	for i, x := range xs {
		out[i] = math.Abs(x)
	}
	c := a.class
	if c == Logical || c == Char {
		c = Double
	}
	return newArray(c, dims, fromF64(c, out)), nil
}
