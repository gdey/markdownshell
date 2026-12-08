package builtin

import (
	"math"
	"slices"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Scalar and multivariate root finding and minimisation: fzero, fminbnd,
// fminsearch, fsolve, and the option helpers optimset / optimget.

func registerLaOptim(in *interp.Interp) {
	regM(in, laFzero, "fzero")
	regM(in, laFminbnd, "fminbnd")
	regM(in, laFminsearch, "fminsearch")
	regM(in, laFsolve, "fsolve")
	regM(in, laOptimset, "optimset")
	regM(in, laOptimget, "optimget")
}

// laOptimNames lists the option names optimset knows, in canonical case.
var laOptimNames = []string{
	"AutoScaling", "ComplexEqn", "Display", "FinDiffType", "FunValCheck", "GradObj",
	"Jacobian", "MaxFunEvals", "MaxIter", "OutputFcn", "TolFun", "TolX", "TypicalX", "Updating",
}

// laCanonName returns the canonical spelling of an option name.
func laCanonName(known []string, name string) string {
	for _, k := range known {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	return name
}

// laOptSet implements the common part of optimset and odeset: an optional
// leading struct (two structs are merged) followed by name/value pairs.
func laOptSet(c *interp.Call, known []string, base *value.Struct) ([]value.Value, error) {
	s := base
	args := c.Args
	for len(args) > 0 {
		old, ok := args[0].(*value.Struct)
		if !ok {
			break
		}
		if old.Numel() != 1 {
			return nil, c.Errorf("option structures must be scalar structs")
		}
		for _, f := range old.Fields() {
			v, _ := old.Get(f)
			if _, isNew := s.Get(laCanonName(known, f)); isNew && v != nil && v.IsEmpty() {
				continue // an empty value does not override an earlier setting
			}
			s.Set(laCanonName(known, f), value.Share(v))
		}
		args = args[1:]
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("PARAM/VALUE arguments must occur in pairs")
	}
	for i := 0; i < len(args); i += 2 {
		if !value.IsString(args[i]) {
			return nil, c.Errorf("PARAM/VALUE arguments must occur in pairs")
		}
		name, _ := value.StringValue(args[i])
		s.Set(laCanonName(known, name), value.Share(args[i+1]))
	}
	return one(s), nil
}

// laOptimset implements optimset.
func laOptimset(c *interp.Call) ([]value.Value, error) {
	return laOptSet(c, laOptimNames, value.NewStruct())
}

// laOptGet implements optimget and odeget: the option value, DEFAULT when
// it is unset or empty, [] otherwise.
func laOptGet(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if _, ok := c.Args[0].(*value.Struct); !ok {
		return nil, c.Errorf("first argument must be an options structure")
	}
	name, err := c.String(1)
	if err != nil {
		return nil, err
	}
	if v, ok := laOptField(c.Args[0], name); ok {
		return one(v), nil
	}
	if len(c.Args) == 3 {
		return one(c.Args[2]), nil
	}
	return one(value.Zeros(value.Double, 0, 0)), nil
}

func laOptimget(c *interp.Call) ([]value.Value, error) { return laOptGet(c) }

// laOptsArg returns the options struct at argument i, or nil.
func laOptsArg(c *interp.Call, i int) value.Value {
	if len(c.Args) > i {
		if s, ok := c.Args[i].(*value.Struct); ok {
			return s
		}
	}
	return nil
}

func laFuncArg(c *interp.Call, i int) (value.Value, error) {
	if !laIsFunc(c.Arg(i)) {
		return nil, c.Errorf("FCN must be a function handle or a function name")
	}
	return c.Args[i], nil
}

// laOutput builds the OUTPUT struct of the optimisers.
func laOutput(iter, nfev int, extra ...any) *value.Struct {
	s := value.NewStruct()
	s.Set("iterations", num(float64(iter)))
	s.Set("funcCount", num(float64(nfev)))
	for i := 0; i+1 < len(extra); i += 2 {
		s.Set(extra[i].(string), extra[i+1].(value.Value))
	}
	return s
}

// laFzero implements [x, fval, info, output] = fzero(f, x0, options) with
// Brent's method on a bracketing interval; a scalar start point is first
// expanded to a bracket.
func laFzero(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(4); err != nil {
		return nil, err
	}
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	x0, err := c.Floats(1)
	if err != nil || (len(x0) != 1 && len(x0) != 2) || value.IsComplex(c.Args[1]) {
		return nil, c.Errorf("X0 must be a real scalar or a 2-element vector")
	}
	opts := laOptsArg(c, 2)
	tolx := laOptFloat(opts, "TolX", linalg.Eps)
	maxIter := int(laOptFloat(opts, "MaxIter", 1000))
	nfev := 0
	eval := func(x float64) (float64, error) {
		nfev++
		y, err := laCallScalar(c, f, x)
		if err != nil {
			return 0, err
		}
		return y, nil
	}
	a := x0[0]
	fa, err := eval(a)
	if err != nil {
		return nil, err
	}
	var b, fb float64
	if len(x0) == 2 {
		b = x0[1]
		if fb, err = eval(b); err != nil {
			return nil, err
		}
	} else {
		b, fb = a, fa
		if fa != 0 {
			dx := 0.01 * math.Abs(a)
			if dx == 0 {
				dx = 0.01
			}
			found := false
			for k := 0; k < 70 && !found; k++ {
				for _, cand := range []float64{a - dx, a + dx} {
					fc, err := eval(cand)
					if err != nil {
						return nil, err
					}
					if !math.IsNaN(fc) && !math.IsInf(fc, 0) && math.Signbit(fc) != math.Signbit(fa) || fc == 0 {
						b, fb, found = cand, fc, true
						break
					}
				}
				dx *= 2
			}
			if !found {
				return nil, c.Errorf("not a valid initial bracketing")
			}
		}
	}
	if math.IsNaN(fa) || math.IsNaN(fb) || (fa != 0 && fb != 0 && math.Signbit(fa) == math.Signbit(fb)) {
		return nil, c.Errorf("not a valid initial bracketing")
	}
	brA, brB := a, b
	iter := 0
	// Brent's method: b is the best estimate, [b, cc] brackets the root.
	cc, fc := a, fa
	d := b - a
	e := d
	for fb != 0 {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		if math.Signbit(fb) == math.Signbit(fc) && fc != 0 {
			cc, fc = a, fa
			d = b - a
			e = d
		}
		if math.Abs(fc) < math.Abs(fb) {
			a, b, cc = b, cc, b
			fa, fb, fc = fb, fc, fb
		}
		tol := 2*linalg.Eps*math.Abs(b) + 0.5*tolx
		m := 0.5 * (cc - b)
		if math.Abs(m) <= tol || fb == 0 || iter >= maxIter {
			break
		}
		iter++
		if math.Abs(e) < tol || math.Abs(fa) <= math.Abs(fb) {
			d, e = m, m
		} else {
			var p, q float64
			s := fb / fa
			if a == cc {
				p = 2 * m * s
				q = 1 - s
			} else {
				q0 := fa / fc
				r := fb / fc
				p = s * (2*m*q0*(q0-r) - (b-a)*(r-1))
				q = (q0 - 1) * (r - 1) * (s - 1)
			}
			if p > 0 {
				q = -q
			} else {
				p = -p
			}
			if 2*p < math.Min(3*m*q-math.Abs(tol*q), math.Abs(e*q)) {
				e, d = d, p/q
			} else {
				d, e = m, m
			}
		}
		a, fa = b, fb
		if math.Abs(d) > tol {
			b += d
		} else if m > 0 {
			b += tol
		} else {
			b -= tol
		}
		if fb, err = eval(b); err != nil {
			return nil, err
		}
		if math.IsNaN(fb) {
			return nil, c.Errorf("function returned NaN during the iteration")
		}
		brA, brB = b, cc
	}
	info := 1.0
	if iter >= maxIter && fb != 0 {
		info = 0
	}
	out := laOutput(iter, nfev, "algorithm", str("bisection, interpolation"),
		"bracketx", value.Row(math.Min(brA, brB), math.Max(brA, brB)))
	return laOuts(c, num(b), num(fb), num(info), out), nil
}

// laFminbnd implements [x, fval, info, output] = fminbnd(f, a, b, options)
// with Brent's golden-section / parabolic-interpolation method.
func laFminbnd(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 4); err != nil {
		return nil, err
	}
	if err := c.NArgout(4); err != nil {
		return nil, err
	}
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	a, err1 := c.Float(1)
	b, err2 := c.Float(2)
	if err1 != nil || err2 != nil {
		return nil, c.Errorf("A and B must be real scalars")
	}
	if a > b {
		return nil, c.Errorf("the lower bound is greater than the upper one")
	}
	opts := laOptsArg(c, 3)
	tolx := laOptFloat(opts, "TolX", 1e-4)
	maxIter := int(laOptFloat(opts, "MaxIter", 500))
	maxFev := int(laOptFloat(opts, "MaxFunEvals", 500))
	nfev := 0
	eval := func(x float64) (float64, error) {
		nfev++
		return laCallScalar(c, f, x)
	}
	const golden = 0.3819660112501051 // (3 - sqrt(5)) / 2
	sqrtEps := math.Sqrt(linalg.Eps)
	x := a + golden*(b-a)
	w, v := x, x
	fx, err := eval(x)
	if err != nil {
		return nil, err
	}
	fw, fv := fx, fx
	d, e := 0.0, 0.0
	iter := 0
	info := 1.0
	for {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		xm := 0.5 * (a + b)
		tol1 := sqrtEps*math.Abs(x) + tolx/3
		tol2 := 2 * tol1
		if math.Abs(x-xm) <= tol2-0.5*(b-a) {
			break
		}
		if iter >= maxIter || nfev >= maxFev {
			info = 0
			break
		}
		iter++
		useGolden := true
		if math.Abs(e) > tol1 {
			r := (x - w) * (fx - fv)
			q := (x - v) * (fx - fw)
			p := (x-v)*q - (x-w)*r
			q = 2 * (q - r)
			if q > 0 {
				p = -p
			}
			q = math.Abs(q)
			if math.Abs(p) < math.Abs(0.5*q*e) && p > q*(a-x) && p < q*(b-x) {
				e = d
				d = p / q
				u := x + d
				if u-a < tol2 || b-u < tol2 {
					d = math.Copysign(tol1, xm-x)
				}
				useGolden = false
			}
		}
		if useGolden {
			if x >= xm {
				e = a - x
			} else {
				e = b - x
			}
			d = golden * e
		}
		u := x + d
		if math.Abs(d) < tol1 {
			u = x + math.Copysign(tol1, d)
		}
		fu, err := eval(u)
		if err != nil {
			return nil, err
		}
		if fu <= fx {
			if u >= x {
				a = x
			} else {
				b = x
			}
			v, fv, w, fw, x, fx = w, fw, x, fx, u, fu
		} else {
			if u < x {
				a = u
			} else {
				b = u
			}
			if fu <= fw || w == x {
				v, fv, w, fw = w, fw, u, fu
			} else if fu <= fv || v == x || v == w {
				v, fv = u, fu
			}
		}
	}
	out := laOutput(iter, nfev, "algorithm", str("golden section search, parabolic interpolation"),
		"bracket", value.Row(a, b))
	return laOuts(c, num(x), num(fx), num(info), out), nil
}

// laFminsearch implements [x, fval, exitflag, output] = fminsearch(f, x0,
// options): the Nelder-Mead simplex method.
func laFminsearch(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(4); err != nil {
		return nil, err
	}
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	x0, err := c.Floats(1)
	if err != nil || value.IsComplex(c.Args[1]) || len(x0) == 0 {
		return nil, c.Errorf("X0 must be a real numeric array")
	}
	opts := laOptsArg(c, 2)
	var extra []value.Value
	if len(c.Args) > 3 {
		extra = c.Args[3:]
	}
	n := len(x0)
	tolx := laOptFloat(opts, "TolX", 1e-4)
	tolf := laOptFloat(opts, "TolFun", 1e-4)
	maxIter := int(laOptFloat(opts, "MaxIter", float64(200*n)))
	maxFev := int(laOptFloat(opts, "MaxFunEvals", float64(200*n)))
	nfev := 0
	eval := func(x []float64) (float64, error) {
		nfev++
		args := append([]value.Value{laSameShape(slices.Clone(x), c.Args[1])}, extra...)
		ys, err := laCallFloats(c, f, args...)
		if err != nil {
			return 0, err
		}
		if len(ys) != 1 {
			return 0, c.Errorf("FCN must return a scalar")
		}
		if math.IsNaN(ys[0]) {
			return math.Inf(1), nil
		}
		return ys[0], nil
	}
	type vertex struct {
		x []float64
		f float64
	}
	simplex := make([]vertex, n+1)
	for i := range simplex {
		x := slices.Clone(x0)
		if i > 0 {
			if x[i-1] != 0 {
				x[i-1] *= 1.05
			} else {
				x[i-1] = 0.00025
			}
		}
		fx, err := eval(x)
		if err != nil {
			return nil, err
		}
		simplex[i] = vertex{x, fx}
	}
	sortSimplex := func() {
		slices.SortStableFunc(simplex, func(a, b vertex) int {
			switch {
			case a.f < b.f:
				return -1
			case a.f > b.f:
				return 1
			}
			return 0
		})
	}
	combine := func(centroid, worst []float64, t float64) []float64 {
		x := make([]float64, n)
		for i := range x {
			x[i] = centroid[i] + t*(worst[i]-centroid[i])
		}
		return x
	}
	iter := 0
	flag := 1.0
	for {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		sortSimplex()
		df, dx := 0.0, 0.0
		for _, v := range simplex[1:] {
			df = math.Max(df, math.Abs(v.f-simplex[0].f))
			for i := range v.x {
				dx = math.Max(dx, math.Abs(v.x[i]-simplex[0].x[i]))
			}
		}
		if df <= tolf && dx <= tolx {
			break
		}
		if iter >= maxIter || nfev >= maxFev {
			flag = 0
			break
		}
		iter++
		centroid := make([]float64, n)
		for _, v := range simplex[:n] {
			for i := range centroid {
				centroid[i] += v.x[i] / float64(n)
			}
		}
		worst := simplex[n]
		xr := combine(centroid, worst.x, -1)
		fr, err := eval(xr)
		if err != nil {
			return nil, err
		}
		switch {
		case fr < simplex[0].f:
			xe := combine(centroid, worst.x, -2)
			fe, err := eval(xe)
			if err != nil {
				return nil, err
			}
			if fe < fr {
				simplex[n] = vertex{xe, fe}
			} else {
				simplex[n] = vertex{xr, fr}
			}
		case fr < simplex[n-1].f:
			simplex[n] = vertex{xr, fr}
		default:
			t := 0.5 // inside contraction
			if fr < worst.f {
				t = -0.5 // outside contraction
			}
			xc := combine(centroid, worst.x, t)
			fc, err := eval(xc)
			if err != nil {
				return nil, err
			}
			if fc < math.Min(fr, worst.f) {
				simplex[n] = vertex{xc, fc}
			} else {
				for k := 1; k <= n; k++ {
					for i := range simplex[k].x {
						simplex[k].x[i] = simplex[0].x[i] + 0.5*(simplex[k].x[i]-simplex[0].x[i])
					}
					if simplex[k].f, err = eval(simplex[k].x); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	best := simplex[0]
	out := laOutput(iter, nfev, "algorithm", str("Nelder-Mead simplex direct search"))
	return laOuts(c, laSameShape(best.x, c.Args[1]), num(best.f), num(flag), out), nil
}

// laFsolve implements [x, fval, info, output, fjac] = fsolve(f, x0,
// options): a damped Newton iteration with a forward-difference Jacobian
// (or the user's Jacobian when the option "Jacobian" is "on").
func laFsolve(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(5); err != nil {
		return nil, err
	}
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	x0, err := c.Floats(1)
	if err != nil || value.IsComplex(c.Args[1]) || len(x0) == 0 {
		return nil, c.Errorf("X0 must be a real numeric array")
	}
	opts := laOptsArg(c, 2)
	tolx := laOptFloat(opts, "TolX", 1e-6)
	tolf := laOptFloat(opts, "TolFun", 1e-6)
	maxIter := int(laOptFloat(opts, "MaxIter", 400))
	userJac := false
	if opts != nil {
		if v, ok := laOptField(opts, "Jacobian"); ok {
			if s, ok := laStrOpt(v); ok && s == "on" {
				userJac = true
			}
		}
	}
	n := len(x0)
	nfev := 0
	var fshape value.Value
	eval := func(x []float64) ([]float64, error) {
		nfev++
		v, err := laCall(c, f, laSameShape(slices.Clone(x), c.Args[1]))
		if err != nil {
			return nil, err
		}
		a, ok := v.(*value.Array)
		if !ok || a.IsComplex() {
			return nil, c.Errorf("FCN must return a real numeric array")
		}
		fshape = v
		return slices.Clone(a.Float64s()), nil
	}
	norm2 := func(xs []float64) float64 {
		s := 0.0
		for _, x := range xs {
			s = math.Hypot(s, x)
		}
		return s
	}
	jacobian := func(x, fx []float64) (*linalg.Mat, error) {
		m := len(fx)
		if userJac {
			out, err := c.Interp.CallFunction(c.Interp.Context(), f,
				[]value.Value{laSameShape(slices.Clone(x), c.Args[1])}, 2)
			if err != nil {
				return nil, err
			}
			if len(out) < 2 {
				return nil, c.Errorf("FCN must return the Jacobian as its second output")
			}
			j, err := toMat(out[1])
			if err != nil || j.Rows != m || j.Cols != n {
				return nil, c.Errorf("the Jacobian must be a %dx%d real matrix", m, n)
			}
			return j, nil
		}
		j := linalg.New(m, n)
		xp := slices.Clone(x)
		for k := 0; k < n; k++ {
			h := math.Sqrt(linalg.Eps) * math.Max(math.Abs(x[k]), 1)
			xp[k] = x[k] + h
			fp, err := eval(xp)
			if err != nil {
				return nil, err
			}
			if len(fp) != m {
				return nil, c.Errorf("FCN must return arrays of a constant size")
			}
			for i := 0; i < m; i++ {
				j.Data[i+k*m] = (fp[i] - fx[i]) / h
			}
			xp[k] = x[k]
		}
		return j, nil
	}
	x := slices.Clone(x0)
	fx, err := eval(x)
	if err != nil {
		return nil, err
	}
	if len(fx) == 0 {
		return nil, c.Errorf("FCN must return a non-empty array")
	}
	info := 0.0
	iter := 0
	var jac *linalg.Mat
	for ; iter < maxIter; iter++ {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		fn := norm2(fx)
		if math.IsNaN(fn) || math.IsInf(fn, 0) {
			info = -3
			break
		}
		if jac, err = jacobian(x, fx); err != nil {
			return nil, err
		}
		if fn == 0 {
			info = 1
			break
		}
		rhs := linalg.New(len(fx), 1)
		for i, v := range fx {
			rhs.Data[i] = -v
		}
		step, _, err := laH(c).LeftDivide(jac, rhs)
		if err != nil {
			return nil, laErr(c, err)
		}
		if !laFinite(step.Data) {
			info = -3
			break
		}
		t := 1.0
		var xn, fnew []float64
		improved := false
		for t > 1e-12 {
			xn = make([]float64, n)
			for i := range xn {
				xn[i] = x[i] + t*step.Data[i]
			}
			if fnew, err = eval(xn); err != nil {
				return nil, err
			}
			if len(fnew) != len(fx) {
				return nil, c.Errorf("FCN must return arrays of a constant size")
			}
			if nn := norm2(fnew); !math.IsNaN(nn) && nn < fn {
				improved = true
				break
			}
			t /= 2
		}
		if !improved {
			if fn <= tolf {
				info = 1
			} else {
				info = -3
			}
			break
		}
		stepNorm := t * norm2(step.Data)
		x, fx = xn, fnew
		if norm2(fx) <= tolf && stepNorm <= tolx*math.Max(1, norm2(x)) {
			info = 1
			iter++
			break
		}
	}
	if jac == nil {
		if jac, err = jacobian(x, fx); err != nil {
			return nil, err
		}
	}
	out := laOutput(iter, nfev)
	return laOuts(c, laSameShape(x, c.Args[1]), laSameShape(fx, fshape), num(info), out, fromMat(jac)), nil
}
