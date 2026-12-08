package value

import "math"

// maxRangeLen bounds the number of elements Range will materialise.
const maxRangeLen = 1 << 31

// RangeLen returns the number of elements of base:step:limit using Octave's
// rule: floor((limit-base)/step) + 1 computed with a small relative
// tolerance, so that 0:0.1:1 has 11 elements. The result is 0 for an empty
// range (zero step, wrong direction, or a NaN operand).
func RangeLen(base, step, limit float64) float64 {
	if step == 0 || base != base || step != step || limit != limit {
		return 0
	}
	if (step > 0 && base > limit) || (step < 0 && base < limit) {
		return 0
	}
	q := (limit - base) / step
	const ct = 3 * 2.220446049250313e-16
	n := math.Floor(q*(1+ct)) + 1
	if n < 0 {
		return 0
	}
	return n
}

// Range returns the materialised range base:step:limit as a 1xN double row
// (1x0 when empty), marked as a range (see Array.IsRange). The final
// element never overshoots limit. A NaN operand gives the single element
// NaN; an infinite step gives just the base; an infinite number of
// elements is an error.
func Range(base, step, limit float64) (_ *Array, err error) {
	defer RecoverAlloc(&err)
	if base != base || step != step || limit != limit {
		return newArray(Double, []int{1, 1}, vec[float64]{math.NaN()}), nil
	}
	empty := func() (*Array, error) {
		out := newArray(Double, []int{1, 0}, vec[float64]{})
		out.rng = &rangeInfo{base: base, inc: step, limit: limit}
		return out, nil
	}
	if step == 0 || (step > 0 && base > limit) || (step < 0 && base < limit) {
		return empty()
	}
	if math.IsInf(base, 0) || math.IsInf(limit, 0) {
		if base == limit {
			return newArray(Double, []int{1, 1}, vec[float64]{math.NaN()}), nil
		}
		if !math.IsInf(step, 0) || math.IsInf(base, 0) {
			return nil, &Error{ID: "Octave:range-too-large", Msg: "range with infinite number of elements cannot be stored"}
		}
	}
	if math.IsInf(step, 0) {
		out := newArray(Double, []int{1, 1}, vec[float64]{base})
		return out, nil
	}
	nf := RangeLen(base, step, limit)
	if nf > maxRangeLen || math.IsInf(nf, 0) {
		return nil, &Error{ID: "Octave:out-of-memory", Msg: "out of memory or dimension too large for Octave's index type"}
	}
	n := int(nf)
	data := mk[float64](n)
	for i := range data {
		data[i] = RangeElem(base, step, i)
	}
	if n > 0 {
		last := data[n-1]
		if (step > 0 && last > limit) || (step < 0 && last < limit) {
			data[n-1] = limit
		}
	}
	out := newArray(Double, []int{1, n}, vec[float64](data))
	// The limit is kept as written because Octave sizes the columns of a
	// displayed range by it (1:2:10 is as wide as 10). A fractional limit
	// of an all-integer range is cut to its integer part, so that 1:2.9
	// still displays as the integers it holds.
	if base == math.Trunc(base) && step == math.Trunc(step) && limit != math.Trunc(limit) {
		limit = math.Trunc(limit)
	}
	out.rng = &rangeInfo{base: base, inc: step, limit: limit}
	return out, nil
}

// RangeElem returns element i (0-based) of the range base:step:... The
// first element is the base itself (so -0:0 starts at -0); the others are
// base + i*step evaluated with a fused multiply-add, which is what the
// reference Octave build computes ((-1:0.1:1)(11) is 5.5511e-17, not 0).
func RangeElem(base, step float64, i int) float64 {
	if i == 0 {
		return base
	}
	if !HardwareFMA {
		// When i*step is exact (any integer step, so every for-loop over an
		// integer range) a separate multiply and add round only once, like
		// the fused operation; skip the slow software FMA then.
		if p := float64(float64(i) * step); step == math.Trunc(step) && math.Abs(p) < 1<<53 {
			return p + base
		}
	}
	return math.FMA(float64(i), step, base)
}

// floatClass is the result class of a real-valued map over class c: single
// stays single, everything else becomes double.
func floatClass(c Class) Class {
	if c == Single {
		return Single
	}
	return Double
}

// MapFloat applies f to every element of a real array. Double, logical and
// char inputs give double; single gives single; integer classes keep their
// class (the result is rounded and saturated). Complex input is an error;
// use MapComplex or MapFloatOrComplex.
func MapFloat(v Value, f func(float64) float64) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	if a.IsComplex() {
		return nil, errf("wrong type argument 'complex matrix'")
	}
	xs := storeF64(a.data)
	out := mk[float64](len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	c := a.class
	if !c.IsInteger() {
		c = floatClass(c)
	}
	return newArray(c, append([]int(nil), a.dims...), fromF64(c, out)), nil
}

// MapComplex applies f to every element of an array viewed as complex. The
// result is double (single for single input) and is narrowed to real when
// every imaginary part is zero.
func MapComplex(v Value, f func(complex128) complex128) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	zs := storeC128(a.data)
	out := mk[complex128](len(zs))
	for i, z := range zs {
		out[i] = f(z)
	}
	return complexResult(floatClass(a.class), append([]int(nil), a.dims...), out), nil
}

// MapFloatOrComplex applies a function that is real on part of the real
// line (sqrt, log, acos, ...). For real input fr is tried on every element;
// if it reports ok == false for any element (out of the real domain), or if
// the input is complex, the whole result is computed with fc instead. The
// result is double (single for single input), narrowed when possible.
func MapFloatOrComplex(v Value, fr func(float64) (y float64, ok bool), fc func(complex128) complex128) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	if !a.IsComplex() {
		xs := storeF64(a.data)
		out := mk[float64](len(xs))
		real := true
		for i, x := range xs {
			y, ok := fr(x)
			if !ok {
				real = false
				break
			}
			out[i] = y
		}
		if real {
			c := floatClass(a.class)
			return newArray(c, append([]int(nil), a.dims...), fromF64(c, out)), nil
		}
	}
	return MapComplex(v, fc)
}

// MapBool applies a predicate to every element (real part) of an array and
// returns a logical array of the same size.
func MapBool(v Value, f func(float64) bool) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	xs := storeF64(a.data)
	out := mkVec[bool](len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return newArray(Logical, append([]int(nil), a.dims...), out), nil
}

// BroadcastFloat applies f to every broadcast pair of elements of two real
// arrays (atan2, mod, rem, hypot, two-argument max/min, ...). The result
// class follows the arithmetic rules (integer class wins and saturates,
// single over double, logical/char as double); two different integer
// classes are an error. name prefixes the nonconformant-arguments error.
func BroadcastFloat(name string, a, b Value, f func(x, y float64) float64) (_ Value, err error) {
	// Fast path: two real double scalars (mod(i, 7) in a loop) give a
	// double scalar, exactly as the general path below would.
	if x, ok := a.(*Array); ok && x.class == Double {
		if y, ok := b.(*Array); ok && y.class == Double {
			xv, ok1 := x.data.(vec[float64])
			yv, ok2 := y.data.(vec[float64])
			if ok1 && ok2 && len(xv) == 1 && len(yv) == 1 && len(x.dims) == 2 && len(y.dims) == 2 {
				return Scalar(f(xv[0], yv[0])), nil
			}
		}
	}
	defer RecoverAlloc(&err)
	x, err := asArray(name, a)
	if err != nil {
		return nil, err
	}
	y, err := asArray(name, b)
	if err != nil {
		return nil, err
	}
	rc, ok := arithClass(x.class, y.class)
	if !ok || x.IsComplex() || y.IsComplex() {
		return nil, errf("%s: invalid combination of argument types '%s' and '%s'", name, TypeName(a), TypeName(b))
	}
	rd, err := broadcastDims(name, x.dims, y.dims)
	if err != nil {
		return nil, err
	}
	out := bcast(x.dims, y.dims, rd, storeF64(x.data), storeF64(y.data), f)
	return newArray(rc, rd, fromF64(rc, out)), nil
}

// DefaultDim returns the 1-based first non-singleton dimension of dims (1
// when every dimension is 1), the default DIM of Octave's reductions.
func DefaultDim(dims []int) int {
	for i, d := range dims {
		if d != 1 {
			return i + 1
		}
	}
	return 1
}

// alongDim drives fn over every vector of in (dims) along the 0-based
// dimension dim. Each call receives the n input elements of one vector and
// writes m output elements.
func alongDim[T any](dims []int, dim int, in []T, m int, fn func(in, out []T)) (out []T, rd []int) {
	d := padDims(dims, dim+1)
	n := d[dim]
	stride := numelOf(d[:dim])
	outer := numelOf(d[dim+1:])
	rd = append([]int(nil), d...)
	rd[dim] = m
	out = mk[T](numelOf(rd))
	if len(out) == 0 {
		return out, normDims(rd)
	}
	ibuf, obuf := mk[T](n), mk[T](m)
	for o := 0; o < outer; o++ {
		for s := 0; s < stride; s++ {
			ib := o*stride*n + s
			for i := 0; i < n; i++ {
				ibuf[i] = in[ib+i*stride]
			}
			fn(ibuf, obuf)
			ob := o*stride*m + s
			for i := 0; i < m; i++ {
				out[ob+i*stride] = obuf[i]
			}
		}
	}
	return out, normDims(rd)
}

func dimArg(v Value, dim int) (int, error) {
	if dim < 0 {
		return 0, errf("DIM must be a valid dimension")
	}
	if dim == 0 {
		return DefaultDim(v.Dims()) - 1, nil
	}
	return dim - 1, nil
}

// ReduceDim reduces a real array along dimension dim (1-based; 0 selects the
// first non-singleton dimension) by calling fn on each vector along that
// dimension; the dimension becomes 1. The result is double (single for
// single input). The slice passed to fn is reused between calls.
//
// Note that a 0x0 input reduces along dimension 1 to a 1x0 result; built-ins
// such as sum, which return a scalar for [], handle that case themselves.
func ReduceDim(v Value, dim int, fn func(xs []float64) float64) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return ApplyDim(v, dim, func(int) int { return 1 }, func(in, out []float64) { out[0] = fn(in) })
}

// ReduceDimComplex is ReduceDim for arrays viewed as complex; the result is
// narrowed to real when possible.
func ReduceDimComplex(v Value, dim int, fn func(zs []complex128) complex128) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return ApplyDimComplex(v, dim, func(int) int { return 1 }, func(in, out []complex128) { out[0] = fn(in) })
}

// ApplyDim maps every vector of a real array along dimension dim (1-based; 0
// selects the first non-singleton dimension) to a vector of outLen(n)
// elements, where n is the input length along that dimension: fn reads in
// and fills out. It generalises reductions (outLen 1), cumulative
// operations and sorting (outLen n) and differences (outLen n-1). The
// result is double (single for single input). The slices passed to fn are
// reused between calls.
func ApplyDim(v Value, dim int, outLen func(n int) int, fn func(in, out []float64)) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	d, err := dimArg(v, dim)
	if err != nil {
		return nil, err
	}
	m := max(outLen(padDims(a.dims, d+1)[d]), 0)
	out, rd := alongDim(a.dims, d, storeF64(a.data), m, fn)
	c := floatClass(a.class)
	return newArray(c, rd, fromF64(c, out)), nil
}

// ApplyDimComplex is ApplyDim for arrays viewed as complex; the result is
// narrowed to real when possible.
func ApplyDimComplex(v Value, dim int, outLen func(n int) int, fn func(in, out []complex128)) (_ Value, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	d, err := dimArg(v, dim)
	if err != nil {
		return nil, err
	}
	m := max(outLen(padDims(a.dims, d+1)[d]), 0)
	out, rd := alongDim(a.dims, d, storeC128(a.data), m, fn)
	return complexResult(floatClass(a.class), rd, out), nil
}
