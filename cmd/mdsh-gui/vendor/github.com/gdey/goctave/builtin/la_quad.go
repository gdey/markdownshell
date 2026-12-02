package builtin

import (
	"math"
	"slices"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Numerical integration: quad, quadv, quadgk, integral. All four share one
// globally adaptive Gauss-Kronrod (7, 15) integrator.

func registerLaQuad(in *interp.Interp) {
	regM(in, laQuad, "quad")
	regM(in, laQuadv, "quadv")
	regM(in, laQuadgk, "quadgk", "integral")
}

// Nodes and weights of the 15-point Kronrod rule on [-1, 1] (positive
// half, the last entry is the centre) and of the embedded 7-point Gauss
// rule, which uses the odd-indexed Kronrod nodes.
var (
	laGKNodes = [8]float64{
		0.991455371120812639206854697526329,
		0.949107912342758524526189684047851,
		0.864864423359769072789712788640926,
		0.741531185599394439863864773280788,
		0.586087235467691130294144838258730,
		0.405845151377397166906606412076961,
		0.207784955007898467600689403773245,
		0,
	}
	laGKWeights = [8]float64{
		0.022935322010529224963732008058970,
		0.063092092629978553290700663189204,
		0.104790010322250183839876322541518,
		0.140653259715525918745189590510238,
		0.169004726639267902826583426598550,
		0.190350578064785409913256402421014,
		0.204432940075298892414161999234649,
		0.209482141084727828012999174891714,
	}
	laGaussWeights = [4]float64{
		0.129484966168869693270611432679082,
		0.279705391489276667901467771423780,
		0.381830050505118944950369775488975,
		0.417959183673469387755102040816327,
	}
)

// laQuadSpec describes one integration job.
type laQuadSpec struct {
	f          value.Value
	extra      []value.Value // extra arguments passed to f after x
	a, b       float64
	absTol     float64
	relTol     float64
	vectorized bool      // call f with a row vector of nodes
	waypoints  []float64 // interior break points (finite intervals only)
	maxIvals   int
}

// laQuadResult is what the integrator returns.
type laQuadResult struct {
	q       []float64
	shape   value.Value // a sample value of f, giving the shape of q
	err     float64
	nfev    int
	limited bool // the interval limit was reached before convergence
}

type laQuadIval struct {
	lo, hi float64
	q      []float64
	err    float64
}

// laIntegrate runs the adaptive Gauss-Kronrod quadrature described by
// spec. Infinite limits are mapped to a finite interval.
func laIntegrate(c *interp.Call, spec *laQuadSpec) (*laQuadResult, error) {
	res := &laQuadResult{}
	a, b := spec.a, spec.b
	if math.IsNaN(a) || math.IsNaN(b) {
		res.q = []float64{math.NaN()}
		return res, nil
	}
	sign := 1.0
	if a > b {
		a, b = b, a
		sign = -1
	}
	// Change of variable x = g(t), with weight g'(t).
	g := func(t float64) (x, w float64) { return t, 1 }
	lo, hi := a, b
	switch {
	case math.IsInf(a, -1) && math.IsInf(b, 1):
		g = func(t float64) (float64, float64) {
			d := 1 - t*t
			return t / d, (1 + t*t) / (d * d)
		}
		lo, hi = -1, 1
	case math.IsInf(b, 1) && !math.IsInf(a, 0):
		g = func(t float64) (float64, float64) {
			d := 1 - t
			return a + t/d, 1 / (d * d)
		}
		lo, hi = 0, 1
	case math.IsInf(a, -1) && !math.IsInf(b, 0):
		g = func(t float64) (float64, float64) {
			d := 1 - t
			return b - t/d, 1 / (d * d)
		}
		lo, hi = 0, 1
	case math.IsInf(a, 0) || math.IsInf(b, 0): // both limits the same infinity
		res.q = []float64{0}
		return res, nil
	default:
		if len(spec.waypoints) == 0 && a != b {
			// Finite interval: x = (b-a)/4 * t*(3 - t^2) + (a+b)/2 weakens
			// integrable singularities at the end points.
			q, m := 0.25*(b-a), 0.5*(a+b)
			g = func(t float64) (float64, float64) {
				return q*t*(3-t*t) + m, 3 * q * (1 - t*t)
			}
			lo, hi = -1, 1
		}
	}
	infinite := lo != a || hi != b

	// evalNodes returns f at the given points (scaled by the weight of the
	// change of variable), one slice per point.
	vectorized := spec.vectorized
	width := -1
	evalNodes := func(ts []float64) ([][]float64, error) {
		xs := make([]float64, len(ts))
		ws := make([]float64, len(ts))
		for i, t := range ts {
			xs[i], ws[i] = g(t)
		}
		out := make([][]float64, len(ts))
		if vectorized {
			args := append([]value.Value{laRowF(slices.Clone(xs))}, spec.extra...)
			ys, err := laCallFloats(c, spec.f, args...)
			if err != nil {
				return nil, err
			}
			res.nfev++
			if len(ys) == len(xs) {
				for i, y := range ys {
					out[i] = []float64{y * ws[i]}
				}
				if res.shape == nil {
					res.shape = num(0)
				}
				width = 1
				return out, nil
			}
			vectorized = false // not a vectorised integrand: evaluate pointwise
		}
		for i, x := range xs {
			args := append([]value.Value{num(x)}, spec.extra...)
			v, err := laCall(c, spec.f, args...)
			if err != nil {
				return nil, err
			}
			res.nfev++
			arr, ok := v.(*value.Array)
			if !ok {
				return nil, c.Errorf("integrand must return a numeric value")
			}
			if arr.IsComplex() {
				return nil, c.Errorf("complex integrands are not implemented yet")
			}
			ys := arr.Float64s()
			if width < 0 {
				width = len(ys)
				res.shape = v
			} else if len(ys) != width {
				return nil, c.Errorf("integrand must return values of a constant size")
			}
			row := make([]float64, width)
			for k, y := range ys {
				row[k] = y * ws[i]
			}
			out[i] = row
		}
		return out, nil
	}
	rule := func(lo, hi float64) (*laQuadIval, error) {
		mid, half := 0.5*(lo+hi), 0.5*(hi-lo)
		var ts [15]float64
		for i := 0; i < 7; i++ {
			ts[i] = mid - half*laGKNodes[i]
			ts[14-i] = mid + half*laGKNodes[i]
		}
		ts[7] = mid
		fs, err := evalNodes(ts[:])
		if err != nil {
			return nil, err
		}
		iv := &laQuadIval{lo: lo, hi: hi, q: make([]float64, width)}
		for k := 0; k < width; k++ {
			kron, gauss := 0.0, 0.0
			for i := 0; i < 15; i++ {
				j := min(i, 14-i)
				kron += laGKWeights[j] * fs[i][k]
				if j%2 == 1 {
					gauss += laGaussWeights[j/2] * fs[i][k]
				}
			}
			iv.q[k] = kron * half
			e := math.Abs(kron-gauss) * half
			if math.IsNaN(e) {
				e = math.Inf(1)
			}
			iv.err = math.Max(iv.err, e)
		}
		return iv, nil
	}

	// Initial subdivision: the break points, each piece cut in ten.
	breaks := []float64{lo}
	if !infinite {
		for _, w := range spec.waypoints {
			if w > lo && w < hi {
				breaks = append(breaks, w)
			}
		}
		slices.Sort(breaks)
	}
	breaks = append(breaks, hi)
	var ivals []*laQuadIval
	total := hi - lo
	if total == 0 {
		res.q = []float64{0}
		return res, nil
	}
	for i := 0; i+1 < len(breaks); i++ {
		const pieces = 10
		for k := 0; k < pieces; k++ {
			l := breaks[i] + (breaks[i+1]-breaks[i])*float64(k)/pieces
			h := breaks[i] + (breaks[i+1]-breaks[i])*float64(k+1)/pieces
			if k == pieces-1 {
				h = breaks[i+1]
			}
			if h <= l {
				continue
			}
			iv, err := rule(l, h)
			if err != nil {
				return nil, err
			}
			ivals = append(ivals, iv)
		}
	}
	maxIvals := spec.maxIvals
	if maxIvals <= 0 {
		maxIvals = 650
	}
	q := make([]float64, width)
	for {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		for k := range q {
			q[k] = 0
		}
		errSum, qmax, bad := 0.0, 0.0, false
		for _, iv := range ivals {
			for k, v := range iv.q {
				q[k] += v
			}
			errSum += iv.err
		}
		for _, v := range q {
			if math.IsNaN(v) {
				bad = true
			}
			qmax = math.Max(qmax, math.Abs(v))
		}
		res.err = errSum
		tol := math.Max(spec.absTol, spec.relTol*qmax)
		if bad || errSum <= tol || math.IsInf(qmax, 0) {
			break
		}
		// Split every interval carrying more than its share of the error.
		var next []*laQuadIval
		split := false
		for _, iv := range ivals {
			w := iv.hi - iv.lo
			mid := 0.5 * (iv.lo + iv.hi)
			tooSmall := w <= 100*linalg.Eps*math.Max(math.Abs(iv.lo), math.Abs(iv.hi)) || mid <= iv.lo || mid >= iv.hi
			if iv.err <= tol*w/total || tooSmall || len(next)+2 > maxIvals {
				next = append(next, iv)
				continue
			}
			l, err := rule(iv.lo, mid)
			if err != nil {
				return nil, err
			}
			r, err := rule(mid, iv.hi)
			if err != nil {
				return nil, err
			}
			next = append(next, l, r)
			split = true
		}
		ivals = next
		if len(ivals) >= maxIvals {
			res.limited = true
		}
		if !split {
			if errSum > tol {
				res.limited = true
			}
			break
		}
		if res.limited {
			// One more pass to refresh the sums, then stop.
			for k := range q {
				q[k] = 0
			}
			res.err = 0
			for _, iv := range ivals {
				for k, v := range iv.q {
					q[k] += v
				}
				res.err += iv.err
			}
			break
		}
	}
	for k := range q {
		q[k] *= sign
	}
	res.q = q
	return res, nil
}

// laQuadValue shapes the integral like the integrand's value.
func laQuadValue(r *laQuadResult) value.Value {
	if len(r.q) == 1 || r.shape == nil {
		return num(r.q[0])
	}
	return laSameShape(r.q, r.shape)
}

// laQuadLimits reads the function and the two limits.
func laQuadLimits(c *interp.Call) (*laQuadSpec, error) {
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	a, err1 := c.Float(1)
	b, err2 := c.Float(2)
	if err1 != nil || err2 != nil || value.IsComplex(c.Args[1]) || value.IsComplex(c.Args[2]) {
		return nil, c.Errorf("the limits of integration must be real scalars")
	}
	return &laQuadSpec{f: f, a: a, b: b}, nil
}

// laQuad implements [q, ier, nfev, err] = quad(f, a, b, tol, sing).
func laQuad(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 5); err != nil {
		return nil, err
	}
	if err := c.NArgout(4); err != nil {
		return nil, err
	}
	spec, err := laQuadLimits(c)
	if err != nil {
		return nil, err
	}
	spec.absTol, spec.relTol = math.Sqrt(linalg.Eps), math.Sqrt(linalg.Eps)
	if len(c.Args) >= 4 && !c.Args[3].IsEmpty() {
		tol, err := c.Floats(3)
		if err != nil || len(tol) > 2 {
			return nil, c.Errorf("TOL must be a 1- or 2-element vector")
		}
		spec.absTol = tol[0]
		if len(tol) == 2 {
			spec.relTol = tol[1]
		}
	}
	if len(c.Args) == 5 && !c.Args[4].IsEmpty() {
		if w, err := c.Floats(4); err == nil {
			spec.waypoints = w
		}
	}
	r, err := laIntegrate(c, spec)
	if err != nil {
		return nil, err
	}
	if len(r.q) != 1 {
		return nil, c.Errorf("integrand must return a scalar")
	}
	ier := 0.0
	if r.limited {
		ier = 1
	}
	return laOuts(c, num(r.q[0]), num(ier), num(float64(r.nfev)), num(r.err)), nil
}

// laQuadv implements [q, nfev] = quadv(f, a, b, tol, trace, p1, ...) for
// array-valued integrands.
func laQuadv(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	spec, err := laQuadLimits(c)
	if err != nil {
		return nil, err
	}
	spec.absTol = 1e-6
	if len(c.Args) >= 4 && !c.Args[3].IsEmpty() {
		tol, err := c.Float(3)
		if err != nil {
			return nil, c.Errorf("TOL must be a scalar")
		}
		spec.absTol = tol
	}
	if len(c.Args) > 5 {
		spec.extra = c.Args[5:]
	}
	r, err := laIntegrate(c, spec)
	if err != nil {
		return nil, err
	}
	return laOuts(c, laQuadValue(r), num(float64(r.nfev))), nil
}

// laQuadgk implements [q, err] = quadgk(f, a, b, prop, val, ...) and
// integral(f, a, b, prop, val, ...).
func laQuadgk(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	spec, err := laQuadLimits(c)
	if err != nil {
		return nil, err
	}
	spec.absTol, spec.relTol = 1e-10, 1e-6
	spec.vectorized = true
	rest := c.Args[3:]
	if len(rest)%2 != 0 {
		return nil, c.Errorf("property/value arguments must occur in pairs")
	}
	for i := 0; i < len(rest); i += 2 {
		name, ok := laStrOpt(rest[i])
		if !ok {
			return nil, c.Errorf("property names must be strings")
		}
		val := rest[i+1]
		arr, _ := val.(*value.Array)
		scalar := func() (float64, error) {
			if arr == nil || arr.Numel() != 1 || arr.IsComplex() {
				return 0, c.Errorf("the value of property \"%s\" must be a real scalar", name)
			}
			return arr.Float(0), nil
		}
		switch name {
		case "abstol":
			if spec.absTol, err = scalar(); err != nil {
				return nil, err
			}
		case "reltol":
			if spec.relTol, err = scalar(); err != nil {
				return nil, err
			}
		case "maxintervalcount":
			n, err := scalar()
			if err != nil {
				return nil, err
			}
			spec.maxIvals = int(n)
		case "waypoints":
			if arr == nil || arr.IsComplex() {
				return nil, c.Errorf("complex waypoints are not implemented yet")
			}
			spec.waypoints = arr.Float64s()
		case "arrayvalued":
			if on, _ := value.IsTrue(val); on {
				spec.vectorized = false
			}
		case "vectorized":
			on, _ := value.IsTrue(val)
			spec.vectorized = on
		case "trace":
		default:
			return nil, c.Errorf("unknown property '%s'", name)
		}
	}
	r, err := laIntegrate(c, spec)
	if err != nil {
		return nil, err
	}
	if r.limited {
		c.Interp.Warn("", "%s: maximum interval count (%d) exceeded", c.Name, max(spec.maxIvals, 650))
	}
	return laOuts(c, laQuadValue(r), num(r.err)), nil
}
