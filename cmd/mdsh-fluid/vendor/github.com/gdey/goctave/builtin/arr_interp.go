package builtin

import (
	"math"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Array family: one-dimensional interpolation, digital filtering and
// numerical gradients.

func registerArrInterp(in *interp.Interp) {
	regM(in, arrInterp1, "interp1")
	regM(in, arrFilter, "filter")
	regM(in, arrGradient, "gradient")
}

// arrInterpPoint evaluates one interpolant at xi. xs is strictly
// increasing with at least two points; ys holds the matching values.
func arrInterpPoint(method string, xs, ys []float64, xi float64, extrap bool, fill float64) float64 {
	n := len(xs)
	if xi != xi {
		return fill
	}
	below, above := xi < xs[0], xi > xs[n-1]
	if (below || above) && !extrap {
		return fill
	}
	switch method {
	case "nearest":
		// Ties go to the upper neighbour.
		k := sort.Search(n-1, func(j int) bool { return 0.5*(xs[j]+xs[j+1]) > xi })
		return ys[k]
	case "previous":
		if below {
			return math.NaN()
		}
		return ys[sort.Search(n, func(j int) bool { return xs[j] > xi })-1]
	case "next":
		if above {
			return math.NaN()
		}
		return ys[sort.Search(n, func(j int) bool { return xs[j] >= xi })]
	}
	k := sort.Search(n, func(j int) bool { return xs[j] > xi }) - 1
	k = min(max(k, 0), n-2)
	if xi == xs[k] {
		return ys[k]
	}
	if xi == xs[k+1] {
		return ys[k+1]
	}
	return ys[k] + (xi-xs[k])*(ys[k+1]-ys[k])/(xs[k+1]-xs[k])
}

func arrInterp1(c *interp.Call) ([]value.Value, error) {
	nlead := 0
	for nlead < len(c.Args) && !value.IsString(c.Args[nlead]) {
		nlead++
	}
	method := "linear"
	extrap := false
	fill := naValue // out-of-range points are NA unless EXTRAP says otherwise
	lead := c.Args[:nlead]
	for i := nlead; i < len(c.Args); i++ {
		a := c.Args[i]
		if !value.IsString(a) {
			arr, ok := a.(*value.Array)
			if !ok || arr.Numel() != 1 || arr.IsComplex() {
				return nil, c.Errorf("invalid EXTRAP option")
			}
			fill = arr.Float(0)
			continue
		}
		s, err := value.StringValue(a)
		if err != nil {
			return nil, c.Errorf("invalid METHOD")
		}
		s = strings.TrimPrefix(strings.ToLower(s), "*")
		switch s {
		case "extrap":
			extrap = true
		case "left", "right":
			// Continuity side at discontinuities: not relevant, X must
			// be strictly monotonic here.
		case "linear", "nearest", "previous", "next":
			method = s
		case "pchip", "cubic", "spline", "pp":
			return nil, c.Errorf("method '%s' is not implemented", s)
		default:
			return nil, c.Errorf("invalid METHOD '%s'", s)
		}
	}
	if len(lead) == 4 {
		// interp1 (x, y, xi, extrap_value)
		arr, ok := lead[3].(*value.Array)
		if !ok || arr.Numel() != 1 || arr.IsComplex() {
			return nil, c.Errorf("invalid EXTRAP option")
		}
		fill = arr.Float(0)
		lead = lead[:3]
	}
	if len(lead) < 2 || len(lead) > 3 {
		return nil, c.InvalidCall()
	}
	realArg := func(v value.Value, what string) (*value.Array, []float64, error) {
		a, ok := v.(*value.Array)
		if !ok || a.IsComplex() {
			return nil, nil, c.Errorf("%s must be a real numeric array", what)
		}
		return a, a.Float64s(), nil
	}
	ya, ys, err := realArg(lead[len(lead)-2], "Y")
	if err != nil {
		return nil, err
	}
	xia, xis, err := realArg(lead[len(lead)-1], "XI")
	if err != nil {
		return nil, err
	}
	yd := ya.Dims()
	if len(yd) != 2 {
		return nil, c.Errorf("Y must be a vector or 2-D matrix")
	}
	ny, ncol := yd[0], yd[1]
	yIsVec := arrIsVector(ya)
	if yIsVec {
		ny, ncol = len(ys), 1
	}
	var xs []float64
	if len(lead) == 3 {
		xa, x, err := realArg(lead[0], "X")
		if err != nil {
			return nil, err
		}
		if !arrIsVector(xa) {
			return nil, c.Errorf("X must be a vector")
		}
		xs = x
	} else {
		xs = make([]float64, ny)
		for i := range xs {
			xs[i] = float64(i + 1)
		}
	}
	if yIsVec && len(xs) > ny && ny >= 2 {
		// Octave's linear lookup does not compare the lengths: only the
		// sample points that have a value take part.
		xs = xs[:ny]
	}
	if len(xs) != ny {
		return nil, c.Errorf("the length of X and Y must match")
	}
	if ny < 2 {
		return nil, c.Errorf("minimum of 2 points required in each dimension")
	}
	// Sort the sample points when necessary.
	perm := make([]int, ny)
	for i := range perm {
		perm[i] = i
	}
	if !sort.Float64sAreSorted(xs) {
		if err := sortPermPoll(perm, func(i, j int) int { return arrCmpFloat(xs[i], xs[j]) }, c.Poll); err != nil {
			return nil, err
		}
	}
	sx := make([]float64, ny)
	for i, p := range perm {
		sx[i] = xs[p]
	}
	for i := 0; i < ny; i++ {
		if sx[i] != sx[i] {
			return nil, c.Errorf("X must not contain NaN values")
		}
		if i > 0 && sx[i] == sx[i-1] && method != "linear" {
			return nil, c.Errorf("discontinuities not supported for METHOD '%s'", method)
		}
	}
	nxi := len(xis)
	if err := allocDims(szFloat, nxi, ncol); err != nil {
		return nil, err
	}
	out := make([]float64, nxi*ncol)
	col := make([]float64, ny)
	tk := ticker{c: c}
	for k := 0; k < ncol; k++ {
		for i, p := range perm {
			col[i] = ys[p+k*ny]
		}
		if err := c.Poll(); err != nil {
			return nil, err
		}
		for i, xi := range xis {
			if err := tk.tick(); err != nil {
				return nil, err
			}
			out[i+k*nxi] = arrInterpPoint(method, sx, col, xi, extrap, fill)
		}
	}
	var dims []int
	switch {
	case yIsVec:
		dims = append([]int(nil), xia.Dims()...)
	case arrIsVector(xia) || nxi == 0:
		dims = []int{nxi, ncol}
	default:
		dims = append(append([]int(nil), xia.Dims()...), ncol)
	}
	cls := value.Double
	if ya.Class() == value.Single || xia.Class() == value.Single {
		cls = value.Single
	}
	r, err := arrFromFloats(dims, out, cls)
	return one(r), err
}

func arrFilter(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 5); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	coef := func(i int, name string) ([]float64, error) {
		a, ok := c.Args[i].(*value.Array)
		if ok && a.Numel() == 0 {
			// An empty coefficient vector acts as a single zero.
			return []float64{0}, nil
		}
		if !ok || !arrIsVector(a) {
			return nil, c.Errorf("%s must be a non-empty vector", name)
		}
		if a.IsComplex() {
			return nil, c.Errorf("complex coefficients are not implemented")
		}
		return a.Float64s(), nil
	}
	b, err := coef(0, "B")
	if err != nil {
		return nil, err
	}
	a, err := coef(1, "A")
	if err != nil {
		return nil, err
	}
	xa, ok := c.Args[2].(*value.Array)
	if !ok {
		return nil, c.Errorf("X must be a numeric array")
	}
	if xa.IsComplex() {
		return nil, c.Errorf("complex signals are not implemented")
	}
	if a[0] == 0 {
		return nil, c.Errorf("the first element of A must be nonzero")
	}
	n := max(len(a), len(b))
	bn, an := make([]float64, n), make([]float64, n)
	for i, x := range b {
		bn[i] = x / a[0]
	}
	for i, x := range a {
		an[i] = x / a[0]
	}
	dim := arrDefaultDim(xa.Dims())
	if len(c.Args) == 5 {
		if dim, err = arrDimArg(c, 4); err != nil {
			return nil, err
		}
	}
	xd := arrPadDims(xa.Dims(), dim+1)
	f := arrFibersOf(xd, dim)
	nfib := f.count()
	if err := allocN(mulInt(n-1, nfib), szFloat); err != nil {
		return nil, err
	}
	xs := xa.Float64s()
	var si []float64
	if len(c.Args) >= 4 && c.Args[3].Numel() != 0 {
		sa, ok := c.Args[3].(*value.Array)
		if !ok || sa.IsComplex() {
			return nil, c.Errorf("SI must be a real array")
		}
		si = sa.Float64s()
		if len(si) != (n-1)*max(nfib, 1) && !(len(si) == n-1) {
			return nil, c.Errorf("first dimension of SI must be of length max (length (a), length (b)) - 1")
		}
	}
	ys := make([]float64, len(xs))
	sf := make([]float64, (n-1)*nfib)
	z := make([]float64, n)
	fib := 0
	var loopErr error
	tk := ticker{c: c}
	err = f.each(tk.tick, func(base int) {
		if loopErr != nil {
			return
		}
		for i := range z {
			z[i] = 0
		}
		if si != nil {
			if len(si) == (n-1)*nfib {
				copy(z, si[fib*(n-1):(fib+1)*(n-1)])
			} else {
				copy(z, si)
			}
		}
		for i := 0; i < f.n; i++ {
			if loopErr = tk.add(n); loopErr != nil {
				return
			}
			x := xs[base+i*f.stride]
			y := bn[0]*x + z[0]
			for k := 1; k < n; k++ {
				z[k-1] = bn[k]*x + z[k] - an[k]*y
			}
			ys[base+i*f.stride] = y
		}
		copy(sf[fib*(n-1):], z[:n-1])
		fib++
	})
	if err == nil {
		err = loopErr
	}
	if err != nil {
		return nil, err
	}
	cls := value.Double
	if xa.Class() == value.Single {
		cls = value.Single
	}
	y, err := arrFromFloats(xa.Dims(), ys, cls)
	if err != nil {
		return nil, err
	}
	out := []value.Value{y}
	if c.Nargout == 2 {
		sd := []int{n - 1, 1}
		if nfib > 1 {
			sd = append([]int(nil), xd...)
			sd[dim] = n - 1
			if dim != 0 {
				// States are stored one column per filtered vector.
				sd = []int{n - 1, nfib}
			}
		}
		s, err := arrFromFloats(sd, sf, cls)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func arrGradient(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	m, ok := c.Args[0].(*value.Array)
	if !ok {
		if _, isFn := c.Args[0].(*value.FuncHandle); isFn {
			return nil, c.Errorf("function handle input is not implemented")
		}
		return nil, c.Errorf("M must be a numeric array")
	}
	if m.IsComplex() {
		return nil, c.Errorf("complex input is not implemented")
	}
	d := m.Dims()
	isVec := arrIsVector(m)
	nd := len(d)
	if isVec {
		nd = 1
	}
	if c.Nargout > nd {
		return nil, c.Errorf("number of outputs must not exceed the number of dimensions of M")
	}
	nsp := len(c.Args) - 1
	if nsp > 1 && nsp != nd {
		return nil, c.Errorf("incorrect number of spacing arguments")
	}
	// Output k differentiates along this 0-based dimension: x is across
	// columns, y down rows, then the higher dimensions.
	dimOf := func(k int) int {
		switch {
		case isVec:
			return arrDefaultDim(d)
		case k == 0:
			return 1
		case k == 1:
			return 0
		}
		return k
	}
	nout := max(c.Nargout, 1)
	out := make([]value.Value, nout)
	for k := 0; k < nout; k++ {
		dim := dimOf(k)
		n := arrPadDims(d, dim+1)[dim]
		// Coordinates along the dimension.
		coords := make([]float64, n)
		h := 1.0
		var given []float64
		if nsp > 0 {
			sa, ok := c.Args[1+min(k, nsp-1)].(*value.Array)
			if !ok || sa.IsComplex() || sa.Numel() == 0 {
				return nil, c.Errorf("spacing arguments must be real scalars or vectors")
			}
			if sa.Numel() == 1 {
				h = sa.Float(0)
			} else {
				given = sa.Float64s()
				if len(given) != n {
					return nil, c.Errorf("size of spacing vector must match the size of M along that dimension")
				}
			}
		}
		for i := range coords {
			if given != nil {
				coords[i] = given[i]
			} else {
				coords[i] = float64(i) * h
			}
		}
		g, err := value.ApplyDim(m, dim+1, func(n int) int { return n }, func(in, o []float64) {
			n := len(in)
			if n < 2 {
				for i := range o {
					o[i] = 0
				}
				return
			}
			o[0] = (in[1] - in[0]) / (coords[1] - coords[0])
			o[n-1] = (in[n-1] - in[n-2]) / (coords[n-1] - coords[n-2])
			for i := 1; i < n-1; i++ {
				o[i] = (in[i+1] - in[i-1]) / (coords[i+1] - coords[i-1])
			}
		})
		if err != nil {
			return nil, err
		}
		out[k] = g
	}
	return out, nil
}
