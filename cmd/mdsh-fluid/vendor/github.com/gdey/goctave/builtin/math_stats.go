package builtin

import (
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathStats) }

func registerMathStats(in *interp.Interp) {
	regM(in, biMathMean, "mean")
	regM(in, biMathMedian, "median")
	regM(in, biMathMode, "mode")
	regM(in, mathVarBuiltin(false), "var")
	regM(in, mathVarBuiltin(true), "std")
	regM(in, biMathMeansq, "meansq")
	regM(in, biMathCenter, "center")
	regM(in, biMathCov, "cov")
	regM(in, biMathCorr, "corr")
	regM(in, biMathCorrcoef, "corrcoef")
}

// mathMean computes the mean of a along dim (1-based, 0: default). kind is
// 'a' (arithmetic), 'g' (geometric) or 'h' (harmonic). Integer, logical
// and char input gives double.
func mathMean(a *value.Array, dim int, kind byte) (value.Value, error) {
	a = mathScalarEmpty(mathToDouble(a), dim)
	if a.IsComplex() {
		return value.ReduceDimComplex(a, dim, func(zs []complex128) complex128 {
			var s complex128
			for _, z := range zs {
				s += z
			}
			if len(zs) == 0 {
				return complex(math.NaN(), 0)
			}
			return s / complex(float64(len(zs)), 0)
		})
	}
	return value.ReduceDim(a, dim, func(xs []float64) float64 {
		n := float64(len(xs))
		s := 0.0
		switch kind {
		case 'g':
			for _, x := range xs {
				s += math.Log(x)
			}
			return math.Exp(s / n)
		case 'h':
			for _, x := range xs {
				s += 1 / x
			}
			return n / s
		}
		for _, x := range xs {
			s += x
		}
		return s / n
	})
}

func biMathMean(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) < 1 {
		return nil, c.InvalidCall()
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char {
		return nil, c.Errorf("X must be a numeric or logical array")
	}
	in := a.Class()
	dim, native, omitNaN := 0, false, false
	var outDims []int
	var err error
	seenDim := false
	for _, arg := range c.Args[1:] {
		if value.IsString(arg) {
			s, _ := value.StringValue(arg)
			switch strings.ToLower(s) {
			case "all":
				a, dim = value.Flatten(a).(*value.Array), 1
			case "double", "default", "includenan":
			case "native":
				native = true
			case "omitnan":
				omitNaN = true
			default:
				return nil, c.InvalidCall()
			}
			continue
		}
		d, ok := arg.(*value.Array)
		if !ok || seenDim {
			return nil, c.InvalidCall()
		}
		seenDim = true
		if d.Numel() > 1 && !d.IsComplex() {
			if a, outDims, err = mathVecDim(c, a, d.Float64s()); err != nil {
				return nil, err
			}
			dim = 1
			continue
		}
		x := d.Float(0)
		if d.Numel() != 1 || d.IsComplex() || x < 1 || x != math.Trunc(x) {
			return nil, c.Errorf("DIM must be a positive integer scalar or vector")
		}
		dim = int(x)
	}
	if omitNaN && !a.IsComplex() {
		v, err := value.ReduceDim(mathScalarEmpty(mathToDouble(a), dim), dim, func(xs []float64) float64 {
			s, n := 0.0, 0
			for _, x := range xs {
				if x == x {
					s += x
					n++
				}
			}
			return s / float64(n)
		})
		return mathOne(c, v, err)
	}
	v, err := mathMean(a, dim, 'a')
	if err != nil {
		return nil, mathWrap(c, err)
	}
	if outDims != nil {
		if v, err = value.Reshape(v, outDims...); err != nil {
			return nil, mathWrap(c, err)
		}
	}
	if in == value.Single || (native && (in.IsInteger() || in == value.Logical)) {
		v, err = value.Convert(v, in)
	}
	return mathOne(c, v, err)
}

// mathMedianOf returns the median of xs (which it sorts); NaN when xs is
// empty or contains NaN.
func mathMedianOf(xs []float64, poll func() error) (float64, error) {
	n := len(xs)
	if n == 0 {
		return math.NaN(), nil
	}
	for _, x := range xs {
		if x != x {
			return math.NaN(), nil
		}
	}
	if err := sortFloatsPoll(xs, false, poll); err != nil {
		return 0, err
	}
	if n%2 == 1 {
		return xs[n/2], nil
	}
	lo, hi := xs[n/2-1], xs[n/2]
	if math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return lo + hi, nil
	}
	return lo + (hi-lo)/2, nil
}

func biMathMedian(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char {
		return nil, c.Errorf("X must be either numeric or logical")
	}
	if a.IsComplex() {
		return nil, mathTypeErr(c, a)
	}
	in := a.Class()
	dim := 0
	if len(c.Args) == 2 {
		if s, e := value.StringValue(c.Args[1]); e == nil && value.IsString(c.Args[1]) && s == "all" {
			a, dim = value.Flatten(a).(*value.Array), 1
		} else {
			var err error
			if dim, err = mathOptDim(c, 1); err != nil {
				return nil, err
			}
		}
	}
	a = mathScalarEmpty(mathToDouble(a), dim)
	var sortErr error
	v, err := value.ReduceDim(a, dim, func(xs []float64) float64 {
		if sortErr != nil {
			return 0
		}
		var m float64
		m, sortErr = mathMedianOf(append([]float64(nil), xs...), c.Poll)
		return m
	})
	if sortErr != nil {
		return nil, sortErr
	}
	if err == nil && (in.IsInteger() || in == value.Single) {
		// The median keeps an integer or single class.
		v, err = value.Convert(v, in)
	}
	return mathOne(c, v, err)
}

// biMathMode implements [m, f, c] = mode(x, dim): the most frequent value
// (the smallest on ties), its count, and a cell of all tied values.
func biMathMode(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !a.Class().IsNumeric() {
		return nil, c.Errorf("X must be a numeric array")
	}
	if a.IsComplex() {
		return nil, mathTypeErr(c, a)
	}
	dim, err := mathOptDim(c, 1)
	if err != nil {
		return nil, err
	}
	a = mathScalarEmpty(a, dim)
	xs := a.Float64s()
	d := mathDim0(a.Dims(), dim)
	rd := mathWithDim(a.Dims(), d, 1)
	total := mathNumel(rd)
	if err := allocN(total, 4*szFloat); err != nil {
		return nil, err
	}
	ms, fs := make([]float64, total), make([]float64, total)
	cells := make([]value.Value, total)
	cls := mathKeepClass(a.Class())
	var buf []float64
	var modeErr error
	if err := mathVectors(c, a.Dims(), d, func(k int, ix []int) {
		buf = buf[:0]
		for _, i := range ix {
			if xs[i] == xs[i] {
				buf = append(buf, xs[i])
			}
		}
		if modeErr == nil {
			modeErr = sortFloatsPoll(buf, false, c.Poll)
		}
		best, ties := 0, []float64(nil)
		for i := 0; i < len(buf); {
			j := i
			for j < len(buf) && buf[j] == buf[i] {
				j++
			}
			switch {
			case j-i > best:
				best, ties = j-i, []float64{buf[i]}
			case j-i == best:
				ties = append(ties, buf[i])
			}
			i = j
		}
		if best == 0 {
			ms[k] = math.NaN()
			ties = []float64{math.NaN()}
		} else {
			ms[k] = ties[0]
		}
		fs[k] = float64(best)
		cells[k] = mathFromFloats(cls, []int{len(ties), 1}, ties)
	}); err != nil {
		return nil, err
	}
	if modeErr != nil {
		return nil, modeErr
	}
	if total > 0 && cells[0] == nil { // no vectors were visited (empty slices)
		for k := range cells {
			ms[k] = math.NaN()
			cells[k] = value.New([]int{1, 1}, []float64{math.NaN()})
		}
	}
	out := []value.Value{mathFromFloats(cls, rd, ms)}
	if c.Nargout >= 2 {
		out = append(out, value.New(append([]int(nil), rd...), fs))
	}
	if c.Nargout >= 3 {
		out = append(out, value.CellFrom(append([]int(nil), rd...), cells))
	}
	return out, nil
}

// mathVar computes the variance of a along dim with normalisation opt (0:
// N-1, 1: N).
func mathVar(a *value.Array, opt float64, dim int, sqrt bool) (value.Value, error) {
	a = mathScalarEmpty(mathToDouble(a), dim)
	finish := func(ss float64, n int) float64 {
		switch {
		case n == 0:
			return math.NaN()
		case n == 1:
			if ss != ss || math.IsInf(ss, 0) {
				return math.NaN()
			}
			return 0
		}
		den := float64(n - 1)
		if opt == 1 {
			den = float64(n)
		}
		if sqrt {
			return math.Sqrt(ss / den)
		}
		return ss / den
	}
	if a.IsComplex() {
		v, err := value.ReduceDimComplex(a, dim, func(zs []complex128) complex128 {
			var m complex128
			for _, z := range zs {
				m += z
			}
			m /= complex(float64(max(len(zs), 1)), 0)
			ss := 0.0
			for _, z := range zs {
				dz := z - m
				ss += real(dz)*real(dz) + imag(dz)*imag(dz)
			}
			return complex(finish(ss, len(zs)), 0)
		})
		return v, err
	}
	return value.ReduceDim(a, dim, func(xs []float64) float64 {
		m := 0.0
		for _, x := range xs {
			m += x
		}
		m /= float64(max(len(xs), 1))
		ss := 0.0
		for _, x := range xs {
			ss += (x - m) * (x - m)
		}
		return finish(ss, len(xs))
	})
}

// mathVarBuiltin builds var(x, opt, dim) and std(x, opt, dim).
func mathVarBuiltin(sqrt bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 3); err != nil {
			return nil, err
		}
		a, ok := c.Args[0].(*value.Array)
		if !ok || !a.Class().IsFloat() {
			// std is a thin wrapper around var in Octave, hence the name.
			return nil, &interp.Error{Message: "var: X must be a floating point numeric vector or matrix"}
		}
		opt := 0.0
		var weights []float64
		if len(c.Args) >= 2 {
			o, ok := c.Args[1].(*value.Array)
			switch {
			case !ok || o.IsComplex() || value.IsString(o):
				return nil, c.Errorf("normalization scalar must be either 0 or 1")
			case o.Numel() == 0:
			case o.Numel() == 1 && (o.Float(0) == 0 || o.Float(0) == 1):
				opt = o.Float(0)
			case o.Numel() == 1:
				return nil, c.Errorf("normalization scalar must be either 0 or 1")
			default:
				weights = o.Float64s()
				for _, w := range weights {
					if w < 0 {
						return nil, c.Errorf("weights must not contain any negative values")
					}
				}
			}
		}
		dim, err := mathOptDim(c, 2)
		if err != nil {
			return nil, err
		}
		if a.Numel() == 0 && dim == 0 {
			// An empty input without DIM gives a NaN scalar.
			return one(mathFromFloats(mathFloatClass(a.Class()), []int{1, 1}, []float64{math.NaN()})), nil
		}
		if weights != nil {
			v, err := mathWeightedVar(c, a, weights, dim, sqrt)
			return mathOne(c, v, err)
		}
		v, err := mathVar(a, opt, dim, sqrt)
		return mathOne(c, v, err)
	}
}

// mathWeightedVar is var(x, w, dim) with a weight vector: the weights are
// normalised to sum to one and the variance is taken about the weighted
// mean.
func mathWeightedVar(c *interp.Call, a *value.Array, w []float64, dim int, sqrt bool) (value.Value, error) {
	if a.IsComplex() {
		return nil, c.Errorf("weight vectors are not supported for complex input")
	}
	d := mathDim0(a.Dims(), dim)
	n := 1
	if d < len(a.Dims()) {
		n = a.Dims()[d]
	}
	if len(w) != n {
		return nil, c.Errorf("weight vector element count does not match X")
	}
	sw := 0.0
	for _, x := range w {
		sw += x
	}
	return value.ReduceDim(a, d+1, func(xs []float64) float64 {
		m := 0.0
		for i, x := range xs {
			m += w[i] / sw * x
		}
		ss := 0.0
		for i, x := range xs {
			ss += w[i] / sw * (x - m) * (x - m)
		}
		if sqrt {
			return math.Sqrt(ss)
		}
		return ss
	})
}

func biMathMeansq(c *interp.Call) ([]value.Value, error) {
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
	sq, err := mathAbsSq(mathToDouble(a))
	if err != nil {
		return nil, mathWrap(c, err)
	}
	v, err := mathMean(sq, dim, 'a')
	return mathOne(c, v, err)
}

func biMathCenter(c *interp.Call) ([]value.Value, error) {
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
	a = mathToDouble(a)
	if a.Numel() == 0 {
		return one(a), nil
	}
	m, err := mathMean(a, dim, 'a')
	if err != nil {
		return nil, mathWrap(c, err)
	}
	return oneErr(c.Interp.Binary(value.OpSub, a, m))
}

// mathObs is a real observation matrix: n observations (rows) of p
// variables (columns), column-major.
type mathObs struct {
	n, p int
	data []float64
}

// mathObsOf views a as an observation matrix; a vector is one variable.
func mathObsOf(c *interp.Call, a *value.Array) (mathObs, error) {
	if a.IsComplex() || len(a.Dims()) > 2 {
		return mathObs{}, c.Errorf("X and Y must be real 2-D matrices")
	}
	d := a.Dims()
	if d[0] == 1 {
		return mathObs{d[1], 1, a.Float64s()}, nil
	}
	return mathObs{d[0], d[1], a.Float64s()}, nil
}

// mathObsPair is the two-variable matrix [x(:), y(:)].
func mathObsPair(c *interp.Call, x, y *value.Array) (mathObs, error) {
	if x.IsComplex() || y.IsComplex() {
		return mathObs{}, c.Errorf("X and Y must be real")
	}
	if x.Numel() != y.Numel() {
		return mathObs{}, c.Errorf("X and Y must have the same number of observations")
	}
	data := append(append([]float64(nil), x.Float64s()...), y.Float64s()...)
	return mathObs{x.Numel(), 2, data}, nil
}

// mathCross returns the p x q matrix of covariances between the columns
// of x and y (opt 0: N-1 normalisation, 1: N).
func mathCross(c *interp.Call, x, y mathObs, opt float64) ([]float64, error) {
	n := x.n
	den := float64(n - 1)
	if opt == 1 || n == 1 {
		den = float64(n)
	}
	mean := func(col []float64) float64 {
		s := 0.0
		for _, v := range col {
			s += v
		}
		return s / float64(len(col))
	}
	if err := allocN(mulInt(x.p, y.p), szFloat); err != nil {
		return nil, err
	}
	out := make([]float64, x.p*y.p)
	tk := ticker{c: c}
	for j := 0; j < y.p; j++ {
		yc := y.data[j*n : (j+1)*n]
		my := mean(yc)
		for i := 0; i < x.p; i++ {
			if err := tk.add(2*n + 1); err != nil {
				return nil, err
			}
			xc := x.data[i*n : (i+1)*n]
			mx := mean(xc)
			s := 0.0
			for k := range xc {
				s += (xc[k] - mx) * (yc[k] - my)
			}
			out[j*x.p+i] = s / den
		}
	}
	return out, nil
}

func mathResultClass(as ...*value.Array) value.Class {
	for _, a := range as {
		if a.Class() == value.Single {
			return value.Single
		}
	}
	return value.Double
}

// biMathCov implements cov(x), cov(x, opt), cov(x, y) and cov(x, y, opt).
// Following current Octave, cov(x, y) treats x and y as two variables and
// returns their 2x2 covariance matrix.
func biMathCov(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	var y *value.Array
	opt := 0.0
	args := c.Args[1:]
	if len(args) == 2 || (len(args) == 1 && !(args[0].Numel() == 1 && x.Numel() != 1)) {
		if y, err = mathArr(c, 1); err != nil {
			return nil, err
		}
		args = args[1:]
	}
	if len(args) == 1 {
		o, ok := args[0].(*value.Array)
		if !ok || o.Numel() != 1 || (o.Float(0) != 0 && o.Float(0) != 1) {
			return nil, c.Errorf("normalization paramter OPT must be 0 or 1")
		}
		opt = o.Float(0)
	}
	var obs mathObs
	if y != nil {
		obs, err = mathObsPair(c, x, y)
	} else {
		obs, err = mathObsOf(c, x)
	}
	if err != nil {
		return nil, err
	}
	if obs.n == 0 {
		return one(mathFromFloats(value.Double, []int{1, 1}, []float64{math.NaN()})), nil
	}
	cls := mathResultClass(x)
	cv, err := mathCross(c, obs, obs, opt)
	if err != nil {
		return nil, err
	}
	return one(mathFromFloats(cls, []int{obs.p, obs.p}, cv)), nil
}

// mathCorrMat normalises a covariance matrix between x and y columns into
// correlation coefficients.
func mathCorrMat(c *interp.Call, x, y mathObs) ([]float64, error) {
	cv, err := mathCross(c, x, y, 0)
	if err != nil {
		return nil, err
	}
	sx, sy := make([]float64, x.p), make([]float64, y.p)
	for i := range sx {
		col := mathObs{x.n, 1, x.data[i*x.n : (i+1)*x.n]}
		v, err := mathCross(c, col, col, 0)
		if err != nil {
			return nil, err
		}
		sx[i] = math.Sqrt(v[0])
	}
	for j := range sy {
		col := mathObs{y.n, 1, y.data[j*y.n : (j+1)*y.n]}
		v, err := mathCross(c, col, col, 0)
		if err != nil {
			return nil, err
		}
		sy[j] = math.Sqrt(v[0])
	}
	for j := 0; j < y.p; j++ {
		for i := 0; i < x.p; i++ {
			r := cv[j*x.p+i] / (sx[i] * sy[j])
			if x.n < 2 {
				r = math.NaN()
			}
			cv[j*x.p+i] = math.Max(-1, math.Min(1, r))
			if r != r {
				cv[j*x.p+i] = r
			}
		}
	}
	return cv, nil
}

// biMathCorr implements corr(x) and corr(x, y): correlation coefficients
// between the columns of x and of y.
func biMathCorr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	xo, err := mathObsOf(c, x)
	if err != nil {
		return nil, err
	}
	yo, cls := xo, mathResultClass(x)
	if len(c.Args) == 2 {
		y, err := mathArr(c, 1)
		if err != nil {
			return nil, err
		}
		if yo, err = mathObsOf(c, y); err != nil {
			return nil, err
		}
		if yo.n != xo.n {
			return nil, c.Errorf("X and Y must have the same number of observations")
		}
		cls = mathResultClass(x, y)
	}
	r, err := mathCorrMat(c, xo, yo)
	if err != nil {
		return nil, err
	}
	return one(mathFromFloats(cls, []int{xo.p, yo.p}, r)), nil
}

// biMathCorrcoef implements corrcoef(x) (columns are variables) and
// corrcoef(x, y) (two variables, 2x2 result).
func biMathCorrcoef(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	x, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	var obs mathObs
	cls := mathResultClass(x)
	if len(c.Args) == 2 {
		y, err := mathArr(c, 1)
		if err != nil {
			return nil, err
		}
		if obs, err = mathObsPair(c, x, y); err != nil {
			return nil, err
		}
		cls = mathResultClass(x, y)
	} else if obs, err = mathObsOf(c, x); err != nil {
		return nil, err
	}
	r, err := mathCorrMat(c, obs, obs)
	if err != nil {
		return nil, err
	}
	for i := 0; i < obs.p; i++ {
		if r[i*obs.p+i] == r[i*obs.p+i] {
			r[i*obs.p+i] = 1
		}
	}
	return one(mathFromFloats(cls, []int{obs.p, obs.p}, r)), nil
}
