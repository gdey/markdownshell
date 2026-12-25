package builtin

import (
	"math"
	"math/cmplx"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathReduce) }

func registerMathReduce(in *interp.Interp) {
	regM(in, mathSumBuiltin(false, false), "sum")
	regM(in, mathSumBuiltin(true, false), "prod")
	regM(in, mathSumBuiltin(false, true), "cumsum")
	regM(in, mathSumBuiltin(true, true), "cumprod")
	regM(in, biMathSumsq, "sumsq")
	regM(in, mathAnyAll(false), "any")
	regM(in, mathAnyAll(true), "all")
	regM(in, mathMinMax(true), "max")
	regM(in, mathMinMax(false), "min")
	regM(in, mathCumMinMax(true), "cummax")
	regM(in, mathCumMinMax(false), "cummin")
	regM(in, biMathRange, "range")
	regM(in, biMathNnz, "nnz")
	regM(in, biMathNonzeros, "nonzeros")
	regM(in, biMathNzmax, "nzmax")
	in.MarkNonRetaining("any", "all", "nnz", "sumsq")
}

// mathClamp returns the per-step saturation function of class k: integer
// classes round and saturate after every operation, as Octave's integer
// arithmetic does; other classes are unchanged.
func mathClamp(k value.Class) func(float64) float64 {
	if !k.IsInteger() {
		return func(x float64) float64 { return x }
	}
	lo, hi := value.IntRange(k)
	return func(x float64) float64 {
		switch {
		case x != x:
			return 0
		case x < lo:
			return lo
		case x > hi:
			return hi
		}
		return math.Round(x)
	}
}

// mathSumProd computes sum, prod, cumsum or cumprod of a along dim
// (1-based, 0: default). opt is "", "native" or "double".
func mathSumProd(a *value.Array, dim int, isProd, cum bool, opt string) (value.Value, error) {
	in := a.Class()
	out := mathKeepClass(in)
	logicalOut := false
	switch opt {
	case "double":
		out = value.Double
		a = mathToDouble(a)
		if a.Class() == value.Single {
			if r, err := value.ToDouble(a); err == nil {
				a = r.(*value.Array)
			}
		}
	case "native":
		logicalOut = in == value.Logical
	default:
		// Octave 11: sum and prod of an integer array are computed in
		// double (no saturation) unless "native" is given; cumsum and
		// cumprod keep the integer class.
		if !cum && in.IsInteger() {
			out = value.Double
			a = mathToDouble(a)
		}
	}
	if !cum {
		a = mathScalarEmpty(a, dim)
	}
	clamp := mathClamp(out)
	init := 0.0
	if isProd {
		init = 1
	}
	outLen := func(n int) int {
		if cum {
			return n
		}
		return 1
	}
	var v value.Value
	var err error
	if a.IsComplex() {
		v, err = value.ApplyDimComplex(a, dim, outLen, func(xs, ys []complex128) {
			acc := complex(init, 0)
			for i, x := range xs {
				if isProd {
					acc *= x
				} else {
					acc += x
				}
				if cum {
					ys[i] = acc
				}
			}
			if !cum {
				ys[0] = acc
			}
		})
	} else {
		v, err = value.ApplyDim(a, dim, outLen, func(xs, ys []float64) {
			acc := init
			for i, x := range xs {
				if isProd {
					acc = clamp(acc * x)
				} else {
					acc = clamp(acc + x)
				}
				if cum {
					ys[i] = acc
				}
			}
			if !cum {
				ys[0] = acc
			}
		})
	}
	if err != nil {
		return nil, err
	}
	switch {
	case logicalOut:
		return value.MapBool(v, func(x float64) bool { return x != 0 })
	case out.IsInteger():
		return value.Convert(v, out)
	}
	return v, nil
}

func mathSumBuiltin(isProd, cum bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 3); err != nil {
			return nil, err
		}
		a, err := mathArr(c, 0)
		if err != nil {
			return nil, err
		}
		if cum && a.Class() == value.Char {
			return nil, mathTypeErr(c, a)
		}
		dim, opt := 0, ""
		for _, arg := range c.Args[1:] {
			if value.IsString(arg) {
				s, _ := value.StringValue(arg)
				switch s {
				case "native", "double":
					opt = s
				case "extra":
				default:
					return nil, c.Errorf("unrecognized type argument '%s'", s)
				}
				continue
			}
			if dim != 0 {
				return nil, c.InvalidCall()
			}
			if dim, err = mathDimValue(c, arg); err != nil {
				return nil, err
			}
		}
		v, err := mathSumProd(a, dim, isProd, cum, opt)
		return mathOne(c, v, err)
	}
}

// biMathSumsq implements sumsq(x, dim): sum of abs(x).^2.
func biMathSumsq(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	dim, err := mathOptDim(c, 1)
	if err != nil {
		return nil, err
	}
	sq, err := mathAbsSq(a)
	if err != nil {
		return nil, mathWrap(c, err)
	}
	v, err := mathSumProd(sq, dim, false, false, "")
	return mathOne(c, v, err)
}

// mathAbsSq returns abs(a).^2 as a real array (integer classes keep their
// class and saturate).
func mathAbsSq(a *value.Array) (*value.Array, error) {
	if a.IsComplex() {
		zs := a.Complex128s()
		out := make([]float64, len(zs))
		for i, z := range zs {
			out[i] = real(z)*real(z) + imag(z)*imag(z)
		}
		return mathFromFloats(mathFloatClass(a.Class()), a.Dims(), out).(*value.Array), nil
	}
	v, err := value.MapFloat(a, func(x float64) float64 { return x * x })
	if err != nil {
		return nil, err
	}
	return v.(*value.Array), nil
}

// mathAnyAll builds any and all.
func mathAnyAll(isAll bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 2); err != nil {
			return nil, err
		}
		switch c.Args[0].(type) {
		case *value.Array:
		case *value.Cell:
			// Octave 11 quietly answers [] for a cell array.
			return one(value.Zeros(0, 0)), nil
		default:
			c.Interp.Warn("Octave:deprecated-function", "%s: non-numeric and non-logical input will throw an error in Octave 12 and later", c.Name)
			return one(value.Scalar(0)), nil
		}
		a, err := mathArr(c, 0)
		if err != nil {
			return nil, err
		}
		dim, err := mathOptDim(c, 1)
		if err != nil {
			return nil, err
		}
		a = mathScalarEmpty(a, dim)
		zs := a.Complex128s()
		d := mathDim0(a.Dims(), dim)
		rd := mathWithDim(a.Dims(), d, 1)
		if err := allocN(mathNumel(rd), szByte); err != nil {
			return nil, err
		}
		out := make([]bool, mathNumel(rd))
		if err := mathVectors(c, a.Dims(), d, func(k int, idx []int) {
			r := isAll
			for _, i := range idx {
				// NaN counts as true for all but is ignored by any.
				t := zs[i] != 0
				if !isAll && zs[i] != zs[i] {
					t = false
				}
				if t != isAll {
					r = t
					break
				}
			}
			out[k] = r
		}); err != nil {
			return nil, err
		}
		return one(value.New(rd, out)), nil
	}
}

// mathBetter reports whether candidate x should replace the current best
// y for max (isMax) or min.
func mathBetter(isMax bool, x, y float64) bool {
	if isMax {
		return x > y
	}
	return x < y
}

// mathPick returns the position of the maximum (or minimum) of keys,
// ignoring NaN; position 0 when every key is NaN. tie (may be nil) breaks
// ties between equal keys: for complex data it holds the arguments.
func mathPick(isMax bool, keys, tie []float64) int {
	best := -1
	for i, x := range keys {
		if x != x {
			continue
		}
		if best < 0 || mathBetter(isMax, x, keys[best]) ||
			(tie != nil && x == keys[best] && mathBetter(isMax, tie[i], tie[best])) {
			best = i
		}
	}
	return max(best, 0)
}

// mathPhases returns the arguments of a complex array's elements (nil for
// a real array), the tie-breaker of max and min for equal moduli.
func mathPhases(a *value.Array) []float64 {
	if !a.IsComplex() {
		return nil
	}
	zs := a.Complex128s()
	ph := make([]float64, len(zs))
	for i, z := range zs {
		ph[i] = cmplx.Phase(z)
	}
	return ph
}

// mathKeys returns the comparison keys of an array: the values of a real
// array, the moduli of a complex one (NaN when either part is NaN).
func mathKeys(a *value.Array) []float64 {
	if !a.IsComplex() {
		return a.Float64s()
	}
	zs := a.Complex128s()
	keys := make([]float64, len(zs))
	for i, z := range zs {
		keys[i] = cmplx.Abs(z)
		if cmplx.IsNaN(z) {
			keys[i] = math.NaN()
		}
	}
	return keys
}

// mathGather returns a(picks) (0-based linear indices) with dimensions
// rd; logical and char input gives double.
func mathGather(a *value.Array, picks []int, rd []int) (value.Value, error) {
	ones := make([]int, len(picks))
	for i, p := range picks {
		ones[i] = p + 1
	}
	v, err := value.Index(a, []value.Idx{value.IdxInts(ones...)})
	if err != nil {
		return nil, err
	}
	if v, err = value.Reshape(v, rd...); err != nil {
		return nil, err
	}
	if !a.Class().IsNumeric() {
		return value.ToDouble(v)
	}
	return v, nil
}

// mathMinMaxDim computes [m, i] = max(a, [], dim) (or min).
func mathMinMaxDim(c *interp.Call, a *value.Array, dim int, isMax bool) (m, idx value.Value, err error) {
	if dim == 0 && mathIs00(a.Dims()) {
		return value.Empty(), value.Empty(), nil
	}
	d := mathDim0(a.Dims(), dim)
	keys := mathKeys(a)
	phases := mathPhases(a)
	var tbuf []float64
	rd := mathWithDim(a.Dims(), d, 1)
	if d < len(a.Dims()) && a.Dims()[d] == 0 {
		rd[d] = 0 // a zero-length dimension stays empty
	}
	total := mathNumel(rd)
	if err := allocN(total, 2*szFloat); err != nil {
		return nil, nil, err
	}
	picks := make([]int, total)
	pos := make([]float64, total)
	if total > 0 {
		buf := make([]float64, 0, 16)
		if err := mathVectors(c, a.Dims(), d, func(k int, ix []int) {
			buf = buf[:0]
			for _, i := range ix {
				buf = append(buf, keys[i])
			}
			if phases != nil {
				tbuf = tbuf[:0]
				for _, i := range ix {
					tbuf = append(tbuf, phases[i])
				}
			}
			p := mathPick(isMax, buf, tbuf)
			picks[k], pos[k] = ix[p], float64(p+1)
		}); err != nil {
			return nil, nil, err
		}
	}
	if m, err = mathGather(a, picks, rd); err != nil {
		return nil, nil, err
	}
	if a.Class() == value.Logical {
		// max and min of a logical array are logical.
		if m, err = value.Convert(m, value.Logical); err != nil {
			return nil, nil, err
		}
	}
	return m, value.New(rd, pos), nil
}

// mathMinMax builds max and min.
func mathMinMax(isMax bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 3); err != nil {
			return nil, err
		}
		if err := c.NArgout(2); err != nil {
			return nil, err
		}
		a, err := mathArr(c, 0)
		if err != nil {
			return nil, err
		}
		if len(c.Args) == 2 {
			b, err := mathArr(c, 1)
			if err != nil {
				return nil, err
			}
			if c.Nargout > 1 {
				return nil, c.Errorf("two output arguments are not supported for two input arrays")
			}
			v, err := mathMinMax2(c, a, b, isMax)
			return mathOne(c, v, err)
		}
		dim := 0
		var outDims []int
		if len(c.Args) == 3 {
			b, err := mathArr(c, 1)
			if err != nil {
				return nil, err
			}
			if b.Numel() != 0 {
				c.Interp.Warn("", "%s: second argument is ignored", c.Name)
			}
			switch d := c.Args[2].(type) {
			case *value.Array:
				if s, e := value.StringValue(d); e == nil && value.IsString(d) {
					if s != "all" {
						return nil, c.Errorf("unrecognized optional argument '%s'", s)
					}
					a = value.Flatten(a).(*value.Array)
					dim = 1
					break
				}
				if d.Numel() > 1 && !d.IsComplex() {
					// VECDIM: reduce over several dimensions at once.
					if a, outDims, err = mathVecDim(c, a, d.Float64s()); err != nil {
						return nil, err
					}
					dim = 1
					break
				}
				if dim, err = mathDimValue(c, c.Args[2]); err != nil {
					return nil, err
				}
			default:
				if dim, err = mathDimValue(c, c.Args[2]); err != nil {
					return nil, err
				}
			}
		}
		m, idx, err := mathMinMaxDim(c, a, dim, isMax)
		if err != nil {
			return nil, mathWrap(c, err)
		}
		if outDims != nil {
			if m, err = value.Reshape(m, outDims...); err != nil {
				return nil, mathWrap(c, err)
			}
			if idx, err = value.Reshape(idx, outDims...); err != nil {
				return nil, mathWrap(c, err)
			}
		}
		if c.Nargout < 2 {
			return one(m), nil
		}
		return []value.Value{m, idx}, nil
	}
}

// mathMinMax2 is the two-array form max(a, b) with broadcasting. NaN is
// ignored unless both elements are NaN; complex values compare by modulus.
func mathMinMax2(c *interp.Call, a, b *value.Array, isMax bool) (value.Value, error) {
	if ka, kb := a.Class(), b.Class(); ka.IsInteger() && kb.IsInteger() && ka != kb {
		// Two different integer classes are compared as doubles.
		// UNVERIFIED: the class of the result (double here).
		a, b = mathToDouble(a), mathToDouble(b)
	}
	if !a.IsComplex() && !b.IsComplex() {
		return value.BroadcastFloat(c.Name, a, b, func(x, y float64) float64 {
			switch {
			case x != x:
				return y
			case y != y:
				return x
			case mathBetter(isMax, y, x):
				return y
			}
			return x
		})
	}
	if a.Class().IsInteger() || b.Class().IsInteger() {
		return nil, c.Errorf("invalid combination of argument types '%s' and '%s'", mathTypeName(a), mathTypeName(b))
	}
	za, zb := a.Complex128s(), b.Complex128s()
	absKeys := func(zs []complex128) []float64 {
		ks := make([]float64, len(zs))
		for i, z := range zs {
			ks[i] = cmplx.Abs(z)
			if cmplx.IsNaN(z) {
				ks[i] = math.NaN()
			}
		}
		return ks
	}
	ka, kb := absKeys(za), absKeys(zb)
	rd, ok := value.Broadcast(a.Dims(), b.Dims(), nil)
	if !ok {
		return nil, c.Errorf("nonconformant arguments (op1 is %s, op2 is %s)", value.DimsString(a.Dims()), value.DimsString(b.Dims()))
	}
	if err := allocN(mathNumel(rd), szComplex); err != nil {
		return nil, err
	}
	out := make([]complex128, mathNumel(rd))
	value.Broadcast(a.Dims(), b.Dims(), func(o, ia, ib int) {
		x, y := ka[ia], kb[ib]
		switch {
		case x != x:
			out[o] = zb[ib]
		case y != y:
			out[o] = za[ia]
		case mathBetter(isMax, y, x),
			x == y && mathBetter(isMax, cmplx.Phase(zb[ib]), cmplx.Phase(za[ia])):
			out[o] = zb[ib]
		default:
			out[o] = za[ia]
		}
	})
	cls := value.Double
	if a.Class() == value.Single || b.Class() == value.Single {
		cls = value.Single
	}
	return mathFromComplex(cls, rd, out), nil
}

// mathCumMinMax builds cummax and cummin ([w, iw] = cummax(x, dim)).
func mathCumMinMax(isMax bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 2); err != nil {
			return nil, err
		}
		if err := c.NArgout(2); err != nil {
			return nil, err
		}
		a, err := mathRealArr(c, 0)
		if err != nil {
			return nil, err
		}
		dim, err := mathOptDim(c, 1)
		if err != nil {
			return nil, err
		}
		xs := a.Float64s()
		d := mathDim0(a.Dims(), dim)
		vals := make([]float64, len(xs))
		pos := make([]float64, len(xs))
		if err := mathVectors(c, a.Dims(), d, func(_ int, ix []int) {
			best := -1
			for j, i := range ix {
				x := xs[i]
				if x == x && (best < 0 || mathBetter(isMax, x, xs[ix[best]])) {
					best = j
				}
				if best < 0 {
					// UNVERIFIED: index reported for leading NaNs.
					vals[i], pos[i] = math.NaN(), 1
				} else {
					vals[i], pos[i] = xs[ix[best]], float64(best+1)
				}
			}
		}); err != nil {
			return nil, err
		}
		w := mathFromFloats(mathKeepClass(a.Class()), a.Dims(), vals)
		if c.Nargout < 2 {
			return one(w), nil
		}
		return []value.Value{w, value.New(append([]int(nil), a.Dims()...), pos)}, nil
	}
}

// biMathRange implements range(x, dim) = max - min.
func biMathRange(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, err := mathRealArr(c, 0)
	if err != nil {
		return nil, err
	}
	dim, err := mathOptDim(c, 1)
	if err != nil {
		return nil, err
	}
	hi, _, err := mathMinMaxDim(c, a, dim, true)
	if err != nil {
		return nil, mathWrap(c, err)
	}
	lo, _, err := mathMinMaxDim(c, a, dim, false)
	if err != nil {
		return nil, mathWrap(c, err)
	}
	return oneErr(c.Interp.Binary(value.OpSub, hi, lo))
}

// biMathNnz implements nnz(a): the number of nonzero elements.
func biMathNnz(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok {
		name := value.TypeName(c.Args[0])
		if name == "cell" {
			name = "cell array" // nnz keeps the long name
		}
		return nil, c.Errorf("wrong type argument '%s'", name)
	}
	n := 0
	for _, z := range a.Complex128s() {
		if z != 0 {
			n++
		}
	}
	return one(num(float64(n))), nil
}

// biMathNonzeros implements nonzeros(a): the nonzero elements as a column.
func biMathNonzeros(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	var pos []int
	for i, z := range a.Complex128s() {
		if z != 0 {
			pos = append(pos, i)
		}
	}
	return oneErr(arrGather(a, pos, []int{len(pos), 1}))
}

// biMathNzmax implements nzmax(a); for a full matrix that is numel(a).
func biMathNzmax(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	return one(num(float64(c.Args[0].Numel()))), nil
}
