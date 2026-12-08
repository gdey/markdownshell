package builtin

import (
	"math"
	"math/cmplx"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathElem) }

// mathMapper describes an element-wise function of one argument. fr
// computes the result for a real element and reports ok == false when the
// result is not real (the whole array is then computed with fc). A nil fc
// means the function is defined for real input only.
type mathMapper struct {
	fr func(x float64) (float64, bool)
	fc func(z complex128) complex128
}

// mathR adapts a function that is real on the whole real line.
func mathR(f func(float64) float64) func(float64) (float64, bool) {
	return func(x float64) (float64, bool) { return f(x), true }
}

// mathMappers lists the floating-point mapper functions.
var mathMappers = map[string]mathMapper{
	"sqrt": {func(x float64) (float64, bool) { return math.Sqrt(x), !(x < 0) }, mathSqrtC},
	"exp":  {mathR(math.Exp), cmplx.Exp},
	"expm1": {mathR(math.Expm1), func(z complex128) complex128 {
		s := math.Sin(imag(z) / 2)
		return complex(math.Expm1(real(z))*math.Cos(imag(z))-2*s*s, math.Exp(real(z))*math.Sin(imag(z)))
	}},
	"log":   {func(x float64) (float64, bool) { return math.Log(x), !(x < 0) }, cmplx.Log},
	"log10": {func(x float64) (float64, bool) { return math.Log10(x), !(x < 0) }, cmplx.Log10},
	"log1p": {func(x float64) (float64, bool) { return math.Log1p(x), !(x < -1) },
		func(z complex128) complex128 { return cmplx.Log(1 + z) }},
	"sin":   {mathR(math.Sin), cmplx.Sin},
	"cos":   {mathR(math.Cos), cmplx.Cos},
	"tan":   {mathR(math.Tan), cmplx.Tan},
	"sec":   {mathR(func(x float64) float64 { return 1 / math.Cos(x) }), func(z complex128) complex128 { return 1 / cmplx.Cos(z) }},
	"csc":   {mathR(func(x float64) float64 { return 1 / math.Sin(x) }), func(z complex128) complex128 { return 1 / cmplx.Sin(z) }},
	"cot":   {mathR(func(x float64) float64 { return 1 / math.Tan(x) }), func(z complex128) complex128 { return 1 / cmplx.Tan(z) }},
	"asin":  {func(x float64) (float64, bool) { return math.Asin(x), !(math.Abs(x) > 1) }, mathAsinC},
	"acos":  {func(x float64) (float64, bool) { return math.Acos(x), !(math.Abs(x) > 1) }, mathAcosC},
	"atan":  {mathR(math.Atan), cmplx.Atan},
	"sinh":  {mathR(math.Sinh), cmplx.Sinh},
	"cosh":  {mathR(math.Cosh), cmplx.Cosh},
	"tanh":  {mathR(math.Tanh), cmplx.Tanh},
	"asinh": {mathR(math.Asinh), cmplx.Asinh},
	"acosh": {func(x float64) (float64, bool) { return math.Acosh(x), !(x < 1) }, cmplx.Acosh},
	"atanh": {func(x float64) (float64, bool) { return math.Atanh(x), !(math.Abs(x) > 1) }, cmplx.Atanh},
	"cbrt":  {mathR(math.Cbrt), nil},
	"gamma": {mathR(mathGamma), nil},
	"erf":   {mathR(math.Erf), nil},
	"erfc":  {mathR(math.Erfc), nil},
	"erfinv": {mathR(func(x float64) float64 {
		if x < -1 || x > 1 {
			return math.NaN()
		}
		return math.Erfinv(x)
	}), nil},
	"erfcinv": {mathR(func(x float64) float64 {
		if x < 0 || x > 2 {
			return math.NaN()
		}
		return math.Erfcinv(x)
	}), nil},
}

// mathSqrtC is the complex square root. For a finite argument off the
// real axis it is computed in polar form, sqrt(|z|) at half the angle, as
// the reference Octave build does, so sqrt(2i) is 1.0000 + 1.0000i with
// rounding in the last place rather than exactly 1 + 1i.
func mathSqrtC(z complex128) complex128 {
	if imag(z) == 0 || cmplx.IsInf(z) || cmplx.IsNaN(z) {
		return cmplx.Sqrt(z)
	}
	rho, theta := math.Sqrt(cmplx.Abs(z)), cmplx.Phase(z)/2
	return complex(rho*math.Cos(theta), rho*math.Sin(theta))
}

// mathAsinC is the complex arcsine. For real arguments outside [-1, 1]
// the branch is the one MATLAB and current Octave use: asin(2) is
// pi/2 - 1.3170i.
func mathAsinC(z complex128) complex128 {
	if imag(z) == 0 && math.Abs(real(z)) > 1 {
		if real(z) > 0 {
			return complex(math.Pi/2, -math.Acosh(real(z)))
		}
		return complex(-math.Pi/2, math.Acosh(-real(z)))
	}
	return cmplx.Asin(z)
}

// mathAcosC is the complex arccosine: acos(2) is 0 + 1.3170i.
func mathAcosC(z complex128) complex128 {
	if imag(z) == 0 && math.Abs(real(z)) > 1 {
		if real(z) > 0 {
			return complex(0, math.Acosh(real(z)))
		}
		return complex(math.Pi, -math.Acosh(-real(z)))
	}
	return cmplx.Acos(z)
}

// mathGamma is the gamma function with Octave's conventions at the poles:
// Inf at 0, at the negative integers and at -Inf. Small positive
// integers are computed by exact multiplication.
func mathGamma(x float64) float64 {
	switch {
	case x == 0:
		if math.Signbit(x) {
			return math.Inf(-1)
		}
		return math.Inf(1)
	case math.IsInf(x, -1):
		return math.Inf(1) // observed in Octave 11: gamma(-Inf) is Inf
	case x < 0 && x == math.Trunc(x):
		return math.Inf(1)
	case x > 0 && x <= 171 && x == math.Trunc(x):
		return mathFactorial(x - 1)
	}
	return math.Gamma(x)
}

// mathFactorial returns n! for a non-negative integer n.
func mathFactorial(n float64) float64 {
	if n > 170 {
		return math.Inf(1)
	}
	r := 1.0
	for i := 2.0; i <= n; i++ {
		r *= i
	}
	return r
}

func registerMathElem(in *interp.Interp) {
	for name, m := range mathMappers {
		regM(in, mathMapperBuiltin(m), name)
	}
	regM(in, biMathLog2, "log2")
	regM(in, biMathLgamma, "lgamma", "gammaln")
	regM(in, mathRealOnly("produced complex result", func(x float64) (float64, bool) { return math.Sqrt(x), !(x < 0) }), "realsqrt")
	regM(in, mathRealOnly("produced complex result", func(x float64) (float64, bool) { return math.Log(x), !(x < 0) }), "reallog")
	regM(in, biMathAbs, "abs")
	regM(in, biMathSign, "sign")
	regM(in, mathRounder(math.Floor), "floor")
	regM(in, mathRounder(math.Ceil), "ceil")
	regM(in, mathRounder(math.Round), "round")
	regM(in, mathRounder(math.Trunc), "fix")
	regM(in, biMathReal, "real")
	regM(in, biMathImag, "imag")
	regM(in, biMathConj, "conj")
	regM(in, biMathAngle, "angle", "arg")
	// Element-wise: results are new arrays (or an argument, which the
	// interpreter handles), never containers of arguments.
	for name := range mathMappers {
		in.MarkNonRetaining(name)
	}
	in.MarkNonRetaining("log2", "lgamma", "gammaln", "realsqrt", "reallog", "abs", "sign",
		"floor", "ceil", "round", "fix", "real", "imag", "conj", "angle", "arg")
	// Scalar forms: the element functions the built-ins apply to a real
	// double argument (a mapper whose result would be complex runs the
	// built-in).
	for name, m := range mathMappers {
		in.SetScalarFunc1(name, m.fr)
	}
	for name, f := range map[string]func(float64) float64{
		"abs": math.Abs, "floor": math.Floor, "ceil": math.Ceil, "round": math.Round, "fix": math.Trunc,
	} {
		in.SetScalarFunc1(name, func(x float64) (float64, bool) { return f(x), true })
	}
	regM(in, mathScale(math.Pi/180, "DEG"), "deg2rad")
	regM(in, mathScale(180/math.Pi, "RAD"), "rad2deg")
	regM(in, biMathIsfinite, "isfinite")
	regM(in, biMathSignbit, "signbit")
	regM(in, biMathNextpow2, "nextpow2")
	regM(in, biMathComplex, "complex")
	regM(in, biMathCast, "cast")
	regM(in, biMathFactorial, "factorial")
	in.MarkNonRetaining("isfinite", "signbit")
}

// mathMapArg returns the single argument of an element-wise mapper.
// Octave's mappers reject char input ("argument must be numeric") and are
// "not defined for" cells, structs and handles.
func mathMapArg(c *interp.Call) (*value.Array, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok {
		return nil, c.Errorf("not defined for %s", value.TypeName(c.Args[0]))
	}
	if a.Class() == value.Char {
		// A few mappers work on character codes (for Matlab
		// compatibility); every other one rejects text.
		switch c.Name {
		case "abs", "ceil", "fix", "floor", "imag", "real", "round":
			return mathToDouble(a), nil
		}
		return nil, c.Errorf("argument must be numeric")
	}
	return a, nil
}

// mathFloatArg returns the single argument of a floating-point mapper:
// integer input is computed in double (and gives a double result).
func mathFloatArg(c *interp.Call) (*value.Array, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	if a.Class().IsInteger() {
		a = mathToDouble(a)
	}
	return a, nil
}

func mathMapperBuiltin(m mathMapper) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		a, err := mathFloatArg(c)
		if err != nil {
			return nil, err
		}
		if m.fc == nil {
			if a.IsComplex() {
				return nil, c.Errorf("not defined for complex arguments")
			}
			v, err := value.MapFloat(a, func(x float64) float64 { y, _ := m.fr(x); return y })
			return mathOne(c, v, err)
		}
		v, err := value.MapFloatOrComplex(a, m.fr, m.fc)
		return mathOne(c, v, err)
	}
}

// mathRealOnly builds realsqrt and reallog: an error instead of a complex
// result.
func mathRealOnly(msg string, f func(float64) (float64, bool)) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		a, err := mathFloatArg(c)
		if err != nil {
			return nil, err
		}
		if a.IsComplex() {
			return nil, c.Errorf("%s", msg)
		}
		bad := false
		v, err := value.MapFloat(a, func(x float64) float64 {
			y, ok := f(x)
			bad = bad || !ok
			return y
		})
		if bad {
			return nil, c.Errorf("%s", msg)
		}
		return mathOne(c, v, err)
	}
}

// biMathLog2 implements log2(x) and [f, e] = log2(x).
func biMathLog2(c *interp.Call) ([]value.Value, error) {
	a, err := mathFloatArg(c)
	if err != nil {
		return nil, err
	}
	if c.Nargout < 2 {
		v, err := value.MapFloatOrComplex(a,
			func(x float64) (float64, bool) { return math.Log2(x), !(x < 0) },
			func(z complex128) complex128 { return cmplx.Log(z) / math.Ln2 })
		return mathOne(c, v, err)
	}
	if a.IsComplex() {
		return nil, c.Errorf("not defined for complex arguments with two outputs")
	}
	xs := a.Float64s()
	f, e := make([]float64, len(xs)), make([]float64, len(xs))
	for i, x := range xs {
		if x == 0 || math.IsInf(x, 0) || math.IsNaN(x) {
			f[i] = x
			continue
		}
		fr, ex := math.Frexp(x)
		f[i], e[i] = fr, float64(ex)
	}
	cls := mathFloatClass(a.Class())
	return []value.Value{mathFromFloats(cls, a.Dims(), f), mathFromFloats(cls, a.Dims(), e)}, nil
}

// biMathLgamma implements lgamma/gammaln: log(gamma(x)), complex where
// gamma(x) is negative.
func biMathLgamma(c *interp.Call) ([]value.Value, error) {
	a, err := mathFloatArg(c)
	if err != nil {
		return nil, err
	}
	if a.IsComplex() {
		return nil, c.Errorf("not defined for complex arguments")
	}
	// UNVERIFIED: for x < 0 with gamma(x) < 0 the result is log|gamma(x)| + pi*i.
	v, err := value.MapFloatOrComplex(a,
		func(x float64) (float64, bool) {
			lg, sign := math.Lgamma(x)
			return lg, sign >= 0 || math.IsInf(lg, 0) || math.IsNaN(lg)
		},
		func(z complex128) complex128 {
			lg, sign := math.Lgamma(real(z))
			if sign < 0 && !math.IsInf(lg, 0) {
				return complex(lg, math.Pi)
			}
			return complex(lg, 0)
		})
	return mathOne(c, v, err)
}

func biMathAbs(c *interp.Call) ([]value.Value, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	v, err := value.Abs(a)
	return mathOne(c, v, err)
}

func biMathSign(c *interp.Call) ([]value.Value, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	if a.IsComplex() {
		v, err := value.MapComplex(a, func(z complex128) complex128 {
			if z == 0 {
				return 0
			}
			return z / complex(cmplx.Abs(z), 0)
		})
		return mathOne(c, v, err)
	}
	v, err := value.MapFloat(a, func(x float64) float64 {
		switch {
		case x > 0:
			return 1
		case x < 0:
			return -1
		case x == 0:
			return 0
		}
		return x // NaN
	})
	return mathOne(c, v, err)
}

// mathRounder builds floor, ceil, round and fix: integer classes are
// unchanged, complex numbers are rounded part by part.
func mathRounder(f func(float64) float64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		a, err := mathMapArg(c)
		if err != nil {
			return nil, err
		}
		if a.Class().IsInteger() {
			return one(a), nil
		}
		if a.IsComplex() {
			v, err := value.MapComplex(a, func(z complex128) complex128 {
				return complex(f(real(z)), f(imag(z)))
			})
			return mathOne(c, v, err)
		}
		v, err := value.MapFloat(a, f)
		return mathOne(c, v, err)
	}
}

func biMathReal(c *interp.Call) ([]value.Value, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	if !a.Class().IsNumeric() {
		a = mathToDouble(a)
	}
	v, err := value.Real(a)
	return mathOne(c, v, err)
}

func biMathImag(c *interp.Call) ([]value.Value, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	if !a.Class().IsNumeric() {
		a = mathToDouble(a)
	}
	v, err := value.Imag(a)
	return mathOne(c, v, err)
}

func biMathConj(c *interp.Call) ([]value.Value, error) {
	a, err := mathMapArg(c)
	if err != nil {
		return nil, err
	}
	if !a.Class().IsNumeric() {
		a = mathToDouble(a)
	}
	v, err := value.Conj(a)
	return mathOne(c, v, err)
}

func biMathAngle(c *interp.Call) ([]value.Value, error) {
	a, err := mathFloatArg(c)
	if err != nil {
		return nil, err
	}
	zs := a.Complex128s()
	out := make([]float64, len(zs))
	for i, z := range zs {
		out[i] = math.Atan2(imag(z), real(z))
	}
	return one(mathFromFloats(mathFloatClass(a.Class()), a.Dims(), out)), nil
}

// mathScale builds deg2rad and rad2deg.
func mathScale(k float64, argName string) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		a, ok := c.Args[0].(*value.Array)
		if !ok || !a.Class().IsFloat() {
			return nil, c.Errorf("%s must be a floating point class (double or single)", argName)
		}
		if a.IsComplex() {
			v, err := value.MapComplex(a, func(z complex128) complex128 { return z * complex(k, 0) })
			return mathOne(c, v, err)
		}
		v, err := value.MapFloat(a, func(x float64) float64 { return x * k })
		return mathOne(c, v, err)
	}
}

func biMathIsfinite(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	fin := func(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) }
	if a.IsComplex() {
		zs := a.Complex128s()
		out := make([]bool, len(zs))
		for i, z := range zs {
			out[i] = fin(real(z)) && fin(imag(z))
		}
		return one(value.New(append([]int(nil), a.Dims()...), out)), nil
	}
	v, err := value.MapBool(a, fin)
	return mathOne(c, v, err)
}

func biMathSignbit(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathRealArr(c, 0)
	if err != nil {
		return nil, err
	}
	v, err := value.MapBool(a, math.Signbit)
	return mathOne(c, v, err)
}

// biMathNextpow2 implements nextpow2: the smallest n with 2^n >= abs(x).
func biMathNextpow2(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	if !a.Class().IsNumeric() {
		return nil, c.Errorf("X must be numeric")
	}
	zs := a.Complex128s()
	out := make([]float64, len(zs))
	for i, z := range zs {
		x := cmplx.Abs(z)
		switch {
		case x == 0:
			out[i] = 0
		case math.IsInf(x, 0) || math.IsNaN(x):
			out[i] = x
		default:
			f, e := math.Frexp(x)
			if f == 0.5 {
				e--
			}
			out[i] = float64(e)
		}
	}
	return one(mathFromFloats(mathFloatClass(a.Class()), a.Dims(), out)), nil
}

// biMathComplex implements complex(x) and complex(re, im); the result
// keeps its complex storage even when the imaginary part is zero.
func biMathComplex(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	re, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	single := re.Class() == value.Single
	var data []complex128
	var dims []int
	if len(c.Args) == 1 {
		if re.IsComplex() {
			return one(re), nil
		}
		xs := re.Float64s()
		data = make([]complex128, len(xs))
		for i, x := range xs {
			data[i] = complex(x, 0)
		}
		dims = re.Dims()
	} else {
		im, err := mathArr(c, 1)
		if err != nil {
			return nil, err
		}
		if re.IsComplex() || im.IsComplex() {
			return nil, c.Errorf("invalid conversion")
		}
		single = single || im.Class() == value.Single
		rs, is := re.Float64s(), im.Float64s()
		rd, ok := value.Broadcast(re.Dims(), im.Dims(), nil)
		if !ok || (re.Numel() != 1 && im.Numel() != 1 && !mathSameDims(re.Dims(), im.Dims())) {
			return nil, c.Errorf("dimension mismatch")
		}
		if err := allocN(mathNumel(rd), szComplex); err != nil {
			return nil, err
		}
		data = make([]complex128, mathNumel(rd))
		value.Broadcast(re.Dims(), im.Dims(), func(o, ia, ib int) { data[o] = complex(rs[ia], is[ib]) })
		dims = rd
	}
	var v value.Value = value.ComplexMatrix(append([]int(nil), dims...), data)
	if single {
		if r, err := value.Convert(v, value.Single); err == nil {
			v = r
		}
	}
	return one(v), nil
}

// biMathCast implements cast(x, "class") and cast(x, "like", var).
func biMathCast(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if !c.IsString(1) {
		return nil, c.Errorf("TYPE must be a string")
	}
	name, _ := c.String(1)
	if len(c.Args) == 3 {
		if name != "like" {
			return nil, c.InvalidCall()
		}
		name = c.Args[2].Class().String()
	}
	cls, ok := value.ClassByName(name)
	if !ok || !(cls.IsNumeric() || cls == value.Logical || cls == value.Char) {
		return nil, c.Errorf("type conversion to '%s' is not supported", name)
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok {
		return nil, c.Errorf("type conversion from '%s' is not supported", c.Args[0].Class())
	}
	v, err := value.Convert(a, cls)
	if err != nil {
		return nil, err
	}
	return one(v), nil
}

func biMathFactorial(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	bad := a.IsComplex()
	for _, x := range a.Float64s() {
		if x < 0 || (x != math.Trunc(x) && !math.IsNaN(x)) {
			bad = true
		}
	}
	if bad {
		return nil, c.Errorf("all N must be real non-negative integers")
	}
	v, err := value.MapFloat(a, func(x float64) float64 {
		if math.IsNaN(x) {
			return x
		}
		return mathFactorial(x)
	})
	return mathOne(c, v, err)
}
