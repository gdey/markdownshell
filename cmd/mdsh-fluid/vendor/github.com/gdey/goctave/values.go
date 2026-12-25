package goctave

import (
	"fmt"
	"sort"

	"github.com/gdey/goctave/value"
)

// Value is a run-time Octave value: a numeric, logical or char array, a
// cell array, a struct array or a function handle. It is an alias of
// value.Value; hosts that need full access (classes, N-d dimensions,
// integer storage) can import package value, everything else is covered by
// FromGo, ToGo and the To* helpers. Values are immutable.
//
// Advanced: only the methods Class, Dims, Numel and IsEmpty of the alias
// are covered by the compatibility promise of the root package; the
// concrete types of package value are not.
type Value = value.Value

// FromGo converts a Go value to an Octave value:
//
//	nil                       -> [] (0x0 double)
//	Value                     -> itself
//	float64, float32, int...  -> double scalar
//	bool                      -> logical scalar
//	string                    -> char row vector
//	complex128, complex64     -> complex scalar
//	[]float64, []int          -> 1xN double row vector
//	[]bool                    -> 1xN logical row vector
//	[]complex128              -> 1xN complex row vector
//	[][]float64               -> matrix, one inner slice per row (all rows
//	                             must have the same length)
//	[]string                  -> 1xN cell array of strings
//	[]any                     -> 1xN cell array (elements converted)
//	map[string]any            -> scalar struct (fields in sorted key order)
//	[]byte                    -> 1xN uint8 row vector
//	[]T, T any integer or     -> 1xN double row vector ([]int32, []int64,
//	  float type                 []float32, []uint16, ...)
//	[][]T, T as above         -> double matrix, one inner slice per row
//	map[string]T              -> scalar struct, values converted
//	map[float64]T, map[int]T  -> containers.Map with numeric keys (use
//	                             ContainerMap for a containers.Map with
//	                             string keys)
//	[]T of any other          -> 1xN cell array (elements converted)
//	  convertible type
//
// Integers become doubles, as numbers in Octave are doubles by default;
// int64 and uint64 values beyond 2^53 lose precision that way. Use
// Int64Array or Uint64Array for an exact int64 / uint64 array.
//
// Any other type is an error.
func FromGo(v any) (val Value, err error) {
	// Constructors of package value reject impossible sizes by panicking
	// with a typed value; turn that into an error.
	defer value.RecoverAlloc(&err)
	switch x := v.(type) {
	case nil:
		return value.Empty(), nil
	case Value:
		return x, nil
	case float64:
		return value.Scalar(x), nil
	case float32:
		return value.Scalar(float64(x)), nil
	case int:
		return value.Scalar(float64(x)), nil
	case bool:
		return value.Bool(x), nil
	case string:
		return value.Str(x), nil
	case complex128:
		return value.Complex(real(x), imag(x)), nil
	case complex64:
		return value.Complex(float64(real(x)), float64(imag(x))), nil
	case []float64:
		return value.Row(x...), nil
	case []int:
		fs := make([]float64, len(x))
		for i, n := range x {
			fs[i] = float64(n)
		}
		return value.Row(fs...), nil
	case []bool:
		return value.New([]int{1, len(x)}, append([]bool(nil), x...)), nil
	case []complex128:
		return value.ComplexMatrix([]int{1, len(x)}, append([]complex128(nil), x...)), nil
	case [][]float64:
		for i, r := range x {
			if len(r) != len(x[0]) {
				return nil, fmt.Errorf("goctave: matrix row %d has %d elements, row 0 has %d", i, len(r), len(x[0]))
			}
		}
		if len(x) > 0 && len(x[0]) == 0 {
			return value.Zeros(value.Double, len(x), 0), nil
		}
		return value.FromRows(x), nil
	case []string:
		return value.CellOfStrings(x), nil
	case []any:
		elems := make([]Value, len(x))
		for i, e := range x {
			ev, err := fromGoDepth(e, 1)
			if err != nil {
				return nil, err
			}
			elems[i] = value.Share(ev)
		}
		return value.CellFrom([]int{1, len(x)}, elems), nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s := value.NewStruct()
		for _, k := range keys {
			if !isIdent(k) {
				return nil, fmt.Errorf("goctave: %q is not a valid struct field name", k)
			}
			ev, err := fromGoDepth(x[k], 1)
			if err != nil {
				return nil, fmt.Errorf("goctave: field %s: %w", k, err)
			}
			s.Set(k, value.Share(ev))
		}
		return s, nil
	}
	return fromGoReflect(v, 0)
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !(ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (i > 0 && ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

// Matrix returns a rows x cols double matrix from elements in column-major
// order (Octave's storage order). The slice is copied.
//
// Matrix is the "must" form of NewMatrix: it panics when rows or cols is
// negative or len(colMajor) != rows*cols (it used to pad or truncate
// silently). Use NewMatrix when the sizes come from data.
func Matrix(rows, cols int, colMajor []float64) Value {
	v, err := NewMatrix(rows, cols, colMajor)
	if err != nil {
		panic(err)
	}
	return v
}

// NewMatrix returns a rows x cols double matrix from elements in
// column-major order (Octave's storage order): element (i, j), 0-based, is
// colMajor[i+j*rows]. It is an error when rows or cols is negative or
// len(colMajor) != rows*cols. The slice is copied.
func NewMatrix(rows, cols int, colMajor []float64) (m Value, err error) {
	defer value.RecoverAlloc(&err)
	if rows < 0 || cols < 0 {
		return nil, fmt.Errorf("goctave: NewMatrix: negative size %dx%d", rows, cols)
	}
	if cols != 0 && rows > len(colMajor)/cols || rows*cols != len(colMajor) {
		return nil, fmt.Errorf("goctave: NewMatrix: %dx%d matrix needs %d elements, got %d", rows, cols, rows*cols, len(colMajor))
	}
	return value.Matrix(rows, cols, append([]float64(nil), colMajor...)), nil
}

// ToFloat64 returns the value of a real scalar (numeric, logical or char).
func ToFloat64(v Value) (float64, error) {
	if v == nil {
		return 0, fmt.Errorf("goctave: nil value")
	}
	if _, ok := v.(*value.Array); !ok {
		return 0, fmt.Errorf("goctave: value is a %s, not a number", v.Class())
	}
	if value.IsComplex(v) {
		return 0, fmt.Errorf("goctave: value is complex")
	}
	return value.ScalarFloat(v)
}

// ToFloat64s returns the elements of a real numeric, logical or char array
// in column-major order (for a vector: in order). The slice is a copy.
func ToFloat64s(v Value) ([]float64, error) {
	if v == nil {
		return nil, fmt.Errorf("goctave: nil value")
	}
	if _, ok := v.(*value.Array); !ok {
		return nil, fmt.Errorf("goctave: value is a %s, not a numeric array", v.Class())
	}
	if value.IsComplex(v) {
		return nil, fmt.Errorf("goctave: value is complex")
	}
	xs, err := value.AsFloat64s(v)
	if err != nil {
		return nil, err
	}
	return append([]float64(nil), xs...), nil
}

// ToMatrix returns a real 2-d array as one slice per row.
func ToMatrix(v Value) (rows, cols int, rowMajor [][]float64, err error) {
	if v == nil {
		return 0, 0, nil, fmt.Errorf("goctave: nil value")
	}
	d := v.Dims()
	if len(d) != 2 {
		return 0, 0, nil, fmt.Errorf("goctave: value has %d dimensions, want 2", len(d))
	}
	xs, err := ToFloat64s(v)
	if err != nil {
		return 0, 0, nil, err
	}
	rows, cols = d[0], d[1]
	rowMajor = make([][]float64, rows)
	for i := range rowMajor {
		r := make([]float64, cols)
		for j := range r {
			r[j] = xs[i+j*rows]
		}
		rowMajor[i] = r
	}
	return rows, cols, rowMajor, nil
}

// ToString returns the text of a char row vector (or of an empty char
// array).
func ToString(v Value) (string, error) {
	if v == nil {
		return "", fmt.Errorf("goctave: nil value")
	}
	if v.Class() != value.Char {
		return "", fmt.Errorf("goctave: value is a %s, not a string", v.Class())
	}
	return value.StringValue(v)
}

// ToStrings returns the strings of a cell array of strings (in
// column-major order), the rows of a char matrix, or a single string.
func ToStrings(v Value) ([]string, error) {
	if v == nil {
		return nil, fmt.Errorf("goctave: nil value")
	}
	if v.Class() == value.Char {
		return value.CharRows(v)
	}
	return value.CellStrings(v)
}

// ClassOf returns the Octave class name of v ("double", "char", "cell",
// "struct", "function_handle", "logical", "int32", ...).
func ClassOf(v Value) string {
	if v == nil {
		return ""
	}
	return v.Class().String()
}
