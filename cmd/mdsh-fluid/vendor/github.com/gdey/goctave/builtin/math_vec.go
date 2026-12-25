package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathVec) }

func registerMathVec(in *interp.Interp) {
	regM(in, biMathDot, "dot")
	regM(in, biMathCrossProd, "cross")
	regM(in, biMathDiff, "diff")
	regM(in, mathTrapz(false), "trapz")
	regM(in, mathTrapz(true), "cumtrapz")
}

// biMathDot implements dot(x, y, dim): sum(conj(x) .* y) along dim.
func biMathDot(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	y, err := mathArr(c, 1)
	if err != nil {
		return nil, err
	}
	if !x.Class().IsNumeric() || !y.Class().IsNumeric() {
		return nil, c.Errorf("X and Y must be numeric")
	}
	dim, err := mathOptDim(c, 2)
	if err != nil {
		return nil, err
	}
	if dim == 0 && !(mathIsVec(x.Dims()) && mathIsVec(y.Dims())) {
		dim = value.DefaultDim(x.Dims())
	}
	var xv, yv value.Value = x, y
	if dim == 0 && mathIsVec(x.Dims()) && mathIsVec(y.Dims()) {
		if x.Numel() != y.Numel() {
			return nil, c.Errorf("sizes of X and Y must match")
		}
		xv, yv, dim = value.Flatten(x), value.Flatten(y), 1
	} else if !mathSameDims(x.Dims(), y.Dims()) {
		return nil, c.Errorf("sizes of X and Y must match")
	}
	cx, err := value.Conj(xv)
	if err != nil {
		return nil, mathWrap(c, err)
	}
	p, err := c.Interp.Binary(value.OpElMul, cx, yv)
	if err != nil {
		return nil, err
	}
	pa, ok := p.(*value.Array)
	if !ok {
		return nil, mathTypeErr(c, p)
	}
	v, err := mathSumProd(pa, dim, false, false, "")
	return mathOne(c, v, err)
}

// biMathCrossProd implements cross(x, y, dim) for 3-element vectors and
// for arrays with a dimension of length 3.
func biMathCrossProd(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	y, err := mathArr(c, 1)
	if err != nil {
		return nil, err
	}
	dim, err := mathOptDim(c, 2)
	if err != nil {
		return nil, err
	}
	dims := x.Dims()
	if dim == 0 && mathIsVec(x.Dims()) && mathIsVec(y.Dims()) {
		if x.Numel() != 3 || y.Numel() != 3 {
			return nil, c.Errorf("must have at least one dimension with 3 elements")
		}
		if !mathSameDims(x.Dims(), y.Dims()) {
			// The result takes the orientation of X. Octave's cross.m
			// raises the warning from its own frame.
			if x.Dims()[0] == 1 {
				c.Interp.Warn("Octave:array-as-vector", "cross: cross product of row by column produces row output")
			} else {
				// UNVERIFIED: text and source line of the column-by-row case.
				c.Interp.Warn("Octave:array-as-vector", "cross: cross product of column by row produces column output")
			}
		}
	} else if !mathSameDims(x.Dims(), y.Dims()) {
		return nil, c.Errorf("X and Y must have the same dimensions")
	}
	d := dim - 1
	if dim == 0 {
		d = -1
		for i, n := range dims {
			if n == 3 {
				d = i
				break
			}
		}
		if d < 0 {
			return nil, c.Errorf("must have at least one dimension with 3 elements")
		}
	} else if d >= len(dims) || dims[d] != 3 {
		return nil, c.Errorf("dimension DIM must have 3 elements")
	}
	xs, ys := x.Complex128s(), y.Complex128s()
	out := make([]complex128, len(xs))
	if err := mathVectors(c, dims, d, func(_ int, ix []int) {
		a, b := [3]complex128{xs[ix[0]], xs[ix[1]], xs[ix[2]]}, [3]complex128{ys[ix[0]], ys[ix[1]], ys[ix[2]]}
		out[ix[0]] = a[1]*b[2] - a[2]*b[1]
		out[ix[1]] = a[2]*b[0] - a[0]*b[2]
		out[ix[2]] = a[0]*b[1] - a[1]*b[0]
	}); err != nil {
		return nil, err
	}
	cls := mathKeepClass(x.Class())
	if !cls.IsInteger() {
		cls = mathKeepClass(y.Class())
		if x.Class() == value.Single {
			cls = value.Single
		}
	}
	return one(mathFromComplex(cls, dims, out)), nil
}

// biMathDiff implements diff(x, k, dim).
func biMathDiff(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char {
		return nil, c.Errorf("X must be numeric or logical")
	}
	k := 1
	if len(c.Args) >= 2 {
		ka, ok := c.Args[1].(*value.Array)
		switch {
		case ok && ka.Numel() == 0:
		case !ok || ka.Numel() != 1 || ka.IsComplex() || !mathIsInt(ka.Float(0)):
			return nil, c.Errorf("order K must be a scalar integer")
		case ka.Float(0) < 0:
			return nil, c.Errorf("order K must be non-negative")
		default:
			k = int(ka.Float(0))
		}
	}
	dim, err := mathOptDim(c, 2)
	if err != nil {
		return nil, err
	}
	cls := mathKeepClass(a.Class())
	if !a.Class().IsNumeric() {
		a = mathToDouble(a)
	}
	finish := func(v value.Value, err error) ([]value.Value, error) {
		if err != nil {
			return nil, mathWrap(c, err)
		}
		if cls.IsInteger() {
			return oneErr(value.Convert(v, cls))
		}
		return one(v), nil
	}
	if dim != 0 {
		return finish(mathDiffN(a, k, dim, cls))
	}
	dims := a.Dims()
	d := value.DefaultDim(dims) - 1
	if dims[d] > k {
		return finish(mathDiffN(a, k, d+1, cls))
	}
	if dims[d] == 1 {
		return one(mathFromFloats(cls, []int{0, 0}, nil)), nil
	}
	// The order reaches the length of the default dimension: Octave
	// (observed in 11.x) then takes, for each following dimension in
	// turn, as many differences OF THE ORIGINAL ARRAY as that dimension
	// allows, and the last such result is the answer.
	var v value.Value = a
	for k > 0 {
		switch {
		case d == len(dims):
			v, err = mathDiffN(a, k, d, cls)
			k = 0
		case dims[d] == 1:
			d++
			continue
		default:
			v, err = mathDiffN(a, dims[d]-1, d+1, cls)
			k -= dims[d] - 1
			d++
		}
		if err != nil {
			return nil, mathWrap(c, err)
		}
	}
	return finish(v, nil)
}

// mathDiffN takes order successive differences of a along the 1-based
// dimension dim; an order <= 0 returns a unchanged and an order beyond
// the length gives length 0.
func mathDiffN(a *value.Array, order, dim int, cls value.Class) (value.Value, error) {
	clamp := mathClamp(cls)
	outLen := func(n int) int { return max(n-1, 0) }
	var v value.Value = a
	var err error
	for ; order > 0; order-- {
		cur := v.(*value.Array)
		if dim <= len(cur.Dims()) && cur.Dims()[dim-1] == 0 {
			break
		}
		if cur.IsComplex() {
			v, err = value.ApplyDimComplex(cur, dim, outLen, func(in, out []complex128) {
				for i := range out {
					out[i] = in[i+1] - in[i]
				}
			})
		} else {
			v, err = value.ApplyDim(cur, dim, outLen, func(in, out []float64) {
				for i := range out {
					out[i] = clamp(in[i+1] - in[i])
				}
			})
		}
		if err != nil {
			return nil, err
		}
	}
	return v, nil
}

// mathTrapz builds trapz and cumtrapz: (cumulative) trapezoidal
// integration of y along dim with unit spacing or abscissae x.
func mathTrapz(cum bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 3); err != nil {
			return nil, err
		}
		var x, y *value.Array
		var err error
		dim := 0
		switch len(c.Args) {
		case 1:
			y, err = mathArr(c, 0)
		case 2:
			// trapz(x, y), or trapz(y, dim) when the second argument is a
			// scalar and the first is not.
			// UNVERIFIED: how Octave tells the two forms apart.
			if c.Args[1].Numel() == 1 && c.Args[0].Numel() != 1 {
				if y, err = mathArr(c, 0); err == nil {
					dim, err = mathDimValue(c, c.Args[1])
				}
			} else if x, err = mathArr(c, 0); err == nil {
				y, err = mathArr(c, 1)
			}
		default:
			if x, err = mathArr(c, 0); err == nil {
				if y, err = mathArr(c, 1); err == nil {
					dim, err = mathOptDim(c, 2)
				}
			}
		}
		if err != nil {
			return nil, err
		}
		if x != nil && x.Numel() == 0 && !mathSameDims(x.Dims(), y.Dims()) {
			x = nil
		}
		if x != nil && x.IsComplex() {
			return nil, c.Errorf("X must be real")
		}
		d := mathDim0(y.Dims(), dim)
		n := 1
		if d < len(y.Dims()) {
			n = y.Dims()[d]
		}
		var xs []float64
		perVec := false
		if x != nil {
			xs = x.Float64s()
			switch {
			case mathSameDims(x.Dims(), y.Dims()):
				perVec = true
			case mathIsVec(x.Dims()) && len(xs) == n:
			default:
				return nil, c.Errorf("length of X and length of Y along DIM must match")
			}
		}
		ys := y.Complex128s()
		m := 1
		if cum {
			m = n
		}
		rd := mathWithDim(y.Dims(), d, m)
		if err := allocN(mathNumel(rd), szComplex); err != nil {
			return nil, err
		}
		out := make([]complex128, mathNumel(rd))
		if err := mathVectors(c, y.Dims(), d, func(k int, ix []int) {
			var acc complex128
			for i := range ix {
				if i > 0 {
					h := 1.0
					switch {
					case perVec:
						h = xs[ix[i]] - xs[ix[i-1]]
					case xs != nil:
						h = xs[i] - xs[i-1]
					}
					acc += complex(h/2, 0) * (ys[ix[i]] + ys[ix[i-1]])
				}
				if cum {
					out[ix[i]] = acc
				}
			}
			if !cum {
				out[k] = acc
			}
		}); err != nil {
			return nil, err
		}
		cls := mathFloatClass(y.Class())
		if x != nil && x.Class() == value.Single {
			cls = value.Single
		}
		for i, z := range out { // complex arithmetic turns Inf*0 into NaN parts
			if math.IsNaN(imag(z)) && !y.IsComplex() {
				out[i] = complex(real(z), 0)
			}
		}
		return one(mathFromComplex(cls, rd, out)), nil
	}
}
