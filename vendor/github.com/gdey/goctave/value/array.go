package value

import (
	"github.com/gdey/goctave/internal/watomic"
	"unsafe"
)

// Elem is the set of Go element types an Array can store. Note that uint8
// storage serves both the uint8 and the char class.
type Elem interface {
	float64 | float32 | int8 | int16 | int32 | int64 |
		uint8 | uint16 | uint32 | uint64 | bool | complex128 | complex64
}

// Array is a dense, column-major N-d array of one of the numeric classes,
// logical or char.
type Array struct {
	class  Class
	dims   []int
	data   store
	dq     bool
	shared watomic.Bool
	// rng is non-nil while the array is an unmodified range (see IsRange).
	rng *rangeInfo
	// diag marks an unmodified diagonal matrix (see IsDiagMatrix).
	diag bool
	// perm marks an unmodified permutation matrix (see IsPermMatrix).
	perm bool
}

// IsPermMatrix reports whether the array is a permutation matrix: an
// identity matrix whose rows or columns were reordered by indexing
// (eye(3)(:, [2 1 3])) and that has not been modified since. Like
// IsDiagMatrix it is a display hint.
func (a *Array) IsPermMatrix() bool { return a != nil && a.perm }

// IsDiagMatrix reports whether the array was created as a diagonal matrix
// (eye(n)) and has not been modified since. Like IsRange it is a display
// hint: Octave prints such a value under a "Diagonal Matrix" heading.
// Every operation that builds a new array and every in-place modification
// yields an ordinary array.
func (a *Array) IsDiagMatrix() bool { return a != nil && a.diag }

// MarkDiagMatrix marks a freshly built, exclusively owned 2-D array as a
// diagonal matrix (see IsDiagMatrix) and returns it. The caller vouches
// that all off-diagonal elements are zero. Scalars and N-d arrays are not
// marked.
func MarkDiagMatrix(a *Array) *Array {
	if len(a.dims) == 2 && a.data.length() > 1 {
		a.diag = true
	}
	return a
}

// rangeInfo records the operands a range value was built from.
type rangeInfo struct{ base, inc, limit float64 }

// IsRange reports whether the array is a range (base:increment:limit) that
// has not been modified since it was created. The mark is a display hint:
// Octave formats a range differently from an ordinary matrix. Only the
// value produced by [Range] (and plain copies of it, which share the same
// *Array) carries the mark; every operation that builds a new array, and
// every in-place modification, yields an ordinary array.
func (a *Array) IsRange() bool { return a != nil && a.rng != nil }

// RangeParams returns the base, increment and limit of an unmodified range;
// ok is false for an ordinary array. limit is the limit as written, which
// may lie beyond the final element (a fractional limit of an all-integer
// range is cut to its integer part: 1:2.9 reports 2).
func (a *Array) RangeParams() (base, inc, limit float64, ok bool) {
	if a == nil || a.rng == nil {
		return 0, 0, 0, false
	}
	return a.rng.base, a.rng.inc, a.rng.limit, true
}

// DropRange returns a as an ordinary array without the range or
// diagonal-matrix mark: a itself when it carries neither, otherwise a shallow copy sharing a's storage.
func (a *Array) DropRange() *Array {
	if a.rng == nil && !a.diag && !a.perm {
		return a
	}
	a.markShared()
	out := newArray(a.class, a.dims, a.data)
	out.dq = a.dq
	out.markShared()
	return out
}

// newArray is the one place Arrays are made; it charges the fixed cost of
// the value (header, dimension vector) to the memory budget. The element
// storage is charged where it is allocated (mk).
func newArray(c Class, dims []int, data store) *Array {
	if budgetActive.Load() != 0 {
		chargeBytes(allocOverhead)
	}
	return &Array{class: c, dims: dims, data: data}
}

// Class returns the Octave class of the array.
func (a *Array) Class() Class { return a.class }

// Dims returns the dimension vector; it must not be modified.
func (a *Array) Dims() []int { return a.dims }

// Numel returns the number of elements.
func (a *Array) Numel() int { return a.data.length() }

// IsEmpty reports whether the array has no elements.
func (a *Array) IsEmpty() bool { return a.data.length() == 0 }

func (a *Array) markShared()    { a.shared.Store(true) }
func (a *Array) isShared() bool { return a.shared.Load() }

// IsComplex reports whether the array has complex storage.
func (a *Array) IsComplex() bool {
	switch a.data.(type) {
	case vec[complex128], vec[complex64]:
		return true
	}
	return false
}

// IsDQ reports whether a char array originated from a double-quoted string
// literal. The flag affects display only.
func (a *Array) IsDQ() bool { return a.dq }

// Raw returns the underlying typed slice ([]float64, []int32, []bool,
// []uint8 for char, []complex128, ...). It must not be modified.
func (a *Array) Raw() any {
	switch d := a.data.(type) {
	case vec[float64]:
		return []float64(d)
	case vec[float32]:
		return []float32(d)
	case vec[int8]:
		return []int8(d)
	case vec[int16]:
		return []int16(d)
	case vec[int32]:
		return []int32(d)
	case vec[int64]:
		return []int64(d)
	case vec[uint8]:
		return []uint8(d)
	case vec[uint16]:
		return []uint16(d)
	case vec[uint32]:
		return []uint32(d)
	case vec[uint64]:
		return []uint64(d)
	case vec[bool]:
		return []bool(d)
	case vec[complex128]:
		return []complex128(d)
	case vec[complex64]:
		return []complex64(d)
	}
	return nil
}

// Data returns the array's storage as []T when its element type is T. The
// slice must not be modified. Data[uint8] succeeds for both uint8 and char
// arrays.
func Data[T Elem](a *Array) ([]T, bool) {
	v, ok := a.data.(vec[T])
	return []T(v), ok
}

// Float64s returns the elements as float64 (the real parts of a complex
// array). For a real double array this is the underlying storage, which must
// not be modified; for every other class it is a converted copy.
func (a *Array) Float64s() []float64 { return storeF64(a.data) }

// Complex128s returns the elements as complex128. For a complex double array
// this is the underlying storage, which must not be modified.
func (a *Array) Complex128s() []complex128 { return storeC128(a.data) }

// Float returns element i (0-based, column-major) as a float64 (real part).
func (a *Array) Float(i int) float64 {
	if d, ok := a.data.(vec[float64]); ok {
		return d[i]
	}
	return storeF64(a.data.gather([]int{i}))[0]
}

// ComplexAt returns element i (0-based, column-major) as a complex128.
func (a *Array) ComplexAt(i int) complex128 {
	return storeC128(a.data.gather([]int{i}))[0]
}

func (a *Array) cloneArr() *Array {
	out := newArray(a.class, append([]int(nil), a.dims...), a.data.clone())
	out.dq = a.dq
	return out
}

// classOfElem returns the class implied by a Go element type.
func classOfElem[T Elem]() Class {
	var z T
	switch any(z).(type) {
	case float64, complex128:
		return Double
	case float32, complex64:
		return Single
	case int8:
		return Int8
	case int16:
		return Int16
	case int32:
		return Int32
	case int64:
		return Int64
	case uint8:
		return UInt8
	case uint16:
		return UInt16
	case uint32:
		return UInt32
	case uint64:
		return UInt64
	}
	return Logical
}

// fit returns data adjusted to exactly n elements (truncated or zero padded).
func fit[T any](data []T, n int) []T {
	if len(data) == n {
		return data
	}
	out := mk[T](n)
	copy(out, data)
	return out
}

// New builds an array from column-major data, taking ownership of the slice.
// The class follows the element type (float64 -> double, complex64 -> complex
// single, bool -> logical, uint8 -> uint8; use NewChar for char). If data
// does not have prod(dims) elements it is truncated or zero padded.
func New[T Elem](dims []int, data []T) *Array {
	d := normDims(dims)
	return newArray(classOfElem[T](), d, vec[T](fit(data, numelOf(d))))
}

// NewChar builds a char array from column-major bytes, taking ownership.
func NewChar(dims []int, data []byte) *Array {
	d := normDims(dims)
	return newArray(Char, d, vec[uint8](fit(data, numelOf(d))))
}

// Scalar returns a 1x1 double.
func Scalar(x float64) *Array {
	if budgetActive.Load() != 0 {
		chargeBytes(allocOverhead)
	}
	// One allocation holds the array, its dimensions, its element and the
	// slice header its data interface points to: scalars are created for
	// nearly every operation of a scalar loop.
	b := &scalarF64{dims: [2]int{1, 1}, val: [1]float64{x}}
	b.hdr = b.val[:]
	b.a.class, b.a.dims = Double, b.dims[:]
	setStoreInPlace(&b.a.data, tabVecF64, unsafe.Pointer(&b.hdr))
	return &b.a
}

// scalarF64 is the single allocation behind Scalar. The dims and data
// slices of the array point into the same object, and so does its data
// interface (see setStoreInPlace). Nothing modifies a dims slice or a
// store's slice header in place, and growing the data reallocates it, so
// sharing one object is safe.
type scalarF64 struct {
	a    Array
	dims [2]int
	val  [1]float64
	hdr  vec[float64]
}

// scalarBool is the single allocation behind Bool (see scalarF64).
type scalarBool struct {
	a    Array
	dims [2]int
	val  [1]bool
	hdr  vec[bool]
}

// Bool returns a 1x1 logical.
func Bool(b bool) *Array {
	if budgetActive.Load() != 0 {
		chargeBytes(allocOverhead)
	}
	x := &scalarBool{dims: [2]int{1, 1}, val: [1]bool{b}}
	x.hdr = x.val[:]
	x.a.class, x.a.dims = Logical, x.dims[:]
	setStoreInPlace(&x.a.data, tabVecBool, unsafe.Pointer(&x.hdr))
	return &x.a
}

// Complex returns a 1x1 complex double. The value is not narrowed, so
// Complex(1, 0) stays complex (like Octave's complex(1, 0)); use Narrow to
// drop a zero imaginary part.
func Complex(re, im float64) *Array {
	return newArray(Double, []int{1, 1}, vec[complex128]{complex(re, im)})
}

// ScalarOf returns a 1x1 array of class c holding x converted with Octave's
// rules (round half away from zero and saturate for integer classes). c must
// be a numeric class, Logical or Char; otherwise a double is returned.
func ScalarOf(c Class, x float64) *Array {
	if !c.isArrayClass() {
		c = Double
	}
	return newArray(c, []int{1, 1}, fromF64(c, []float64{x}))
}

// Str returns a 1xN char row holding the bytes of s (0x0 for ""), flagged as
// single-quoted.
func Str(s string) *Array {
	if s == "" {
		return newArray(Char, []int{0, 0}, vec[uint8]{})
	}
	return newArray(Char, []int{1, len(s)}, vec[uint8]([]byte(s)))
}

// StrDQ is Str with the double-quoted display flag set.
func StrDQ(s string) *Array {
	a := Str(s)
	a.dq = true
	return a
}

// CharMatrix returns a char matrix with one row per string, short rows
// padded with blanks (like Octave's char(...)).
func CharMatrix(rows []string) *Array {
	w := 0
	for _, r := range rows {
		w = max(w, len(r))
	}
	m := len(rows)
	data := mk[byte](satMul(m, w))
	for i := range data {
		data[i] = ' '
	}
	for i, r := range rows {
		for j := 0; j < len(r); j++ {
			data[i+j*m] = r[j]
		}
	}
	return newArray(Char, []int{m, w}, vec[uint8](data))
}

// Matrix returns a rows x cols double matrix from column-major data (copied;
// truncated or zero padded if the length does not match).
func Matrix(rows, cols int, colMajor []float64) *Array {
	d := normDims([]int{rows, cols})
	data := mk[float64](numelOf(d))
	copy(data, colMajor)
	return newArray(Double, d, vec[float64](data))
}

// FromRows returns a double matrix from row slices; ragged rows are zero
// padded to the longest.
func FromRows(rows [][]float64) *Array {
	m, n := len(rows), 0
	for _, r := range rows {
		n = max(n, len(r))
	}
	if n == 0 {
		m = 0
	}
	data := mk[float64](satMul(m, n))
	for i, r := range rows {
		for j, x := range r {
			data[i+j*m] = x
		}
	}
	return newArray(Double, []int{m, n}, vec[float64](data))
}

// Row returns a 1xN double row vector (copying xs).
func Row(xs ...float64) *Array {
	return newArray(Double, []int{1, len(xs)}, vec[float64](cpSlice(xs)))
}

// Col returns an Nx1 double column vector (copying xs).
func Col(xs ...float64) *Array {
	return newArray(Double, []int{len(xs), 1}, vec[float64](cpSlice(xs)))
}

// Empty returns the 0x0 double matrix [].
func Empty() *Array { return newArray(Double, []int{0, 0}, vec[float64]{}) }

// ctorDims interprets constructor dimension arguments like Octave's zeros():
// none -> 1x1, one n -> n x n, otherwise as given.
func ctorDims(dims []int) []int {
	switch len(dims) {
	case 0:
		return []int{1, 1}
	case 1:
		return normDims([]int{dims[0], dims[0]})
	}
	return normDims(dims)
}

// newStore returns zeroed storage of n elements for class c (real).
func newStore(c Class, n int) store {
	switch c {
	case Single:
		return mkVec[float32](n)
	case Int8:
		return mkVec[int8](n)
	case Int16:
		return mkVec[int16](n)
	case Int32:
		return mkVec[int32](n)
	case Int64:
		return mkVec[int64](n)
	case UInt8, Char:
		return mkVec[uint8](n)
	case UInt16:
		return mkVec[uint16](n)
	case UInt32:
		return mkVec[uint32](n)
	case UInt64:
		return mkVec[uint64](n)
	case Logical:
		return mkVec[bool](n)
	}
	return mkVec[float64](n)
}

// Zeros returns an array of class c filled with zero (false, "\0"). Dims
// follow Octave's zeros(): Zeros(c) is 1x1, Zeros(c, n) is n x n. A
// non-array class yields double.
func Zeros(c Class, dims ...int) *Array {
	if !c.isArrayClass() {
		c = Double
	}
	d := ctorDims(dims)
	return newArray(c, d, newStore(c, numelOf(d)))
}

// Ones returns an array of class c filled with one (true for logical). Dims
// are interpreted as for Zeros.
func Ones(c Class, dims ...int) *Array {
	return Filled(c, 1, dims...)
}

// Filled returns an array of class c with every element set to x (converted
// to c with Octave's rules). Dims are interpreted as for Zeros.
func Filled(c Class, x float64, dims ...int) *Array {
	a := Zeros(c, dims...)
	a.data.fillAll(fromF64(a.class, []float64{x}))
	return a
}

// ComplexMatrix returns a complex double array from column-major data,
// taking ownership. The result is not narrowed.
func ComplexMatrix(dims []int, data []complex128) *Array { return New(dims, data) }

// Narrow returns v with complex storage replaced by real storage when every
// imaginary part is zero; any other value is returned unchanged.
func Narrow(v Value) Value {
	a, ok := v.(*Array)
	if !ok {
		return v
	}
	if n := narrowArr(a); n != nil {
		return n
	}
	return v
}

// narrowArr returns a real copy of a complex array whose imaginary parts are
// all zero, or nil.
func narrowArr(a *Array) *Array {
	switch d := a.data.(type) {
	case vec[complex128]:
		for _, z := range d {
			if imag(z) != 0 {
				return nil
			}
		}
		out := mkVec[float64](len(d))
		for i, z := range d {
			out[i] = real(z)
		}
		return newArray(a.class, append([]int(nil), a.dims...), out)
	case vec[complex64]:
		for _, z := range d {
			if imag(z) != 0 {
				return nil
			}
		}
		out := mkVec[float32](len(d))
		for i, z := range d {
			out[i] = real(z)
		}
		return newArray(a.class, append([]int(nil), a.dims...), out)
	}
	return nil
}
