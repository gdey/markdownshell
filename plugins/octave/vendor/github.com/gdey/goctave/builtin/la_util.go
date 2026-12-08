package builtin

import (
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// This file holds the helpers shared by the linear-algebra and polynomial
// family (files la_*.go). Every package-level identifier of the family
// starts with "la".

func init() { addFamily(registerLa) }

// registerLa registers the whole family.
func registerLa(in *interp.Interp) {
	registerLaFactor(in)
	registerLaProps(in)
	registerLaFunm(in)
	registerLaPoly(in)
	registerLaOptim(in)
	registerLaQuad(in)
	registerLaOde(in)
}

// laM is a validated 2-d floating-point matrix argument: exactly one of re
// and cx is set.
type laM struct {
	v          value.Value
	single     bool
	re         *linalg.Mat
	cx         *linalg.CMat
	rows, cols int
}

func (m *laM) isComplex() bool { return m.cx != nil }
func (m *laM) isSquare() bool  { return m.rows == m.cols }

// complexMat returns the argument as a complex matrix whatever its type.
func (m *laM) complexMat() *linalg.CMat {
	if m.cx != nil {
		return m.cx
	}
	return m.re.ToComplex()
}

// out converts a double result to the class implied by the argument
// (single in, single out).
func (m *laM) out(v value.Value) value.Value {
	if m.single {
		if s, err := value.ToSingle(v); err == nil {
			return s
		}
	}
	return v
}

// laMatArg validates argument i as a 2-d matrix of class double, single or
// logical. Integer and non-numeric classes are rejected the way Octave's
// LAPACK-backed functions reject them.
func laMatArg(c *interp.Call, i int) (*laM, error) {
	return laMatVal(c, c.Arg(i))
}

func laMatVal(c *interp.Call, v value.Value) (*laM, error) {
	if v == nil {
		return nil, c.InvalidCall()
	}
	a, ok := v.(*value.Array)
	if ok && a.Class().IsInteger() && (c.Name == "det" || c.Name == "inv" || c.Name == "inverse" || c.Name == "kron") {
		// det, inv and kron compute integer matrices in double.
		a = mathToDouble(a)
		v = a
	}
	if !ok || !(a.Class().IsFloat() || a.Class() == value.Logical) {
		return nil, c.Errorf("wrong type argument '%s'", mathTypeName(v))
	}
	d := a.Dims()
	if len(d) != 2 {
		return nil, c.Errorf("only valid for 2-D arrays")
	}
	m := &laM{v: v, single: a.Class() == value.Single, rows: d[0], cols: d[1]}
	if a.IsComplex() {
		cm, err := toCMat(v)
		if err != nil {
			return nil, c.Errorf("%s", interp.AsError(err).Message)
		}
		m.cx = cm
		return m, nil
	}
	rm, err := toMat(v)
	if err != nil {
		return nil, c.Errorf("%s", interp.AsError(err).Message)
	}
	m.re = rm
	return m, nil
}

// laRealArg is laMatArg for functions whose complex kernel does not exist.
func laRealArg(c *interp.Call, i int) (*laM, error) {
	m, err := laMatArg(c, i)
	if err != nil {
		return nil, err
	}
	if m.isComplex() {
		return nil, laNoComplex(c)
	}
	return m, nil
}

func laNoComplex(c *interp.Call) error {
	return c.Errorf("complex input is not implemented yet")
}

// laErr prefixes a linalg error with the function name.
func laErr(c *interp.Call, err error) error {
	if err == nil {
		return nil
	}
	if isLimitErr(err) {
		return err
	}
	msg := interp.AsError(err).Message
	if strings.HasPrefix(msg, c.Name+": ") {
		return interp.AsError(err)
	}
	return c.Errorf("%s", msg)
}

// laColF returns a real column vector value.
func laColF(xs []float64) value.Value { return value.New([]int{len(xs), 1}, xs) }

// laRowF returns a real row vector value.
func laRowF(xs []float64) value.Value { return value.New([]int{1, len(xs)}, xs) }

// laVecC returns a complex vector (column or row), narrowed to real when
// every imaginary part is zero.
func laVecC(zs []complex128, column bool) value.Value {
	d := []int{1, len(zs)}
	if column {
		d = []int{len(zs), 1}
	}
	return value.Narrow(value.ComplexMatrix(d, zs))
}

// laStrOpt returns the lower-cased string value of v, if it is a string.
func laStrOpt(v value.Value) (string, bool) {
	if v == nil || !value.IsString(v) {
		return "", false
	}
	s, err := value.StringValue(v)
	if err != nil {
		return "", false
	}
	return strings.ToLower(s), true
}

// laIsVector reports whether v is 2-d with one dimension equal to 1 (or
// empty).
func laIsVector(v value.Value) bool {
	d := v.Dims()
	return len(d) == 2 && (d[0] == 1 || d[1] == 1 || d[0]*d[1] == 0)
}

// laAnySingle reports whether one of the values is of class single.
func laAnySingle(vs ...value.Value) bool {
	for _, v := range vs {
		if v != nil && v.Class() == value.Single {
			return true
		}
	}
	return false
}

// laCast converts a double result to single when single is true.
func laCast(v value.Value, single bool) value.Value {
	if single {
		if s, err := value.ToSingle(v); err == nil {
			return s
		}
	}
	return v
}

// laOuts trims a result list to what the caller asked for (at least one).
func laOuts(c *interp.Call, vals ...value.Value) []value.Value {
	n := max(c.Nargout, 1)
	if n < len(vals) {
		vals = vals[:n]
	}
	return vals
}

// laCall calls the user function fn (handle or name) and returns its
// first result.
func laCall(c *interp.Call, fn value.Value, args ...value.Value) (value.Value, error) {
	out, err := c.Interp.CallFunction(c.Interp.Context(), fn, args, 1)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 || out[0] == nil {
		return nil, c.Errorf("user-supplied function returned no value")
	}
	return out[0], nil
}

// laCallFloats calls fn and returns its first result as real numbers.
func laCallFloats(c *interp.Call, fn value.Value, args ...value.Value) ([]float64, error) {
	v, err := laCall(c, fn, args...)
	if err != nil {
		return nil, err
	}
	a, ok := v.(*value.Array)
	if !ok {
		return nil, c.Errorf("user-supplied function must return a numeric value")
	}
	if a.IsComplex() {
		r, err := value.Real(a)
		if err != nil {
			return nil, err
		}
		return value.AsFloat64s(r)
	}
	return a.Float64s(), nil
}

// laCallScalar calls fn(x) and returns a real scalar result.
func laCallScalar(c *interp.Call, fn value.Value, x float64) (float64, error) {
	xs, err := laCallFloats(c, fn, value.Scalar(x))
	if err != nil {
		return 0, err
	}
	if len(xs) != 1 {
		return 0, c.Errorf("user-supplied function must return a scalar")
	}
	return xs[0], nil
}

// laIsFunc reports whether v can be called (a handle or a function name).
func laIsFunc(v value.Value) bool {
	if v == nil {
		return false
	}
	if _, ok := v.(*value.FuncHandle); ok {
		return true
	}
	return value.IsString(v)
}

// laOptField looks up an option in an options struct, ignoring case.
func laOptField(opts value.Value, name string) (value.Value, bool) {
	s, ok := opts.(*value.Struct)
	if !ok || s.Numel() != 1 {
		return nil, false
	}
	for _, f := range s.Fields() {
		if strings.EqualFold(f, name) {
			v, ok := s.Get(f)
			if !ok || v == nil || v.IsEmpty() {
				return nil, false
			}
			return v, true
		}
	}
	return nil, false
}

// laOptFloat reads a real scalar option, returning def when it is absent.
func laOptFloat(opts value.Value, name string, def float64) float64 {
	if opts == nil {
		return def
	}
	v, ok := laOptField(opts, name)
	if !ok {
		return def
	}
	a, ok := v.(*value.Array)
	if !ok || a.Numel() < 1 || a.Class() == value.Char {
		return def
	}
	return a.Float(0)
}

// laFinite reports whether every element is finite.
func laFinite(xs []float64) bool {
	for _, x := range xs {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// laSameShape returns data shaped like the template value when the element
// counts agree, otherwise as a column.
func laSameShape(data []float64, like value.Value) value.Value {
	d := like.Dims()
	n := 1
	for _, k := range d {
		n *= k
	}
	if n == len(data) {
		return value.New(append([]int(nil), d...), data)
	}
	return laColF(data)
}
