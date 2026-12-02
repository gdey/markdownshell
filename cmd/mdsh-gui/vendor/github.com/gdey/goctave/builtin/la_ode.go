package builtin

import (
	"math"
	"slices"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Ordinary differential equations: ode45 (Dormand-Prince 5(4)), ode23
// (Bogacki-Shampine 3(2)), odeset and odeget.

func registerLaOde(in *interp.Interp) {
	regM(in, laOde, "ode45", "ode23")
	regM(in, laOdeset, "odeset")
	regM(in, laOptGet, "odeget")
}

// laOdeNames lists the option names of odeset.
var laOdeNames = []string{
	"AbsTol", "BDF", "Events", "InitialSlope", "InitialStep", "Jacobian", "JConstant",
	"JPattern", "Mass", "MassSingular", "MaxOrder", "MaxStep", "MStateDependence",
	"MvPattern", "NonNegative", "NormControl", "OutputFcn", "OutputSel", "Refine",
	"RelTol", "Stats", "Vectorized",
}

// laOdeset implements odeset: every known option is present in the result
// ([] when unset).
func laOdeset(c *interp.Call) ([]value.Value, error) {
	s := value.NewStruct()
	for _, n := range laOdeNames {
		s.Set(n, value.Zeros(value.Double, 0, 0))
	}
	return laOptSet(c, laOdeNames, s)
}

// laTableau is an embedded explicit Runge-Kutta pair with the "first same
// as last" property.
type laTableau struct {
	c     []float64
	a     [][]float64
	b     []float64 // higher-order weights (the propagated solution)
	bhat  []float64 // lower-order weights (error estimate)
	order float64   // order of the propagated solution
}

var laDormandPrince = laTableau{
	c: []float64{0, 1.0 / 5, 3.0 / 10, 4.0 / 5, 8.0 / 9, 1, 1},
	a: [][]float64{
		{},
		{1.0 / 5},
		{3.0 / 40, 9.0 / 40},
		{44.0 / 45, -56.0 / 15, 32.0 / 9},
		{19372.0 / 6561, -25360.0 / 2187, 64448.0 / 6561, -212.0 / 729},
		{9017.0 / 3168, -355.0 / 33, 46732.0 / 5247, 49.0 / 176, -5103.0 / 18656},
		{35.0 / 384, 0, 500.0 / 1113, 125.0 / 192, -2187.0 / 6784, 11.0 / 84},
	},
	b:     []float64{35.0 / 384, 0, 500.0 / 1113, 125.0 / 192, -2187.0 / 6784, 11.0 / 84, 0},
	bhat:  []float64{5179.0 / 57600, 0, 7571.0 / 16695, 393.0 / 640, -92097.0 / 339200, 187.0 / 2100, 1.0 / 40},
	order: 5,
}

var laBogackiShampine = laTableau{
	c: []float64{0, 1.0 / 2, 3.0 / 4, 1},
	a: [][]float64{
		{},
		{1.0 / 2},
		{0, 3.0 / 4},
		{2.0 / 9, 1.0 / 3, 4.0 / 9},
	},
	b:     []float64{2.0 / 9, 1.0 / 3, 4.0 / 9, 0},
	bhat:  []float64{7.0 / 24, 1.0 / 4, 1.0 / 3, 1.0 / 8},
	order: 3,
}

// laOde implements [t, y] = ode45(f, tspan, y0, options, p1, ...) and the
// same for ode23; with one output the result is a struct with the fields
// x, y and solver.
func laOde(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	f, err := laFuncArg(c, 0)
	if err != nil {
		return nil, err
	}
	tspan, err := c.Floats(1)
	if err != nil || len(tspan) < 2 || value.IsComplex(c.Args[1]) {
		return nil, c.Errorf("TRANGE must be a numeric vector with at least two elements")
	}
	dir := 1.0
	if tspan[1] < tspan[0] {
		dir = -1
	}
	for i := 1; i < len(tspan); i++ {
		if !(dir*(tspan[i]-tspan[i-1]) > 0) {
			return nil, c.Errorf("TRANGE must be strictly monotonic")
		}
	}
	y0, err := c.Floats(2)
	if err != nil || len(y0) == 0 || value.IsComplex(c.Args[2]) {
		return nil, c.Errorf("INIT must be a real numeric vector")
	}
	var opts value.Value
	var extra []value.Value
	if len(c.Args) > 3 {
		if s, ok := c.Args[3].(*value.Struct); ok {
			opts = s
			extra = c.Args[4:]
		} else if c.Args[3].IsEmpty() {
			extra = c.Args[4:]
		} else {
			extra = c.Args[3:]
		}
	}
	tab := &laDormandPrince
	if c.Name == "ode23" {
		tab = &laBogackiShampine
	}
	n := len(y0)
	relTol := laOptFloat(opts, "RelTol", 1e-3)
	absTol := make([]float64, n)
	for i := range absTol {
		absTol[i] = 1e-6
	}
	if v, ok := laOptField(opts, "AbsTol"); opts != nil && ok {
		at, err := value.AsFloat64s(v)
		if err != nil || (len(at) != 1 && len(at) != n) {
			return nil, c.Errorf("AbsTol must be a scalar or a vector with one element per component")
		}
		for i := range absTol {
			absTol[i] = at[min(i, len(at)-1)]
		}
	}
	t0, tend := tspan[0], tspan[len(tspan)-1]
	span := math.Abs(tend - t0)
	maxStep := laOptFloat(opts, "MaxStep", 0.1*span)
	if !(maxStep > 0) {
		return nil, c.Errorf("MaxStep must be positive")
	}

	nfev := 0
	deriv := func(t float64, y []float64) ([]float64, error) {
		nfev++
		args := append([]value.Value{num(t), laColF(slices.Clone(y))}, extra...)
		ys, err := laCallFloats(c, f, args...)
		if err != nil {
			return nil, err
		}
		if len(ys) != n {
			return nil, c.Errorf("the derivative function must return a vector of %d elements (got %d)", n, len(ys))
		}
		return slices.Clone(ys), nil
	}
	errNorm := func(e, ya, yb []float64) float64 {
		worst := 0.0
		for i := range e {
			sc := math.Max(absTol[i], relTol*math.Max(math.Abs(ya[i]), math.Abs(yb[i])))
			r := math.Abs(e[i]) / sc
			if math.IsNaN(r) {
				return math.Inf(1)
			}
			worst = math.Max(worst, r)
		}
		return worst
	}

	t := t0
	y := slices.Clone(y0)
	k0, err := deriv(t, y)
	if err != nil {
		return nil, err
	}
	// Initial step (Hairer, Norsett & Wanner, II.4).
	h := laOptFloat(opts, "InitialStep", 0)
	if !(h > 0) {
		d0, d1 := 0.0, 0.0
		for i := range y {
			sc := absTol[i] + relTol*math.Abs(y[i])
			d0 = math.Max(d0, math.Abs(y[i])/sc)
			d1 = math.Max(d1, math.Abs(k0[i])/sc)
		}
		h0 := 0.01 * d0 / d1
		if d0 < 1e-5 || d1 < 1e-5 || math.IsNaN(h0) || math.IsInf(h0, 0) {
			h0 = 1e-6
		}
		h0 = math.Min(h0, span)
		y1 := make([]float64, n)
		for i := range y {
			y1[i] = y[i] + dir*h0*k0[i]
		}
		k1, err := deriv(t+dir*h0, y1)
		if err != nil {
			return nil, err
		}
		d2 := 0.0
		for i := range y {
			sc := absTol[i] + relTol*math.Abs(y[i])
			d2 = math.Max(d2, math.Abs(k1[i]-k0[i])/sc)
		}
		d2 /= h0
		var h1 float64
		if math.Max(d1, d2) <= 1e-15 {
			h1 = math.Max(1e-6, h0*1e-3)
		} else {
			h1 = math.Pow(0.01/math.Max(d1, d2), 1/(tab.order+1))
		}
		h = math.Min(100*h0, h1)
		if math.IsNaN(h) || h <= 0 {
			h = 1e-6
		}
	}
	h = math.Min(h, math.Min(maxStep, span))

	fixedOutput := len(tspan) > 2
	nextOut := 1 // index into tspan of the next requested output time
	ts := []float64{t}
	ys := [][]float64{slices.Clone(y)}
	stages := len(tab.c)
	ks := make([][]float64, stages)
	ytmp := make([]float64, n)
	const maxSteps = 5_000_000
	steps := 0
	rejected := false
	for dir*(tend-t) > 0 {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		if steps++; steps > maxSteps {
			return nil, c.Errorf("too many integration steps (%d) at t = %g", maxSteps, t)
		}
		target := tend
		if fixedOutput {
			target = tspan[nextOut]
		}
		hTry := h
		clamped := false
		if remaining := math.Abs(target - t); hTry >= remaining*(1-4*linalg.Eps) {
			hTry, clamped = remaining, true
		}
		if hTry < 16*linalg.Eps*math.Max(math.Abs(t), math.Abs(tend)) && !clamped {
			c.Interp.Warn("Octave:"+c.Name+":integration-failure",
				"%s: solving was not successful: the step size became too small at t = %g before the end point %g was reached",
				c.Name, t, tend)
			break
		}
		ks[0] = k0
		for s := 1; s < stages; s++ {
			for i := range ytmp {
				acc := 0.0
				for j, a := range tab.a[s] {
					if a != 0 {
						acc += a * ks[j][i]
					}
				}
				ytmp[i] = y[i] + dir*hTry*acc
			}
			if ks[s], err = deriv(t+dir*hTry*tab.c[s], ytmp); err != nil {
				return nil, err
			}
		}
		ynew := make([]float64, n)
		evec := make([]float64, n)
		for i := range ynew {
			hi, lo := 0.0, 0.0
			for s := 0; s < stages; s++ {
				hi += tab.b[s] * ks[s][i]
				lo += tab.bhat[s] * ks[s][i]
			}
			ynew[i] = y[i] + dir*hTry*hi
			evec[i] = hTry * (hi - lo)
		}
		en := errNorm(evec, y, ynew)
		if en > 1 {
			h = hTry * math.Max(0.1, 0.9*math.Pow(en, -1/tab.order))
			if math.IsInf(en, 0) {
				h = hTry * 0.1
			}
			rejected = true
			continue
		}
		grow := 5.0
		if en > 0 {
			grow = math.Min(5, math.Max(0.2, 0.9*math.Pow(en, -1/tab.order)))
		}
		if rejected {
			grow = math.Min(grow, 1)
		}
		rejected = false
		hNext := hTry * grow
		if clamped {
			hNext = math.Max(hNext, h) // do not let an output point shrink the step
			t = target
		} else {
			t += dir * hTry
		}
		h = math.Min(hNext, maxStep)
		y = ynew
		k0 = ks[stages-1] // first same as last
		if !fixedOutput || clamped {
			// One stored row per accepted step: charge it (and the copy
			// made when the result matrix is assembled).
			if err := allocN(2*len(y)+8, szFloat); err != nil {
				return nil, err
			}
			ts = append(ts, t)
			ys = append(ys, slices.Clone(y))
		}
		if fixedOutput && clamped {
			nextOut++
			if nextOut >= len(tspan) {
				break
			}
		}
	}
	m := len(ts)
	if c.Nargout == 1 {
		// Solution structure: x is a row of times, y has one column per time.
		ym := make([]float64, n*m)
		for j, row := range ys {
			copy(ym[j*n:], row)
		}
		s := value.NewStruct()
		s.Set("ie", value.Zeros(value.Double, 0, 0))
		s.Set("xe", value.Zeros(value.Double, 0, 0))
		s.Set("ye", value.Zeros(value.Double, 0, 0))
		s.Set("x", laRowF(ts))
		s.Set("y", value.New([]int{n, m}, ym))
		s.Set("solver", str(c.Name))
		return one(s), nil
	}
	if c.Nargout == 0 {
		return none(), nil
	}
	ym := make([]float64, m*n)
	for i, row := range ys {
		for j, v := range row {
			ym[i+j*m] = v
		}
	}
	return []value.Value{laColF(ts), value.New([]int{m, n}, ym)}, nil
}
