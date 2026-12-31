package value

import (
	"math"
)

type integer interface {
	int8 | int16 | int32 | int64 | uint8 | uint16 | uint32 | uint64
}

type realElem interface {
	integer | float32 | float64
}

// intLim describes the range of an integer class.
type intLim struct {
	lo       int64
	hi       uint64
	loF, hiF float64 // loF == float64(lo); hiF is hi rounded to float64
}

func intLimOf(c Class) intLim {
	switch c {
	case Int8:
		return intLim{math.MinInt8, math.MaxInt8, math.MinInt8, math.MaxInt8}
	case Int16:
		return intLim{math.MinInt16, math.MaxInt16, math.MinInt16, math.MaxInt16}
	case Int32:
		return intLim{math.MinInt32, math.MaxInt32, math.MinInt32, math.MaxInt32}
	case Int64:
		return intLim{math.MinInt64, math.MaxInt64, -0x1p63, 0x1p63}
	case UInt8, Char:
		return intLim{0, math.MaxUint8, 0, math.MaxUint8}
	case UInt16:
		return intLim{0, math.MaxUint16, 0, math.MaxUint16}
	case UInt32:
		return intLim{0, math.MaxUint32, 0, math.MaxUint32}
	}
	return intLim{0, math.MaxUint64, 0, 0x1p64}
}

// IntRange returns the smallest and largest value of integer class c as
// float64 (the int64/uint64 extremes are rounded to the nearest double).
func IntRange(c Class) (lo, hi float64) {
	l := intLimOf(c)
	return l.loF, l.hiF
}

func toF64s[T realElem](xs []T) []float64 {
	out := mk[float64](len(xs))
	for i, x := range xs {
		out[i] = float64(x)
	}
	return out
}

// f64ToInt converts with Octave's rule: NaN -> 0, round half away from zero,
// saturate.
func f64ToInt[T integer](x float64, lim intLim) T {
	switch {
	case x != x:
		return 0
	case x >= lim.hiF:
		return T(lim.hi)
	case x <= lim.loF:
		return T(lim.lo)
	}
	return T(math.Round(x))
}

func f64ToInts[T integer](xs []float64, c Class) vec[T] {
	lim := intLimOf(c)
	out := mkVec[T](len(xs))
	for i, x := range xs {
		out[i] = f64ToInt[T](x, lim)
	}
	return out
}

func i64ToInts[T integer](xs []int64, c Class) vec[T] {
	lim := intLimOf(c)
	out := mkVec[T](len(xs))
	for i, x := range xs {
		switch {
		case x < lim.lo:
			out[i] = T(lim.lo)
		case x > 0 && uint64(x) > lim.hi:
			out[i] = T(lim.hi)
		default:
			out[i] = T(x)
		}
	}
	return out
}

func u64ToInts[T integer](xs []uint64, c Class) vec[T] {
	lim := intLimOf(c)
	out := mkVec[T](len(xs))
	for i, x := range xs {
		if x > lim.hi {
			out[i] = T(lim.hi)
		} else {
			out[i] = T(x)
		}
	}
	return out
}

func toI64s[T integer](xs []T) []int64 {
	out := mk[int64](len(xs))
	for i, x := range xs {
		out[i] = int64(x)
	}
	return out
}

// storeF64 returns the elements as float64 (real parts for complex). The
// result aliases the store for vec[float64].
func storeF64(s store) []float64 {
	switch d := s.(type) {
	case vec[float64]:
		return d
	case vec[float32]:
		out := toF64s(d)
		for i, x := range d {
			if x != x && math.Float32bits(x) == naSingleBits {
				out[i] = math.Float64frombits(naDoubleBits) // single NA
			}
		}
		return out
	case vec[int8]:
		return toF64s(d)
	case vec[int16]:
		return toF64s(d)
	case vec[int32]:
		return toF64s(d)
	case vec[int64]:
		return toF64s(d)
	case vec[uint8]:
		return toF64s(d)
	case vec[uint16]:
		return toF64s(d)
	case vec[uint32]:
		return toF64s(d)
	case vec[uint64]:
		return toF64s(d)
	case vec[bool]:
		out := mk[float64](len(d))
		for i, b := range d {
			if b {
				out[i] = 1
			}
		}
		return out
	case vec[complex128]:
		out := mk[float64](len(d))
		for i, z := range d {
			out[i] = real(z)
		}
		return out
	case vec[complex64]:
		out := mk[float64](len(d))
		for i, z := range d {
			out[i] = float64(real(z))
		}
		return out
	}
	return nil
}

// storeC128 returns the elements as complex128, aliasing vec[complex128].
func storeC128(s store) []complex128 {
	switch d := s.(type) {
	case vec[complex128]:
		return d
	case vec[complex64]:
		out := mk[complex128](len(d))
		for i, z := range d {
			out[i] = complex128(z)
		}
		return out
	}
	f := storeF64(s)
	out := mk[complex128](len(f))
	for i, x := range f {
		out[i] = complex(x, 0)
	}
	return out
}

// storeI64 returns the elements of an integer (not uint64) or logical store
// as int64.
func storeI64(s store) ([]int64, bool) {
	switch d := s.(type) {
	case vec[int8]:
		return toI64s(d), true
	case vec[int16]:
		return toI64s(d), true
	case vec[int32]:
		return toI64s(d), true
	case vec[int64]:
		return d, true
	case vec[uint8]:
		return toI64s(d), true
	case vec[uint16]:
		return toI64s(d), true
	case vec[uint32]:
		return toI64s(d), true
	}
	return nil, false
}

// fromF64 converts float64 data to storage of class c with Octave's
// conversion rules. For Double the slice itself is adopted. For Logical any
// nonzero value (including NaN) is true; callers that must reject NaN check
// beforehand.
func fromF64(c Class, xs []float64) store {
	switch c {
	case Single:
		out := mkVec[float32](len(xs))
		for i, x := range xs {
			if x != x && math.Float64bits(x)&0xFFFFFFFF == naLow {
				// NA keeps its identity in single precision.
				out[i] = math.Float32frombits(naSingleBits)
				continue
			}
			out[i] = float32(x)
		}
		return out
	case Int8:
		return f64ToInts[int8](xs, c)
	case Int16:
		return f64ToInts[int16](xs, c)
	case Int32:
		return f64ToInts[int32](xs, c)
	case Int64:
		return f64ToInts[int64](xs, c)
	case UInt8, Char:
		return f64ToInts[uint8](xs, c)
	case UInt16:
		return f64ToInts[uint16](xs, c)
	case UInt32:
		return f64ToInts[uint32](xs, c)
	case UInt64:
		return f64ToInts[uint64](xs, c)
	case Logical:
		out := mkVec[bool](len(xs))
		for i, x := range xs {
			out[i] = x != 0
		}
		return out
	}
	return vec[float64](xs)
}

func fromI64(c Class, xs []int64) store {
	switch c {
	case Int8:
		return i64ToInts[int8](xs, c)
	case Int16:
		return i64ToInts[int16](xs, c)
	case Int32:
		return i64ToInts[int32](xs, c)
	case Int64:
		return vec[int64](cpSlice(xs))
	case UInt8, Char:
		return i64ToInts[uint8](xs, c)
	case UInt16:
		return i64ToInts[uint16](xs, c)
	case UInt32:
		return i64ToInts[uint32](xs, c)
	}
	return i64ToInts[uint64](xs, c)
}

func fromU64(c Class, xs []uint64) store {
	switch c {
	case Int8:
		return u64ToInts[int8](xs, c)
	case Int16:
		return u64ToInts[int16](xs, c)
	case Int32:
		return u64ToInts[int32](xs, c)
	case Int64:
		return u64ToInts[int64](xs, c)
	case UInt8, Char:
		return u64ToInts[uint8](xs, c)
	case UInt16:
		return u64ToInts[uint16](xs, c)
	case UInt32:
		return u64ToInts[uint32](xs, c)
	}
	return vec[uint64](cpSlice(xs))
}

// fromC128 builds complex storage for class Double or Single.
func fromC128(c Class, zs []complex128) store {
	if c == Single {
		out := mkVec[complex64](len(zs))
		for i, z := range zs {
			out[i] = complex64(z)
		}
		return out
	}
	return vec[complex128](zs)
}

// complexResult wraps a complex kernel result, narrowing to real when every
// imaginary part is zero. c is Double or Single.
func complexResult(c Class, dims []int, zs []complex128) *Array {
	for _, z := range zs {
		if imag(z) != 0 {
			return newArray(c, dims, fromC128(c, zs))
		}
	}
	re := mk[float64](len(zs))
	for i, z := range zs {
		re[i] = real(z)
	}
	return newArray(c, dims, fromF64(c, re))
}

func hasNaN(xs []float64) bool {
	for _, x := range xs {
		if x != x {
			return true
		}
	}
	return false
}

// convertStore returns FRESH storage holding a's elements converted to class
// c (real, or complex when cplx; cplx requires a floating-point class). The
// caller has validated the conversion.
func convertStore(a *Array, c Class, cplx bool) store {
	if cplx {
		zs := storeC128(a.data)
		if _, alias := a.data.(vec[complex128]); alias {
			zs = cpSlice(zs)
		}
		return fromC128(c, zs)
	}
	if c.IsInteger() || c == Char {
		if u, ok := a.data.(vec[uint64]); ok {
			return fromU64(c, u)
		}
		if a.class.IsInteger() || a.class == Char {
			if xs, ok := storeI64(a.data); ok {
				return fromI64(c, xs)
			}
		}
		return fromF64(c, storeF64(a.data))
	}
	if b, ok := a.data.(vec[bool]); ok && c == Logical {
		return b.clone()
	}
	xs := storeF64(a.data)
	if _, alias := a.data.(vec[float64]); alias {
		xs = cpSlice(xs)
	}
	return fromF64(c, xs)
}

func wrongType(v Value) *Error {
	switch v.(type) {
	case *Cell:
		return errf("wrong type argument 'cell array'")
	case *Struct:
		return errf("wrong type argument 'struct'")
	case *FuncHandle:
		return errf("wrong type argument 'function handle'")
	}
	return errf("wrong type argument")
}

// Convert converts v to class c with Octave's conversion rules: integer
// targets round half away from zero and saturate (NaN becomes 0); logical
// rejects NaN; char takes code points. A complex array converts only to
// double or single. Cells, structs and function handles convert only to
// their own class. v is returned unchanged when it already has class c.
func Convert(v Value, c Class) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if v.Class() == c {
		return v, nil
	}
	a, ok := v.(*Array)
	if !ok || !c.isArrayClass() {
		if !ok {
			return nil, wrongType(v)
		}
		// UNVERIFIED: exact wording for array -> cell/struct conversion.
		return nil, errf("invalid conversion from %s to %s", TypeName(v), c)
	}
	cplx := a.IsComplex()
	if cplx && c == Logical {
		// A complex number is true when it is not zero.
		bs, err := toBools(a)
		if err != nil {
			return nil, err
		}
		return newArray(Logical, append([]int(nil), a.dims...), vec[bool](append([]bool(nil), bs...))), nil
	}
	if cplx && !c.IsFloat() {
		// UNVERIFIED: Octave's behaviour and wording for complex -> integer,
		// logical or char conversion.
		return nil, errf("invalid conversion from %s to %s", TypeName(v), c)
	}
	if c == Logical && hasNaN(storeF64(a.data)) && a.class.IsFloat() {
		return nil, errf("invalid conversion from NaN to logical")
	}
	out := newArray(c, append([]int(nil), a.dims...), convertStore(a, c, cplx))
	return out, nil
}

// ToDouble converts v to class double (complex stays complex).
func ToDouble(v Value) (Value, error) { return Convert(v, Double) }

// ToSingle converts v to class single.
func ToSingle(v Value) (Value, error) { return Convert(v, Single) }

// ToLogical converts v to logical. NaN is the error "logical: NaN can't be
// converted to logical value".
func ToLogical(v Value) (Value, error) { return Convert(v, Logical) }

// ToChar converts a numeric or logical array to char by code point.
func ToChar(v Value) (Value, error) { return Convert(v, Char) }

func asArray(fn string, v Value) (*Array, error) {
	a, ok := v.(*Array)
	if !ok {
		if fn == "" {
			return nil, wrongType(v)
		}
		e := wrongType(v)
		e.Msg = fn + ": " + e.Msg
		return nil, e
	}
	return a, nil
}

// AsFloat64s returns the elements of a numeric, logical or char array as
// float64 in column-major order (real parts of a complex array). The slice
// may alias v's storage and must not be modified.
func AsFloat64s(v Value) (_ []float64, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	return a.Float64s(), nil
}

// AsComplex128s returns the elements of an array as complex128. The slice
// may alias v's storage and must not be modified.
func AsComplex128s(v Value) (_ []complex128, err error) {
	defer RecoverAlloc(&err)
	a, err := asArray("", v)
	if err != nil {
		return nil, err
	}
	return a.Complex128s(), nil
}

// AsInts returns the elements of a real array as Go ints; every element must
// be integer-valued.
func AsInts(v Value) (_ []int, err error) {
	defer RecoverAlloc(&err)
	xs, err := AsFloat64s(v)
	if err != nil {
		return nil, err
	}
	if IsComplex(v) {
		return nil, errf("conversion of complex value to integer is not possible")
	}
	out := mk[int](len(xs))
	for i, x := range xs {
		if x != math.Trunc(x) || math.IsInf(x, 0) {
			return nil, errf("conversion of %g to int value failed", x)
		}
		out[i] = int(x)
	}
	return out, nil
}

// ScalarFloat returns the value of a 1x1 real-valued array (the real part of
// a complex scalar).
func ScalarFloat(v Value) (float64, error) {
	a, err := asArray("", v)
	if err != nil {
		return 0, err
	}
	if a.Numel() != 1 {
		return 0, errf("expected a scalar value, got a %s array", DimsString(a.dims))
	}
	return a.Float(0), nil
}

// ScalarComplex returns the value of a 1x1 array as complex128.
func ScalarComplex(v Value) (complex128, error) {
	a, err := asArray("", v)
	if err != nil {
		return 0, err
	}
	if a.Numel() != 1 {
		return 0, errf("expected a scalar value, got a %s array", DimsString(a.dims))
	}
	return a.ComplexAt(0), nil
}

// ScalarInt returns the value of a 1x1 real array as an int; it is an error
// if the value is not integer-valued.
func ScalarInt(v Value) (int, error) {
	x, err := ScalarFloat(v)
	if err != nil {
		return 0, err
	}
	if IsComplex(v) || x != math.Trunc(x) || math.IsInf(x, 0) {
		return 0, errf("conversion of %g to int value failed", x)
	}
	return int(x), nil
}

// StringValue returns the text of a char row vector (or empty char array).
// A multi-row char array or a non-char value is an error.
func StringValue(v Value) (_ string, err error) {
	defer RecoverAlloc(&err)
	a, ok := v.(*Array)
	if !ok || a.class != Char {
		return "", errf("expected a string value, got a %s", TypeName(v))
	}
	if a.Numel() == 0 {
		return "", nil
	}
	if len(a.dims) != 2 || a.dims[0] != 1 {
		return "", errf("expected a string value, got a %s char array", DimsString(a.dims))
	}
	return string(a.data.(vec[uint8])), nil
}

// CharRows returns the rows of a 2-d char array as strings.
func CharRows(v Value) (_ []string, err error) {
	defer RecoverAlloc(&err)
	a, ok := v.(*Array)
	if !ok || a.class != Char || len(a.dims) != 2 {
		return nil, errf("expected a char matrix, got a %s", TypeName(v))
	}
	m, n := a.dims[0], a.dims[1]
	d := a.data.(vec[uint8])
	out := make([]string, m)
	buf := mk[byte](n)
	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			buf[j] = d[i+j*m]
		}
		out[i] = string(buf)
	}
	return out, nil
}

// CellStrings returns the strings of a cell array whose elements are all
// char rows (a cellstr), in column-major order. A plain char row is accepted
// as a single string.
func CellStrings(v Value) (_ []string, err error) {
	defer RecoverAlloc(&err)
	switch x := v.(type) {
	case *Cell:
		out := make([]string, len(x.data))
		for i, e := range x.data {
			s, err := StringValue(e)
			if err != nil {
				return nil, errf("expected a cell array of strings")
			}
			out[i] = s
		}
		return out, nil
	case *Array:
		s, err := StringValue(v)
		if err != nil {
			return nil, err
		}
		return []string{s}, nil
	}
	return nil, errf("expected a cell array of strings")
}

// IsTrue implements the truth test of if/while conditions and of the || and
// && operands: true when v is non-empty and every element is nonzero.
// Cells, structs and function handles are errors.
// A NaN element is an error.
func IsTrue(v Value) (bool, error) {
	a, ok := v.(*Array)
	if !ok {
		return false, wrongType(v)
	}
	if a.Numel() == 0 {
		return false, nil
	}
	switch d := a.data.(type) {
	case vec[bool]:
		for _, b := range d {
			if !b {
				return false, nil
			}
		}
		return true, nil
	case vec[float64]:
		res := true
		for _, x := range d {
			if x != x {
				return false, errf("invalid conversion from NaN to logical")
			}
			if x == 0 {
				res = false
			}
		}
		return res, nil
	}
	bs, err := toBools(a)
	if err != nil {
		return false, err
	}
	for _, b := range bs {
		if !b {
			return false, nil
		}
	}
	return true, nil
}

// toBools converts an array to booleans (nonzero is true). NaN is an error.
func toBools(a *Array) ([]bool, error) {
	switch d := a.data.(type) {
	case vec[bool]:
		return d, nil
	case vec[complex128], vec[complex64]:
		zs := storeC128(a.data)
		out := mk[bool](len(zs))
		for i, z := range zs {
			if z != z {
				return nil, errf("invalid conversion from NaN to logical")
			}
			out[i] = z != 0
		}
		return out, nil
	}
	xs := storeF64(a.data)
	out := mk[bool](len(xs))
	for i, x := range xs {
		if x != x {
			return nil, errf("invalid conversion from NaN to logical")
		}
		out[i] = x != 0
	}
	return out, nil
}

// Octave's NA is a NaN with a recognisable payload: the low word 1954 in
// double precision, and the bit pattern 0x7FC207A2 in single precision.
const (
	naLow        = 1954
	naSingleBits = 0x7FC207A2
	naDoubleBits = 0x7FF00000000007A2
)
