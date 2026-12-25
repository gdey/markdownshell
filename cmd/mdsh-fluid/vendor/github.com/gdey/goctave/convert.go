package goctave

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/gdey/goctave/display"
	"github.com/gdey/goctave/value"
)

// maxConvertDepth bounds the nesting depth FromGo and ToGo follow.
const maxConvertDepth = 2000

// fromGoReflect converts the Go types FromGo does not handle by a type
// switch.
func fromGoReflect(v any, depth int) (Value, error) {
	if depth > maxConvertDepth {
		return nil, errors.New("goctave: Go value is nested too deeply")
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Scalar(float64(rv.Int())), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return value.Scalar(float64(rv.Uint())), nil
	case reflect.Float32, reflect.Float64:
		return value.Scalar(rv.Float()), nil
	case reflect.String:
		return value.Str(rv.String()), nil
	case reflect.Bool:
		return value.Bool(rv.Bool()), nil
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
			return value.New([]int{1, rv.Len()}, append([]uint8(nil), rv.Bytes()...)), nil
		}
		n := rv.Len()
		ek := rv.Type().Elem().Kind()
		if isRealKind(ek) {
			fs := make([]float64, n)
			for i := range fs {
				fs[i] = reflectFloat(rv.Index(i))
			}
			return value.Row(fs...), nil
		}
		if (ek == reflect.Slice || ek == reflect.Array) && isRealKind(rv.Type().Elem().Elem().Kind()) {
			cols := 0
			if n > 0 {
				cols = rv.Index(0).Len()
			}
			data := make([]float64, n*cols)
			for i := 0; i < n; i++ {
				row := rv.Index(i)
				if row.Len() != cols {
					return nil, fmt.Errorf("goctave: matrix row %d has %d elements, row 0 has %d", i, row.Len(), cols)
				}
				for j := 0; j < cols; j++ {
					data[i+j*n] = reflectFloat(row.Index(j))
				}
			}
			return value.Matrix(n, cols, data), nil
		}
		elems := make([]Value, n)
		for i := range elems {
			ev, err := fromGoDepth(rv.Index(i).Interface(), depth+1)
			if err != nil {
				return nil, err
			}
			elems[i] = value.Share(ev)
		}
		return value.CellFrom([]int{1, n}, elems), nil
	case reflect.Map:
		kk := rv.Type().Key().Kind()
		switch {
		case kk == reflect.String:
			keys := make([]string, 0, rv.Len())
			vals := make(map[string]reflect.Value, rv.Len())
			for it := rv.MapRange(); it.Next(); {
				k := it.Key().String()
				keys = append(keys, k)
				vals[k] = it.Value()
			}
			sort.Strings(keys)
			s := value.NewStruct()
			for _, k := range keys {
				if !isIdent(k) {
					return nil, fmt.Errorf("goctave: %q is not a valid struct field name (use ContainerMap for arbitrary string keys)", k)
				}
				ev, err := fromGoDepth(vals[k].Interface(), depth+1)
				if err != nil {
					return nil, fmt.Errorf("goctave: field %s: %w", k, err)
				}
				s.Set(k, value.Share(ev))
			}
			return s, nil
		case isRealKind(kk):
			return containerMap(rv, depth)
		}
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return value.Empty(), nil
		}
		if rv.Kind() == reflect.Interface {
			return fromGoDepth(rv.Elem().Interface(), depth+1)
		}
	}
	return nil, fmt.Errorf("goctave: cannot convert Go type %T to an Octave value", v)
}

// fromGoDepth converts an element of a container: the leaf types go
// through FromGo, containers through the depth-counting reflect path.
func fromGoDepth(v any, depth int) (Value, error) {
	switch v.(type) {
	case nil, Value, float64, float32, int, bool, string, complex128, complex64,
		[]float64, []int, []bool, []complex128, [][]float64, []string:
		return FromGo(v)
	}
	return fromGoReflect(v, depth)
}

func isRealKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

func reflectFloat(rv reflect.Value) float64 {
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint())
	}
	return float64(rv.Int())
}

// containerMap builds a containers.Map from a Go map value.
func containerMap(rv reflect.Value, depth int) (Value, error) {
	numeric := rv.Type().Key().Kind() != reflect.String
	keyType := "char"
	if numeric {
		keyType = "double"
	}
	m, err := value.NewMap(keyType, "any")
	if err != nil {
		return nil, err
	}
	for it := rv.MapRange(); it.Next(); {
		ev, err := fromGoDepth(it.Value().Interface(), depth+1)
		if err != nil {
			return nil, fmt.Errorf("goctave: map key %v: %w", it.Key().Interface(), err)
		}
		var key Value
		if numeric {
			key = value.Scalar(reflectFloat(it.Key()))
		} else {
			key = value.Str(it.Key().String())
		}
		if err := m.Set(key, value.Share(ev)); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// ContainerMap converts a Go map to an Octave containers.Map object (not a
// struct, which is what FromGo makes of a map with string keys). m must be
// a map whose key type is string (KeyType "char") or an integer or float
// type (KeyType "double"); the values are converted with FromGo and the
// ValueType is "any". Keys are kept in sorted order, as in Octave.
func ContainerMap(m any) (v Value, err error) {
	defer value.RecoverAlloc(&err)
	rv := reflect.ValueOf(m)
	if !rv.IsValid() || rv.Kind() != reflect.Map {
		return nil, fmt.Errorf("goctave: ContainerMap: %T is not a map", m)
	}
	if k := rv.Type().Key().Kind(); k != reflect.String && !isRealKind(k) {
		return nil, fmt.Errorf("goctave: ContainerMap: unsupported key type %s", rv.Type().Key())
	}
	return containerMap(rv, 0)
}

// Int64Array returns a 1xN array of class int64 holding xs exactly.
func Int64Array(xs []int64) Value {
	return value.New([]int{1, len(xs)}, append([]int64(nil), xs...))
}

// Uint64Array returns a 1xN array of class uint64 holding xs exactly.
func Uint64Array(xs []uint64) Value {
	return value.New([]int{1, len(xs)}, append([]uint64(nil), xs...))
}

// ToGo converts an Octave value to the most natural Go value, recursively:
//
//	char row / empty char     -> string
//	char matrix               -> []string (one per row)
//	logical scalar            -> bool
//	real scalar               -> float64 (every numeric class except the
//	                             two below)
//	int64 / uint64 scalar     -> int64 / uint64 (exact)
//	complex scalar            -> complex128
//	real vector, []           -> []float64
//	real matrix               -> [][]float64 (one slice per row)
//	int64 / uint64 arrays     -> []int64, [][]int64 / []uint64, [][]uint64
//	complex vector / matrix   -> []complex128 / [][]complex128
//	N-d array (3+ dims)       -> flat slice in column-major order
//	cell vector               -> []any
//	cell matrix               -> [][]any (one slice per row)
//	scalar struct             -> map[string]any
//	struct array              -> []map[string]any (column-major order)
//	containers.Map            -> map[string]any (char keys) or
//	                             map[float64]any (numeric keys)
//	function handle           -> string, its text such as "@(x) x + 1"
//
// Logical arrays convert like numeric arrays (0 and 1).
//
// A value that occurs several times inside v (the same cell stored in two
// places) is converted once and the Go result is shared, so the cost is
// proportional to the size of v in memory. Nesting deeper than 2000 levels
// is cut off with nil.
//
// Changed in the hardening release: int64 and uint64 values used to be
// converted to float64, which is lossy beyond 2^53.
func ToGo(v Value) any {
	return toGo(v, map[Value]any{}, 0)
}

func toGo(v Value, memo map[Value]any, depth int) any {
	if depth > maxConvertDepth {
		return nil
	}
	switch x := v.(type) {
	case nil:
		return nil
	case *value.Array:
		return arrayToGo(x)
	case *value.Cell:
		if out, ok := memo[v]; ok {
			return out
		}
		d := x.Dims()
		n := x.Numel()
		if len(d) == 2 && d[0] != 1 && d[1] != 1 && n > 0 {
			out := make([][]any, d[0])
			for i := range out {
				row := make([]any, d[1])
				for j := range row {
					row[j] = toGo(x.At(i+j*d[0]), memo, depth+1)
				}
				out[i] = row
			}
			memo[v] = out
			return out
		}
		out := make([]any, n)
		for i := range out {
			out[i] = toGo(x.At(i), memo, depth+1)
		}
		memo[v] = out
		return out
	case *value.Struct:
		if out, ok := memo[v]; ok {
			return out
		}
		one := func(i int) map[string]any {
			m := make(map[string]any, x.NumFields())
			for _, f := range x.Fields() {
				fv, _ := x.GetAt(i, f)
				m[f] = toGo(fv, memo, depth+1)
			}
			return m
		}
		if x.Numel() == 1 {
			out := one(0)
			memo[v] = out
			return out
		}
		out := make([]map[string]any, x.Numel())
		for i := range out {
			out[i] = one(i)
		}
		memo[v] = out
		return out
	case *value.Map:
		if out, ok := memo[v]; ok {
			return out
		}
		vals := x.Values()
		if x.NumericKeys() {
			out := make(map[float64]any, x.Count())
			for i := 0; i < x.Count(); i++ {
				k, _ := value.ScalarFloat(x.Key(i))
				out[k] = toGo(vals.At(i), memo, depth+1)
			}
			memo[v] = out
			return out
		}
		out := make(map[string]any, x.Count())
		for i := 0; i < x.Count(); i++ {
			k, _ := value.StringValue(x.Key(i))
			out[k] = toGo(vals.At(i), memo, depth+1)
		}
		memo[v] = out
		return out
	case *value.FuncHandle:
		return x.String()
	}
	return nil
}

// shaped arranges column-major data as a scalar, a vector or one slice per
// row, following ToGo's rules.
func shaped[T any](d []int, xs []T) any {
	n := len(xs)
	if n == 1 {
		return xs[0]
	}
	if len(d) != 2 || d[0] == 1 || d[1] == 1 || n == 0 {
		return append([]T{}, xs...)
	}
	out := make([][]T, d[0])
	for i := range out {
		r := make([]T, d[1])
		for j := range r {
			r[j] = xs[i+j*d[0]]
		}
		out[i] = r
	}
	return out
}

func arrayToGo(a *value.Array) any {
	d := a.Dims()
	n := a.Numel()
	if a.Class() == value.Char {
		if len(d) == 2 && (d[0] == 1 || n == 0) {
			if s, err := value.StringValue(a); err == nil {
				return s
			}
		}
		if rows, err := value.CharRows(a); err == nil {
			return rows
		}
	}
	if a.IsComplex() {
		return shaped(d, a.Complex128s())
	}
	switch raw := a.Raw().(type) {
	case []int64:
		return shaped(d, raw)
	case []uint64:
		return shaped(d, raw)
	}
	xs, err := value.AsFloat64s(a)
	if err != nil {
		return nil
	}
	if n == 1 && a.Class() == value.Logical {
		return xs[0] != 0
	}
	return shaped(d, xs)
}

// maxFormatBytes caps the text Format and FormatNamed build.
const maxFormatBytes = 16 << 20

// capBuilder is a strings.Builder that refuses to grow beyond a cap.
type capBuilder struct {
	sb  strings.Builder
	max int
}

var errFormatTooLong = errors.New("goctave: formatted text too long")

func (b *capBuilder) Write(p []byte) (int, error) {
	if b.sb.Len()+len(p) > b.max {
		return 0, errFormatTooLong
	}
	return b.sb.Write(p)
}

// Format returns what Octave's disp prints for v, without the final
// newline: "5", "   1   2   3", "hello", ... The text is cut off at 16 MiB
// (a value can be small in memory and enormous when printed).
func Format(v Value) string {
	if v == nil {
		return ""
	}
	b := capBuilder{max: maxFormatBytes}
	if err := display.Disp(&b, v, display.Options{}); err != nil && !errors.Is(err, errFormatTooLong) {
		return ""
	}
	return strings.TrimRight(b.sb.String(), "\n")
}

// FormatNamed returns what Octave prints for an unsuppressed statement,
// such as "x = 5\n" or "x =\n\n   1   2\n\n". The text is cut off at
// 16 MiB.
func FormatNamed(name string, v Value) string {
	if v == nil {
		return ""
	}
	b := capBuilder{max: maxFormatBytes}
	if err := display.Display(&b, name, v, display.Options{}); err != nil && !errors.Is(err, errFormatTooLong) {
		return ""
	}
	return b.sb.String()
}

// ----- typed getters -----

func (ip *Interpreter) lookup(name string) (Value, error) {
	if !ip.ok() {
		return nil, ErrNotInitialized
	}
	v, ok := ip.in.GetVar(name)
	if !ok {
		return nil, fmt.Errorf("goctave: variable %q is not defined", name)
	}
	return v, nil
}

// GetFloat returns the workspace variable name as a float64; it must be a
// real scalar (numeric, logical or char).
func (ip *Interpreter) GetFloat(name string) (float64, error) {
	v, err := ip.lookup(name)
	if err != nil {
		return 0, err
	}
	if v.Numel() != 1 {
		return 0, fmt.Errorf("goctave: variable %q is not a scalar", name)
	}
	return ToFloat64(v)
}

// GetFloats returns the elements of the real array variable name in
// column-major order (for a vector: in order).
func (ip *Interpreter) GetFloats(name string) ([]float64, error) {
	v, err := ip.lookup(name)
	if err != nil {
		return nil, err
	}
	return ToFloat64s(v)
}

// GetString returns the workspace variable name as a string; it must be a
// char row vector (or an empty char array).
func (ip *Interpreter) GetString(name string) (string, error) {
	v, err := ip.lookup(name)
	if err != nil {
		return "", err
	}
	return ToString(v)
}

// GetBool returns the truth value of the scalar workspace variable name.
func (ip *Interpreter) GetBool(name string) (bool, error) {
	v, err := ip.lookup(name)
	if err != nil {
		return false, err
	}
	if _, isArray := v.(*value.Array); !isArray || v.Numel() != 1 {
		return false, fmt.Errorf("goctave: variable %q is not a scalar", name)
	}
	return value.IsTrue(v)
}

// GetMatrix returns the real 2-d array variable name as one slice per row.
func (ip *Interpreter) GetMatrix(name string) ([][]float64, error) {
	v, err := ip.lookup(name)
	if err != nil {
		return nil, err
	}
	_, _, m, err := ToMatrix(v)
	return m, err
}
