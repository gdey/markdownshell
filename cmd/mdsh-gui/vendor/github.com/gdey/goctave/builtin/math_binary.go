package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathBinary) }

func registerMathBinary(in *interp.Interp) {
	regM(in, biMathAtan2, "atan2")
	regM(in, biMathHypot, "hypot")
	regM(in, mathBroadcast(mathBeta, true), "beta")
	regM(in, biMathMod, "mod")
	regM(in, biMathRem, "rem")
	regM(in, biMathIdivide, "idivide")
	regM(in, biMathPow2, "pow2")
	regM(in, biMathRealpow, "realpow")
	regM(in, biMathNthroot, "nthroot")
	regM(in, biMathNchoosek, "nchoosek")
	// Element-wise: results are new arrays (or an argument, which the
	// interpreter handles), never containers of arguments.
	in.MarkNonRetaining("atan2", "hypot", "beta", "mod", "rem", "idivide", "pow2", "realpow", "nthroot")
	// Scalar forms: the element functions the built-ins apply to real
	// double operands.
	in.SetScalarFunc2("mod", func(x, y float64) (float64, bool) { return mathMod(x, y), true })
	in.SetScalarFunc2("rem", func(x, y float64) (float64, bool) { return mathRem(x, y), true })
	in.SetScalarFunc2("atan2", func(x, y float64) (float64, bool) { return math.Atan2(x, y), true })
}

// mathBroadcast builds a two-argument broadcasting function on real
// arrays. With floatOnly the integer classes are rejected.
func mathBroadcast(f func(x, y float64) float64, floatOnly bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, 2); err != nil {
			return nil, err
		}
		for i := range c.Args {
			a, err := mathArr(c, i)
			if err != nil {
				return nil, err
			}
			if a.IsComplex() || (floatOnly && a.Class().IsInteger()) {
				return nil, c.Errorf("not defined for %s arguments", mathTypeName(a))
			}
		}
		v, err := value.BroadcastFloat(c.Name, c.Args[0], c.Args[1], f)
		return mathOne(c, v, err)
	}
}

// biMathAtan2 implements atan2(y, x) for real floating-point, logical and
// integer arguments.
func biMathAtan2(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	for i := range c.Args {
		a, ok := c.Args[i].(*value.Array)
		if !ok || a.Class() == value.Char {
			return nil, mathTypeErr(c, c.Args[i])
		}
		if a.IsComplex() {
			return nil, c.Errorf("not defined for complex numbers")
		}
	}
	v, err := value.BroadcastFloat(c.Name, mathFloatOperand(c.Args[0]), mathFloatOperand(c.Args[1]), math.Atan2)
	return mathOne(c, v, err)
}

// mathFloatOperand converts integer-class arrays to double so that the
// result of a floating-point function is double (single stays single).
func mathFloatOperand(v value.Value) value.Value {
	if a, ok := v.(*value.Array); ok && !a.Class().IsFloat() {
		return mathToDouble(a)
	}
	return v
}

// biMathHypot implements hypot(x, y, ...): complex arguments are replaced
// by their magnitude and more than two arguments are folded left to right.
func biMathHypot(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) < 2 {
		return nil, c.InvalidCall()
	}
	var acc value.Value
	for i := range c.Args {
		a, ok := c.Args[i].(*value.Array)
		if !ok || a.Class() == value.Char {
			return nil, mathTypeErr(c, c.Args[i])
		}
		var cur value.Value = a
		if a.IsComplex() {
			r, err := value.Abs(a)
			if err != nil {
				return nil, mathWrap(c, err)
			}
			cur = r
		}
		cur = mathFloatOperand(cur)
		if i == 0 {
			acc = cur
			continue
		}
		r, err := value.BroadcastFloat(c.Name, acc, cur, math.Hypot)
		if err != nil {
			return nil, mathWrap(c, err)
		}
		acc = r
	}
	return one(acc), nil
}

func mathBeta(a, b float64) float64 {
	la, sa := math.Lgamma(a)
	lb, sb := math.Lgamma(b)
	lab, sab := math.Lgamma(a + b)
	return float64(sa*sb*sab) * math.Exp(la+lb-lab)
}

// mathMod is Octave's mod for floating-point operands: the result has the
// sign of y, mod(x, 0) is x, and a quotient within eps of an integer
// gives exactly 0.
// mathTruncRem is math.Mod(x, y) for integer-valued finite x and nonzero
// y: the remainder of truncated division, with the sign of x. Below 2^62 it
// is computed with integer division, which is exact and much faster than
// math.Mod (a loop of Frexp/Ldexp, notably slow under wasm).
func mathTruncRem(x, y float64) float64 {
	const lim = 1 << 62
	if x > -lim && x < lim && y > -lim && y < lim {
		r := float64(int64(x) % int64(y))
		if r == 0 && math.Signbit(x) {
			return math.Copysign(0, -1) // math.Mod keeps the sign of x
		}
		return r
	}
	return math.Mod(x, y)
}

func mathMod(x, y float64) float64 {
	switch {
	case y == 0:
		return x
	case math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0):
		return math.NaN()
	case math.IsInf(y, 0):
		// Octave 11: x - floor(x/y)*y with an infinite y is NaN.
		return math.NaN()
	}
	if x == math.Trunc(x) && y == math.Trunc(y) {
		r := mathTruncRem(x, y)
		if r != 0 && (r < 0) != (y < 0) {
			r += y
		}
		if r == 0 {
			r = 0 // drop a negative zero
		}
		return r
	}
	q := x / y
	if n := math.Round(q); n != 0 && math.Abs((q-n)/n) < mathEps {
		return 0
	}
	r := x - y*math.Floor(q)
	if r == 0 {
		return 0
	}
	if x != y {
		r = math.Copysign(r, y)
	}
	return r
}

// mathRem is Octave's rem for floating-point operands: the result has the
// sign of x and rem(x, 0) is NaN.
func mathRem(x, y float64) float64 {
	switch {
	case y == 0 || math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0):
		return math.NaN()
	case math.IsInf(y, 0):
		// UNVERIFIED: rem(x, Inf) is NaN like mod(x, Inf) (observed for mod).
		return math.NaN()
	}
	if x == math.Trunc(x) && y == math.Trunc(y) {
		r := mathTruncRem(x, y)
		if r == 0 {
			r = 0
		}
		return r
	}
	q := x / y
	if n := math.Round(q); n != 0 && math.Abs((q-n)/n) < mathEps {
		return 0
	}
	r := x - y*math.Trunc(q)
	if r == 0 {
		return 0
	}
	if x != y {
		r = math.Copysign(r, x)
	}
	return r
}

// mathTwoReal checks the two arguments of mod/rem-like functions and
// reports whether either is of an integer class.
func mathTwoReal(c *interp.Call) (anyInt bool, err error) {
	if err := c.NArgs(2, 2); err != nil {
		return false, err
	}
	for i := range c.Args {
		a, err := mathArr(c, i)
		if err != nil {
			return false, err
		}
		if a.Class() == value.Char || a.Class() == value.Logical {
			return false, mathTypeErr(c, a)
		}
		if a.IsComplex() {
			return false, c.Errorf("not defined for complex numbers")
		}
		anyInt = anyInt || a.Class().IsInteger()
	}
	if ka, kb := c.Args[0].Class(), c.Args[1].Class(); ka.IsInteger() && kb.IsInteger() && ka != kb {
		return false, c.Errorf("cannot combine %s and %s", ka, kb)
	}
	return anyInt, nil
}

// mathWide applies an exact element-wise operation when one operand of
// c.Args[0:2] is int64 or uint64 (float64 cannot hold those values): the
// other operand is converted to the same class first. ok is false when
// neither operand is a 64-bit integer.
func mathWide(c *interp.Call, fi func(x, y int64) int64, fu func(x, y uint64) uint64) (v value.Value, ok bool, err error) {
	cls := c.Args[0].Class()
	if cls != value.Int64 && cls != value.UInt64 {
		cls = c.Args[1].Class()
	}
	if cls != value.Int64 && cls != value.UInt64 {
		return nil, false, nil
	}
	var ops [2]*value.Array
	for i := 0; i < 2; i++ {
		r, err := value.Convert(c.Args[i], cls)
		if err != nil {
			return nil, true, err
		}
		ops[i] = r.(*value.Array)
	}
	var rd []int
	var bok bool
	if cls == value.Int64 {
		xs, _ := value.Data[int64](ops[0])
		ys, _ := value.Data[int64](ops[1])
		rd, bok = value.Broadcast(ops[0].Dims(), ops[1].Dims(), nil)
		if bok {
			if err := allocN(mathNumel(rd), szInt); err != nil {
				return nil, true, err
			}
			out := make([]int64, mathNumel(rd))
			value.Broadcast(ops[0].Dims(), ops[1].Dims(), func(o, ia, ib int) { out[o] = fi(xs[ia], ys[ib]) })
			return value.New(rd, out), true, nil
		}
	} else {
		xs, _ := value.Data[uint64](ops[0])
		ys, _ := value.Data[uint64](ops[1])
		rd, bok = value.Broadcast(ops[0].Dims(), ops[1].Dims(), nil)
		if bok {
			if err := allocN(mathNumel(rd), szInt); err != nil {
				return nil, true, err
			}
			out := make([]uint64, mathNumel(rd))
			value.Broadcast(ops[0].Dims(), ops[1].Dims(), func(o, ia, ib int) { out[o] = fu(xs[ia], ys[ib]) })
			return value.New(rd, out), true, nil
		}
	}
	return nil, true, c.Errorf("nonconformant arguments (op1 is %s, op2 is %s)", value.DimsString(ops[0].Dims()), value.DimsString(ops[1].Dims()))
}

func biMathMod(c *interp.Call) ([]value.Value, error) {
	if _, err := mathTwoReal(c); err != nil {
		return nil, err
	}
	if v, ok, err := mathWide(c, func(x, y int64) int64 {
		if y == 0 {
			return x
		}
		if y == -1 {
			return 0
		}
		r := x % y
		if r != 0 && (r < 0) != (y < 0) {
			r += y
		}
		return r
	}, func(x, y uint64) uint64 {
		if y == 0 {
			return x
		}
		return x % y
	}); ok {
		return mathOne(c, v, err)
	}
	v, err := value.BroadcastFloat("mod", c.Args[0], c.Args[1], mathMod)
	return mathOne(c, v, err)
}

func biMathRem(c *interp.Call) ([]value.Value, error) {
	anyInt, err := mathTwoReal(c)
	if err != nil {
		return nil, err
	}
	if v, ok, err := mathWide(c, func(x, y int64) int64 {
		if y == 0 {
			return x
		}
		if y == -1 {
			return 0
		}
		return x % y
	}, func(x, y uint64) uint64 {
		if y == 0 {
			return x
		}
		return x % y
	}); ok {
		return mathOne(c, v, err)
	}
	f := mathRem
	if anyInt {
		// UNVERIFIED: for integer classes rem(x, 0) is x (as mod).
		f = func(x, y float64) float64 {
			if y == 0 {
				return x
			}
			return mathRem(x, y)
		}
	}
	v, err := value.BroadcastFloat("rem", c.Args[0], c.Args[1], f)
	return mathOne(c, v, err)
}

// biMathIdivide implements idivide(a, b, op) with op "fix" (default),
// "ceil", "round" or "floor".
func biMathIdivide(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	op := "fix"
	if len(c.Args) == 3 {
		s, err := c.String(2)
		if err != nil {
			return nil, c.Errorf("OP must be a string")
		}
		op = s
	}
	var round func(float64) float64
	switch op {
	case "fix":
		round = math.Trunc
	case "ceil":
		round = math.Ceil
	case "round":
		round = math.Round
	case "floor":
		round = math.Floor
	default:
		return nil, c.Errorf("unrecognized rounding type \"%s\"", op)
	}
	var cls [2]value.Class
	for i := 0; i < 2; i++ {
		a, err := mathArr(c, i)
		if err != nil {
			return nil, err
		}
		if a.IsComplex() {
			return nil, c.Errorf("A and B must be real")
		}
		cls[i] = a.Class()
	}
	switch {
	case !cls[0].IsInteger() && !cls[1].IsInteger():
		return nil, c.Errorf("at least one input (A or B) must be an integer type")
	case cls[0].IsInteger() && cls[1].IsInteger() && cls[0] != cls[1]:
		return nil, c.Errorf("integer type of A (%s) must match integer type of B (%s)", cls[0], cls[1])
	}
	icls := cls[0]
	if !icls.IsInteger() {
		icls = cls[1]
	}
	if icls == value.Int64 || icls == value.UInt64 {
		v, err := mathIdivideWide(c, op)
		return mathOne(c, v, err)
	}
	clamp := mathClamp(icls)
	// Octave's integer division: round to nearest, x/0 saturates, 0/0 is 0.
	idiv := func(x, y float64) float64 {
		if y == 0 {
			lo, hi := value.IntRange(icls)
			switch {
			case x > 0:
				return hi
			case x < 0:
				return lo
			}
			return 0
		}
		return clamp(x / y)
	}
	v, err := value.BroadcastFloat("idivide", c.Args[0], c.Args[1], func(x, y float64) float64 {
		if op == "fix" {
			// Observed in GNU Octave 11 (idivide(int32(-7), int32(2)) is
			// -4, idivide(int32(-7), int32(0)) is intmin+1): the rounded
			// integer quotient q is corrected by sign(A) whenever q*B,
			// in saturating integer arithmetic, exceeds A.
			q := idiv(x, y)
			if clamp(q*y) > x {
				switch {
				case x > 0:
					q = clamp(q - 1)
				case x < 0:
					q = clamp(q + 1)
				}
			}
			return q
		}
		return round(x / y)
	})
	return mathOne(c, v, err)
}

// mathIdivideWide is idivide for the 64-bit integer classes, built from
// the exact integer operators of package value: q = A ./ B (rounded) is
// corrected by comparing q .* B with A.
func mathIdivideWide(c *interp.Call, op string) (value.Value, error) {
	a, b := c.Args[0], c.Args[1]
	bin := func(o value.Op, x, y value.Value) (value.Value, error) { return value.Binary(o, x, y) }
	q, err := bin(value.OpElDiv, a, b)
	if err != nil || op == "round" {
		return q, err
	}
	z, err := bin(value.OpElMul, q, b)
	if err != nil {
		return nil, err
	}
	zero := value.Scalar(0)
	and := func(x, y value.Value) value.Value {
		r, e := bin(value.OpElAnd, x, y)
		if e != nil {
			err = e
		}
		return r
	}
	cmp := func(o value.Op, x, y value.Value) value.Value {
		r, e := bin(o, x, y)
		if e != nil {
			err = e
		}
		return r
	}
	over, under := cmp(value.OpGt, z, a), cmp(value.OpLt, z, a)
	bpos, bneg := cmp(value.OpGt, b, zero), cmp(value.OpLt, b, zero)
	apos, aneg := cmp(value.OpGt, a, zero), cmp(value.OpLt, a, zero)
	if err != nil {
		return nil, err
	}
	var dec, inc value.Value
	switch op {
	case "fix":
		// Same rule as the narrow classes: q - sign(A) where q.*B > A.
		dec, inc = and(over, apos), and(over, aneg)
	case "floor":
		d1, d2 := and(bpos, over), and(bneg, under)
		dec, _ = bin(value.OpElOr, d1, d2)
	case "ceil":
		i1, i2 := and(bpos, under), and(bneg, over)
		inc, _ = bin(value.OpElOr, i1, i2)
	}
	if err != nil {
		return nil, err
	}
	if dec != nil {
		if q, err = bin(value.OpSub, q, dec); err != nil {
			return nil, err
		}
	}
	if inc != nil {
		if q, err = bin(value.OpAdd, q, inc); err != nil {
			return nil, err
		}
	}
	return q, nil
}

// biMathPow2 implements pow2(x) = 2.^x and pow2(f, e) = f .* 2.^e.
func biMathPow2(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if len(c.Args) == 1 {
		return oneErr(c.Interp.Binary(value.OpElPow, value.Scalar(2), c.Args[0]))
	}
	for i := range c.Args {
		if _, err := mathRealArr(c, i); err != nil {
			return nil, err
		}
	}
	v, err := value.BroadcastFloat("pow2", c.Args[0], c.Args[1], func(f, e float64) float64 {
		if e == math.Trunc(e) && math.Abs(e) < 1<<20 {
			return math.Ldexp(f, int(e))
		}
		return f * math.Pow(2, e)
	})
	return mathOne(c, v, err)
}

func biMathRealpow(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	for i := range c.Args {
		a, err := mathArr(c, i)
		if err != nil {
			return nil, err
		}
		if a.IsComplex() {
			return nil, c.Errorf("produced complex result")
		}
	}
	bad := false
	v, err := value.BroadcastFloat("realpow", c.Args[0], c.Args[1], func(x, y float64) float64 {
		if x < 0 && y != math.Trunc(y) {
			bad = true
		}
		return math.Pow(x, y)
	})
	if bad {
		return nil, c.Errorf("produced complex result")
	}
	return mathOne(c, v, err)
}

// mathNthroot is the real n-th root of x (n a nonzero integer).
func mathNthroot(x, n float64) float64 {
	switch {
	case n == 1:
		return x
	case n == 2:
		return math.Sqrt(x)
	case n == 3:
		return math.Cbrt(x)
	case n == -1:
		return 1 / x
	case math.IsInf(n, 0):
		return 1
	}
	if x == 0 || math.IsInf(x, 0) || math.IsNaN(x) {
		if n < 0 {
			return 1 / x
		}
		return x
	}
	ax := math.Abs(x)
	y := math.Pow(ax, 1/n)
	// One Newton step removes the rounding error of 1/n, so that exact
	// roots such as nthroot(32, 5) come out exactly.
	if n > 0 && !math.IsInf(y, 0) && y != 0 {
		if p := math.Pow(y, n-1); !math.IsInf(p, 0) && p != 0 {
			y -= (y*p - ax) / (n * p)
		}
	}
	if x < 0 {
		y = -y
	}
	return y
}

func biMathNthroot(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	n, err := mathArr(c, 1)
	if err != nil {
		return nil, err
	}
	if x.IsComplex() || n.IsComplex() {
		return nil, c.Errorf("X and N must be real")
	}
	neg := false
	for _, v := range x.Float64s() {
		neg = neg || v < 0
	}
	for _, v := range n.Float64s() {
		if v == 0 || (v != math.Trunc(v) && !math.IsInf(v, 0)) || math.IsNaN(v) {
			return nil, c.Errorf("N must be a real nonzero scalar or matrix")
		}
		if neg && math.Mod(v, 2) == 0 {
			return nil, c.Errorf("N must be an odd integer if X contains negative values")
		}
	}
	v, err := value.BroadcastFloat("nthroot", x, n, mathNthroot)
	return mathOne(c, v, err)
}

// biMathNchoosek implements nchoosek(n, k) (binomial coefficient) and
// nchoosek(v, k) (all combinations of the elements of v, one per row).
func biMathNchoosek(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	ka, ok := c.Args[1].(*value.Array)
	if !ok || ka.IsComplex() || ka.Numel() != 1 || ka.Float(0) < 0 || !mathIsInt(ka.Float(0)) {
		return nil, c.Errorf("K must be an integer >= 0")
	}
	k := ka.Float(0)
	set := c.Args[0]
	switch set.(type) {
	case *value.Array, *value.Cell:
	default:
		return nil, mathTypeErr(c, set)
	}
	if na, ok := set.(*value.Array); ok && na.Numel() == 1 && na.Class() != value.Char {
		n := na.Float(0)
		if na.IsComplex() || n < 0 || !mathIsInt(n) || k > n {
			return nil, c.Errorf("N must be a non-negative integer >= K")
		}
		kk := math.Min(k, n-k)
		r := 1.0
		for i := 1.0; i <= kk; i++ {
			r = math.Round(r * (n - kk + i) / i)
		}
		if r > 1<<53 {
			c.Interp.Warn("Octave:nchoosek:large-output", "nchoosek: possible loss of precision")
		}
		return one(mathFromFloats(mathKeepClass(na.Class()), []int{1, 1}, []float64{r})), nil
	}
	if !mathIsVec(set.Dims()) {
		return nil, c.Errorf("N must be a scalar or a vector")
	}
	// Combinations of the elements of a vector (numeric, char or cell),
	// one per row, in lexicographic order of position.
	n, ki := set.Numel(), int(k)
	if ki > n {
		return oneErr(arrGather(set, nil, []int{0, ki}))
	}
	if ki == 0 {
		return oneErr(arrGather(set, nil, []int{1, 0}))
	}
	// The number of rows, computed exactly as long as it is small enough
	// to be allocated at all.
	count := 1.0
	for i, kk := 1, min(ki, n-ki); i <= kk; i++ {
		count = math.Round(count * float64(n-kk+i) / float64(i))
		if count > 1<<40 {
			return nil, errOutOfMemory()
		}
	}
	// The result plus the row and position tables built on the way.
	if err := allocN(mulInt(int(count), ki), 4*szInt); err != nil {
		return nil, err
	}
	var rows [][]int
	comb := make([]int, ki)
	for i := range comb {
		comb[i] = i
	}
	tk := ticker{c: c}
	for {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		rows = append(rows, append([]int(nil), comb...))
		i := ki - 1
		for i >= 0 && comb[i] == n-ki+i {
			i--
		}
		if i < 0 {
			break
		}
		comb[i]++
		for j := i + 1; j < ki; j++ {
			comb[j] = comb[j-1] + 1
		}
	}
	pos := make([]int, len(rows)*ki)
	for r, row := range rows {
		for j, ix := range row {
			pos[j*len(rows)+r] = ix
		}
	}
	return oneErr(arrGather(set, pos, []int{len(rows), ki}))
}
