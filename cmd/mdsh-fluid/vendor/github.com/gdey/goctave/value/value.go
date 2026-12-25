package value

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Class identifies the Octave class of a value.
type Class int

// The Octave classes. Complex arrays are Double or Single with a complex
// payload (see Array.IsComplex). RangeClass and ObjectClass are reserved for
// lazy ranges and classdef objects; no value has these classes yet.
const (
	Double Class = iota
	Single
	Int8
	Int16
	Int32
	Int64
	UInt8
	UInt16
	UInt32
	UInt64
	Logical
	Char
	CellClass
	StructClass
	FuncHandleClass
	RangeClass
	ObjectClass
	// MapClass is the class of *Map, Octave's containers.Map.
	MapClass
)

var classNames = [...]string{
	Double: "double", Single: "single",
	Int8: "int8", Int16: "int16", Int32: "int32", Int64: "int64",
	UInt8: "uint8", UInt16: "uint16", UInt32: "uint32", UInt64: "uint64",
	Logical: "logical", Char: "char", CellClass: "cell", StructClass: "struct",
	FuncHandleClass: "function_handle", RangeClass: "double", ObjectClass: "object",
	MapClass: "containers.Map",
}

// String returns the Octave class name ("double", "function_handle", ...).
func (c Class) String() string {
	if c < 0 || int(c) >= len(classNames) {
		return "class(" + strconv.Itoa(int(c)) + ")"
	}
	return classNames[c]
}

// IsInteger reports whether c is one of the eight integer classes.
func (c Class) IsInteger() bool { return c >= Int8 && c <= UInt64 }

// IsFloat reports whether c is double or single.
func (c Class) IsFloat() bool { return c == Double || c == Single }

// IsNumeric reports whether c is a floating-point or integer class
// (Octave's isnumeric: logical and char are not numeric).
func (c Class) IsNumeric() bool { return c >= Double && c <= UInt64 }

// isArrayClass reports whether values of the class are stored in an *Array.
func (c Class) isArrayClass() bool { return c >= Double && c <= Char }

// ClassByName returns the class with the given Octave name.
func ClassByName(name string) (Class, bool) {
	for c := Double; c <= FuncHandleClass; c++ {
		if classNames[c] == name {
			return c, true
		}
	}
	return 0, false
}

// Value is a run-time Octave value. The concrete types are *Array (all
// numeric classes, logical and char), *Cell, *Struct, *FuncHandle and *Map. The
// interface is sealed: only this package implements it.
type Value interface {
	// Class returns the Octave class.
	Class() Class
	// Dims returns the dimension vector (length >= 2). It must not be
	// modified.
	Dims() []int
	// Numel returns the number of elements.
	Numel() int
	// IsEmpty reports whether Numel() == 0.
	IsEmpty() bool

	markShared()
	isShared() bool
}

// Error is an Octave-level error. Msg follows Octave's wording; ID is the
// Octave error identifier ("Octave:index-out-of-bounds", ...) or "".
type Error struct {
	ID  string
	Msg string
	// IdxVal is set on an invalid-subscript error: the offending value as
	// Octave prints it ("0", "1.5", "<cell>"). IdxErrAt uses it to put the
	// value at its subscript position.
	IdxVal string
}

// Error implements the error interface.
func (e *Error) Error() string { return e.Msg }

// Octave error identifiers used by this package.
const (
	IDNonconformant = "Octave:nonconformant-args"
	IDOutOfBounds   = "Octave:index-out-of-bounds"
	IDBadIndex      = "Octave:invalid-index"
	IDUndefined     = "Octave:undefined-function"
)

func errf(format string, args ...any) *Error {
	return &Error{Msg: fmt.Sprintf(format, args...)}
}

func errID(id, format string, args ...any) *Error {
	return &Error{ID: id, Msg: fmt.Sprintf(format, args...)}
}

// WithVarName rewrites an index error produced by this package so that it
// names the indexed variable the way Octave does: "index (5,_): out of
// bound ..." becomes "x(5,_): out of bound ...". Other errors are returned
// unchanged.
func WithVarName(err error, name string) error {
	e, ok := err.(*Error)
	if !ok || !strings.HasPrefix(e.Msg, "index (") {
		return err
	}
	return &Error{ID: e.ID, Msg: name + e.Msg[len("index "):], IdxVal: e.IdxVal}
}

// IdxErrAt rewrites an invalid-subscript error from IdxOf so that it shows
// the position of the subscript: which (0-based) of k subscripts, e.g.
// "index (_,1.5): subscripts must be ...". Other errors are returned
// unchanged.
func IdxErrAt(err error, which, k int) error {
	e, ok := err.(*Error)
	if !ok || e.IdxVal == "" || k <= 1 {
		return err
	}
	i := strings.Index(e.Msg, "): ")
	if i < 0 {
		return err
	}
	return &Error{ID: e.ID, Msg: "index " + subPosText(e.IdxVal, which, k) + e.Msg[i+1:], IdxVal: e.IdxVal}
}

// ---- dimension helpers ----

// numelOf returns the number of elements of an array with the given
// dimensions. A product that overflows saturates at math.MaxInt (which no
// allocation accepts); a zero dimension makes the count 0 whatever the
// other dimensions are.
func numelOf(dims []int) int {
	n := 1
	for _, d := range dims {
		if d <= 0 {
			return 0
		}
	}
	for _, d := range dims {
		if n > math.MaxInt/d {
			return math.MaxInt
		}
		n *= d
	}
	return n
}

// normDims returns a fresh, normalised copy of dims: negatives become 0, at
// least two entries, no trailing singletons beyond the second.
func normDims(dims []int) []int {
	n := len(dims)
	for n > 2 && dims[n-1] == 1 {
		n--
	}
	out := make([]int, max(n, 2))
	for i := range out {
		out[i] = 1
	}
	for i := 0; i < n; i++ {
		out[i] = max(dims[i], 0)
	}
	if len(dims) == 1 {
		out[1] = 1
	}
	return out
}

// padDims returns dims extended with ones to length k (dims itself when it is
// already long enough).
func padDims(dims []int, k int) []int {
	if len(dims) >= k {
		return dims
	}
	out := make([]int, k)
	copy(out, dims)
	for i := len(dims); i < k; i++ {
		out[i] = 1
	}
	return out
}

func dimsEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DimsString formats a dimension vector the way Octave does: "2x3x4".
func DimsString(dims []int) string {
	var sb strings.Builder
	for i, d := range dims {
		if i > 0 {
			sb.WriteByte('x')
		}
		sb.WriteString(strconv.Itoa(d))
	}
	return sb.String()
}

// Share marks v as referenced from more than one place and returns it. See
// the package documentation for the ownership protocol. Share(nil) is nil.
func Share(v Value) Value {
	if v != nil && !v.isShared() {
		v.markShared()
	}
	return v
}

// IsShared reports whether v carries the shared mark.
func IsShared(v Value) bool { return v != nil && v.isShared() }

func shareAll(vs []Value) {
	for _, v := range vs {
		if v != nil && !v.isShared() {
			v.markShared()
		}
	}
}

// Own returns a value with the same contents as v that the caller owns
// exclusively: v itself when it is not marked shared, otherwise a copy
// (whose children, for cells and structs, are marked shared).
func Own(v Value) Value {
	if v == nil || !v.isShared() {
		return v
	}
	return Clone(v)
}

// Clone returns an unshared copy of v. Array storage is copied; for cells
// and structs the element slots are copied and the elements themselves are
// marked shared (copy-on-write). Function handles are immutable and returned
// as is. A *Map is a reference object: Clone returns the same map.
func Clone(v Value) Value {
	switch x := v.(type) {
	case *Array:
		return x.cloneArr()
	case *Cell:
		return x.cloneCell()
	case *Struct:
		return x.cloneStruct()
	}
	return v
}

// ---- generic predicates ----

// NDims returns the number of dimensions (at least 2).
func NDims(v Value) int { return len(v.Dims()) }

// Rows returns the size of the first dimension.
func Rows(v Value) int { return v.Dims()[0] }

// Cols returns the size of the second dimension.
func Cols(v Value) int { return v.Dims()[1] }

// IsScalar reports whether v is 1x1.
func IsScalar(v Value) bool {
	d := v.Dims()
	return len(d) == 2 && d[0] == 1 && d[1] == 1
}

// IsVector reports whether v is 2-d with one dimension equal to 1 and at
// least one element (Octave's isvector: 1xN or Nx1 with N >= 1).
func IsVector(v Value) bool {
	d := v.Dims()
	return len(d) == 2 && (d[0] == 1 || d[1] == 1) && d[0]*d[1] >= 1
}

// IsRow reports whether v is 1xN.
func IsRow(v Value) bool { d := v.Dims(); return len(d) == 2 && d[0] == 1 }

// IsColumn reports whether v is Nx1.
func IsColumn(v Value) bool { d := v.Dims(); return len(d) == 2 && d[1] == 1 }

// IsMatrix reports whether v is 2-d (Octave's ismatrix).
func IsMatrix(v Value) bool { return len(v.Dims()) == 2 }

// IsSquare reports whether v is 2-d with equal dimensions.
func IsSquare(v Value) bool { d := v.Dims(); return len(d) == 2 && d[0] == d[1] }

// IsNumeric reports whether v is of a floating-point or integer class.
func IsNumeric(v Value) bool { return v.Class().IsNumeric() }

// IsComplex reports whether v is a complex array.
func IsComplex(v Value) bool {
	a, ok := v.(*Array)
	return ok && a.IsComplex()
}

// IsReal reports whether v is a non-complex numeric, logical or char array
// (Octave's isreal).
func IsReal(v Value) bool {
	a, ok := v.(*Array)
	return ok && !a.IsComplex()
}

// IsString reports whether v is a char array (Octave's ischar).
func IsString(v Value) bool { return v.Class() == Char }

// TypeName returns Octave's internal type name used in operator error
// messages: "double", "matrix", "complex scalar", "int32 matrix", "bool",
// "string", "cell", "scalar struct", "function handle", ...
func TypeName(v Value) string {
	switch x := v.(type) {
	case *Array:
		sc := IsScalar(x)
		switch {
		case x.class == Char:
			return "string"
		case x.class == Logical:
			if sc {
				return "bool"
			}
			return "bool matrix"
		case x.class.IsInteger():
			if sc {
				return x.class.String() + " scalar"
			}
			return x.class.String() + " matrix"
		}
		name := ""
		if x.class == Single {
			name = "float "
		}
		if x.IsComplex() {
			name += "complex "
		}
		if sc {
			return name + "scalar"
		}
		return name + "matrix"
	case *Cell:
		return "cell"
	case *Struct:
		if IsScalar(x) {
			return "scalar struct"
		}
		return "struct"
	case *FuncHandle:
		return "function handle"
	case *Map:
		return "object"
	}
	return "<undefined>"
}

// DimsEqual reports whether two dimension vectors are equal, ignoring
// trailing singleton dimensions.
func DimsEqual(a, b []int) bool { return dimsEqual(normDims(a), normDims(b)) }

// LinearPositions returns the 1-based linear positions the subscripts idx
// select in a value with the given dimensions, in column-major order of
// the selection.
func LinearPositions(dims []int, idx []Idx) (_ []int, err error) {
	defer RecoverAlloc(&err)
	pos, _, err := resolveIndex(dims, idx)
	if err != nil {
		return nil, err
	}
	out := mk[int](len(pos))
	for i, p := range pos {
		out[i] = p + 1
	}
	return out, nil
}
