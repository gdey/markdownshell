package builtin

import (
	"fmt"
	"github.com/gdey/goctave/display"
	"math"
	"math/cmplx"
	"slices"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Polynomials: roots, poly, polyval, polyvalm, polyfit, conv, deconv,
// polyder, polyint.

func registerLaPoly(in *interp.Interp) {
	regM(in, laRoots, "roots")
	regM(in, laPoly, "poly")
	regM(in, laPolyval, "polyval")
	regM(in, laPolyvalm, "polyvalm")
	regM(in, laPolyfit, "polyfit")
	regM(in, laConv, "conv")
	regM(in, laDeconv, "deconv")
	regM(in, laConv2, "conv2")
	regM(in, laPolyder, "polyder")
	regM(in, laPolyint, "polyint")
	regM(in, laPolyout, "polyout")
	regM(in, laPolyreduce, "polyreduce")
	regM(in, laPolyaffine, "polyaffine")
}

// laPolyout implements polyout(c) and polyout(c, x): the polynomial
// written out as text, printed or (with an output) returned.
func laPolyout(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	p, err := laPolyArg(c, 0, "C")
	if err != nil || len(p.zs) == 0 {
		return nil, c.Errorf("first argument must be a vector")
	}
	x := "s"
	if len(c.Args) == 2 {
		if x, err = c.String(1); err != nil {
			return nil, c.Errorf("second argument must be a string")
		}
	}
	coef := func(v float64) (string, error) { return display.Num2Str(value.Scalar(v), nil) }
	n := len(p.zs)
	var sb strings.Builder
	for i, z := range p.zs {
		v := real(z)
		if i > 0 {
			if v < 0 || (v == 0 && math.Signbit(v)) {
				sb.WriteString(" - ")
				v = -v
			} else {
				sb.WriteString(" + ")
			}
		}
		t, err := coef(v)
		if err != nil {
			return nil, err
		}
		sb.WriteString(t)
		if i < n-1 {
			fmt.Fprintf(&sb, "*%s^%d", x, n-1-i)
		}
	}
	if c.Nargout >= 1 {
		return one(value.Str(sb.String())), nil
	}
	fmt.Fprintln(c.Interp.Stdout(), sb.String())
	return nil, nil
}

// laPolyreduce implements polyreduce(p): leading zero coefficients removed
// (a zero polynomial reduces to 0).
func laPolyreduce(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	p, err := laPolyArg(c, 0, "P")
	if err != nil {
		return nil, c.Errorf("argument must be a vector")
	}
	if len(p.zs) == 0 {
		return nil, c.Errorf("argument must be a vector")
	}
	zs := p.zs
	for len(zs) > 1 && zs[0] == 0 {
		zs = zs[1:]
	}
	return one(laPolyOut(append([]complex128(nil), zs...), p.column, p.single)), nil
}

// laPolyaffine implements polyaffine(f, mu): the coefficients of
// g(x) = f((x - mu(1)) / mu(2)).
func laPolyaffine(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	f, err := laPolyArg(c, 0, "F")
	if err != nil {
		return nil, c.Errorf("F must be a vector")
	}
	mu, err := laPolyArg(c, 1, "MU")
	if err != nil || len(mu.zs) != 2 {
		return nil, c.Errorf("MU must be a two-element vector")
	}
	// Horner in the polynomial ring: g = g*(x - mu1)/mu2 + f(i).
	lin := []complex128{1 / mu.zs[1], -mu.zs[0] / mu.zs[1]}
	if imag(mu.zs[0]) == 0 && imag(mu.zs[1]) == 0 {
		// Real parameters divide as reals (a zero scale gives Inf, not NaN+NaNi).
		lin = []complex128{complex(1/real(mu.zs[1]), 0), complex(-real(mu.zs[0])/real(mu.zs[1]), 0)}
	}
	g := []complex128{}
	for _, a := range f.zs {
		next := make([]complex128, len(g)+1)
		for i, gv := range g {
			next[i] += gv * lin[0]
			next[i+1] += gv * lin[1]
		}
		next[len(next)-1] += a
		g = next
	}
	return one(laPolyOut(g, f.column, f.single || mu.single)), nil
}

// laPolyVec is a coefficient-vector argument.
type laPolyVec struct {
	zs     []complex128
	column bool
	single bool
	cplx   bool
}

// laPolyArg reads argument i as a numeric vector (empty allowed); what
// names the argument in the error message.
func laPolyArg(c *interp.Call, i int, what string) (*laPolyVec, error) {
	a, ok := c.Arg(i).(*value.Array)
	if !ok || a.Class() == value.Char || !laIsVector(a) {
		return nil, c.Errorf("%s must be a vector", what)
	}
	d := a.Dims()
	return &laPolyVec{
		zs:     a.Complex128s(),
		column: d[1] == 1 && d[0] > 1,
		single: a.Class() == value.Single,
		cplx:   a.IsComplex(),
	}, nil
}

// laPolyOut builds the result vector of a polynomial function.
func laPolyOut(zs []complex128, column, single bool) value.Value {
	return laCast(laVecC(zs, column), single)
}

// laTrimLeading drops leading zero coefficients, keeping at least one.
func laTrimLeading(zs []complex128) []complex128 {
	for len(zs) > 1 && zs[0] == 0 {
		zs = zs[1:]
	}
	return zs
}

func laRealParts(zs []complex128) ([]float64, bool) {
	out := make([]float64, len(zs))
	for i, z := range zs {
		if imag(z) != 0 {
			return nil, false
		}
		out[i] = real(z)
	}
	return out, true
}

// laRoots implements roots(p).
func laRoots(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	p, err := laPolyArg(c, 0, "P")
	if err != nil {
		return nil, err
	}
	for _, z := range p.zs {
		if cmplx.IsNaN(z) || cmplx.IsInf(z) {
			return nil, c.Errorf("inputs must not contain Inf or NaN")
		}
	}
	var r []complex128
	if xs, ok := laRealParts(p.zs); ok {
		r, err = laH(c).Roots(xs)
	} else {
		r, err = laH(c).CRoots(p.zs)
	}
	if err != nil {
		return nil, laErr(c, err)
	}
	if len(r) == 0 {
		// A nonzero constant has an empty column of roots; an empty or
		// all-zero polynomial gives [].
		rows := 0
		for _, z := range p.zs {
			if z != 0 {
				rows = 1
			}
		}
		return one(laCast(value.Zeros(value.Double, 0, rows), p.single)), nil
	}
	return one(laPolyOut(r, true, p.single)), nil
}

// laConjPairs reports whether the non-real values come in exact complex
// conjugate pairs, so that the polynomial having them as roots is real.
func laConjPairs(zs []complex128) bool {
	var pos, neg []complex128
	for _, z := range zs {
		switch {
		case imag(z) > 0:
			pos = append(pos, z)
		case imag(z) < 0:
			neg = append(neg, cmplx.Conj(z))
		}
	}
	if len(pos) != len(neg) {
		return false
	}
	cmp := func(a, b complex128) int {
		if real(a) != real(b) {
			if real(a) < real(b) {
				return -1
			}
			return 1
		}
		switch {
		case imag(a) < imag(b):
			return -1
		case imag(a) > imag(b):
			return 1
		}
		return 0
	}
	slices.SortFunc(pos, cmp)
	slices.SortFunc(neg, cmp)
	return slices.Equal(pos, neg)
}

// laPoly implements poly(x) for a vector of roots or a square matrix.
func laPoly(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char || len(a.Dims()) != 2 {
		return nil, c.Errorf("input must be square matrix or vector")
	}
	single := a.Class() == value.Single
	d := a.Dims()
	if a.Numel() == 0 {
		return one(laCast(num(1), single)), nil
	}
	var roots []complex128
	switch {
	case d[0] == 1 || d[1] == 1:
		roots = a.Complex128s()
	case d[0] == d[1]:
		if !a.IsComplex() {
			m, err := toMat(a)
			if err != nil {
				return nil, laErr(c, err)
			}
			p, err := laH(c).CharPoly(m)
			if err != nil {
				return nil, laErr(c, err)
			}
			return one(laCast(laRowF(p), single)), nil
		}
		m, err := toCMat(a)
		if err != nil {
			return nil, laErr(c, err)
		}
		if roots, err = laH(c).CEigVals(m); err != nil {
			return nil, laErr(c, err)
		}
	default:
		return nil, c.Errorf("input must be square matrix or vector")
	}
	p := linalg.Poly(roots)
	if laConjPairs(roots) {
		for i, z := range p {
			p[i] = complex(real(z), 0)
		}
	}
	return one(laPolyOut(p, false, single)), nil
}

// laHorner evaluates the polynomial p at z.
func laHorner(p []complex128, z complex128) complex128 {
	var y complex128
	for _, a := range p {
		y = y*z + a
	}
	return y
}

func laHornerReal(p []float64, x float64) float64 {
	y := 0.0
	for _, a := range p {
		y = y*x + a
	}
	return y
}

// laPolyval implements y = polyval(p, x), polyval(p, x, S, mu) and
// [y, dy] = polyval(p, x, S).
func laPolyval(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 4); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	pa, ok := c.Args[0].(*value.Array)
	if !ok || pa.Class() == value.Char || !laIsVector(pa) {
		return nil, c.Errorf("P must be a numeric floating point vector")
	}
	xa, ok := c.Args[1].(*value.Array)
	if !ok {
		return nil, c.Errorf("X must be a numeric array")
	}
	single := laAnySingle(pa, xa)
	dims := append([]int(nil), xa.Dims()...)
	var mu []float64
	if len(c.Args) == 4 {
		m, err := c.Floats(3)
		if err != nil || len(m) != 2 {
			return nil, c.Errorf("MU must be a two-element vector")
		}
		mu = m
	}
	var y value.Value
	var xr []float64
	if pa.IsComplex() || xa.IsComplex() {
		if c.Nargout == 2 {
			return nil, c.Errorf("error estimates for complex input are not implemented yet")
		}
		p, xs := pa.Complex128s(), xa.Complex128s()
		out := make([]complex128, len(xs))
		tk := ticker{c: c}
		for i, x := range xs {
			if err := tk.add(len(p) + 1); err != nil {
				return nil, err
			}
			if mu != nil {
				x = (x - complex(mu[0], 0)) / complex(mu[1], 0)
			}
			out[i] = laHorner(p, x)
		}
		y = value.Narrow(value.ComplexMatrix(dims, out))
	} else {
		p := pa.Float64s()
		xr = xa.Float64s()
		if mu != nil {
			scaled := make([]float64, len(xr))
			for i, x := range xr {
				scaled[i] = (x - mu[0]) / mu[1]
			}
			xr = scaled
		}
		out := make([]float64, len(xr))
		tk := ticker{c: c}
		for i, x := range xr {
			if err := tk.add(len(p) + 1); err != nil {
				return nil, err
			}
			out[i] = laHornerReal(p, x)
		}
		y = value.New(dims, out)
	}
	y = laCast(y, single)
	if c.Nargout < 2 {
		return one(y), nil
	}
	if len(c.Args) < 3 {
		return nil, c.Errorf("third input is required when requesting a second output")
	}
	s, ok := c.Args[2].(*value.Struct)
	if !ok || !s.Has("R") || !s.Has("normr") || !s.Has("df") {
		return nil, c.Errorf("S input is missing required fields")
	}
	rv, _ := s.Get("R")
	r, err := toMat(rv)
	if err != nil || !r.IsSquare() {
		return nil, c.Errorf("S.R must be a square matrix")
	}
	normr := laOptFloat(s, "normr", 0)
	df := laOptFloat(s, "df", 0)
	n := r.Rows
	if n != pa.Numel() {
		return nil, c.Errorf("S.R does not match the polynomial order")
	}
	rt := r.T()
	dy := make([]float64, len(xr))
	row := linalg.New(n, 1)
	for i, x := range xr {
		pw := 1.0
		for k := n - 1; k >= 0; k-- {
			row.Data[k] = pw
			pw *= x
		}
		z, err := laH(c).ForwardSubst(rt, row)
		if err != nil {
			return nil, laErr(c, err)
		}
		ss := 0.0
		for _, v := range z.Data {
			ss += v * v
		}
		dy[i] = math.Sqrt(1+ss) * normr / math.Sqrt(df)
	}
	return []value.Value{y, laCast(value.New(dims, dy), single)}, nil
}

// laPolyvalm implements polyvalm(p, X): the polynomial evaluated in the
// matrix sense.
func laPolyvalm(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	pa, ok := c.Args[0].(*value.Array)
	if !ok || pa.Class() == value.Char || !laIsVector(pa) {
		return nil, c.Errorf("P must be a vector")
	}
	m, err := laMatArg(c, 1)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("X must be a square matrix")
	}
	single := m.single || pa.Class() == value.Single
	n := m.rows
	if !pa.IsComplex() && !m.isComplex() {
		y := linalg.New(n, n)
		for _, a := range pa.Float64s() {
			if y, err = laH(c).Mul(y, m.re); err != nil {
				return nil, laErr(c, err)
			}
			for i := 0; i < n; i++ {
				y.Data[i+i*n] += a
			}
		}
		return one(laCast(fromMat(y), single)), nil
	}
	x := m.complexMat()
	y := linalg.NewC(n, n)
	for _, a := range pa.Complex128s() {
		if y, err = laH(c).CMul(y, x); err != nil {
			return nil, laErr(c, err)
		}
		for i := 0; i < n; i++ {
			y.Data[i+i*n] += a
		}
	}
	return one(laCast(fromCMat(y), single)), nil
}

// laPolyfit implements p = polyfit(x, y, n), [p, S] = polyfit(...) and
// [p, S, mu] = polyfit(...).
func laPolyfit(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	xa, ok1 := c.Args[0].(*value.Array)
	ya, ok2 := c.Args[1].(*value.Array)
	if !ok1 || !ok2 || xa.Numel() != ya.Numel() || xa.Class() == value.Char || ya.Class() == value.Char {
		return nil, c.Errorf("X and Y must be vectors of the same size")
	}
	na, ok := c.Args[2].(*value.Array)
	if !ok || na.Numel() != 1 || na.IsComplex() || na.Float(0) < 0 || na.Float(0) != math.Trunc(na.Float(0)) || math.IsInf(na.Float(0), 0) {
		return nil, c.Errorf("N must be a non-negative integer")
	}
	if xa.IsComplex() {
		return nil, c.Errorf("complex X is not implemented yet")
	}
	n := int(na.Float(0))
	single := laAnySingle(xa, ya)
	m := xa.Numel()
	x := xa.Float64s()
	var mu []float64
	if c.Nargout == 3 {
		mean := 0.0
		for _, v := range x {
			mean += v
		}
		mean /= float64(m)
		sd := 0.0
		for _, v := range x {
			sd += (v - mean) * (v - mean)
		}
		if m > 1 {
			sd = math.Sqrt(sd / float64(m-1))
		} else {
			sd = 0
		}
		mu = []float64{mean, sd}
		scaled := make([]float64, m)
		for i, v := range x {
			scaled[i] = (v - mean) / sd
		}
		x = scaled
	}
	// Vandermonde matrix, highest power first.
	v := linalg.New(m, n+1)
	for i := 0; i < m; i++ {
		pw := 1.0
		for k := n; k >= 0; k-- {
			v.Data[i+k*m] = pw
			pw *= x[i]
		}
	}
	if ya.IsComplex() {
		if c.Nargout > 1 {
			return nil, c.Errorf("the S output for complex Y is not implemented yet")
		}
		y, _ := linalg.NewCFromData(m, 1, ya.Complex128s())
		p, _, err := laH(c).CLeftDivide(v.ToComplex(), y)
		if err != nil {
			return nil, laErr(c, err)
		}
		return one(laPolyOut(p.Data, false, single)), nil
	}
	y, _ := linalg.NewFromData(m, 1, ya.Float64s())
	p, _, err := laH(c).LeftDivide(v, y)
	if err != nil {
		return nil, laErr(c, err)
	}
	pv := laCast(laRowF(p.Data), single)
	if c.Nargout <= 1 {
		return one(pv), nil
	}
	yf, err := laH(c).Mul(v, p)
	if err != nil {
		return nil, laErr(c, err)
	}
	normr := 0.0
	for i := range yf.Data {
		normr = math.Hypot(normr, yf.Data[i]-y.Data[i])
	}
	_, r, err := laH(c).QR(v, true)
	if err != nil {
		return nil, laErr(c, err)
	}
	var cov value.Value = value.Zeros(value.Double, 0, 0)
	if r.IsSquare() {
		if ri, rc, err := laH(c).Inv(r); err == nil && rc > 0 {
			if cm, err := laH(c).Mul(ri, ri.T()); err == nil {
				cov = fromMat(cm)
			}
		}
	}
	s := value.NewStruct()
	s.Set("yf", value.New(append([]int(nil), ya.Dims()...), yf.Data))
	s.Set("X", fromMat(v))
	s.Set("C", cov)
	s.Set("R", fromMat(r))
	s.Set("df", num(float64(max(0, m-(n+1)))))
	s.Set("normr", num(normr))
	out := []value.Value{pv, s}
	if c.Nargout == 3 {
		out = append(out, laColF(mu))
	}
	return out, nil
}

// laConvFull returns the full convolution of two coefficient vectors.
// poll is called once per element of a and stops the loop when it returns
// an error.
func laConvFull(a, b []complex128, poll func(work int) error) ([]complex128, error) {
	if len(a) == 0 || len(b) == 0 {
		return nil, nil
	}
	if err := allocN(len(a)+len(b)-1, szComplex); err != nil {
		return nil, err
	}
	y := make([]complex128, len(a)+len(b)-1)
	for i, x := range a {
		if err := poll(len(b)); err != nil {
			return nil, err
		}
		if x == 0 {
			continue
		}
		for j, z := range b {
			y[i+j] += x * z
		}
	}
	return y, nil
}

// laConv implements conv(a, b) and conv(a, b, shape).
func laConv(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	a, err1 := laPolyArg(c, 0, "A")
	b, err2 := laPolyArg(c, 1, "B")
	if err1 != nil || err2 != nil || len(a.zs) == 0 || len(b.zs) == 0 {
		return nil, c.Errorf("both arguments A and B must be vectors")
	}
	shape := "full"
	if len(c.Args) == 3 {
		s, ok := laStrOpt(c.Args[2])
		if !ok || (s != "full" && s != "same" && s != "valid") {
			return nil, c.Errorf("SHAPE argument must be \"full\", \"same\", or \"valid\"")
		}
		shape = s
	}
	la, lb := len(a.zs), len(b.zs)
	tk := ticker{c: c}
	y, err := laConvFull(a.zs, b.zs, tk.add)
	if err != nil {
		return nil, err
	}
	// The result takes the orientation of the longer argument (of B when
	// the lengths agree).
	column := b.column
	if la > lb {
		column = a.column
	}
	switch shape {
	case "same":
		if len(y) > 0 {
			start := (len(y) - la + 1) / 2
			y = y[start : start+la]
		}
	case "valid":
		if la >= lb && lb > 0 {
			y = y[lb-1 : la]
		} else {
			y = nil
		}
	}
	return one(laPolyOut(y, column, a.single || b.single)), nil
}

// laConv2 implements the two-dimensional convolution conv2(a, b) and
// conv2(a, b, shape) with shape "full" (default), "same" or "valid".
func laConv2(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	a, ok1 := c.Args[0].(*value.Array)
	b, ok2 := c.Args[1].(*value.Array)
	if !ok1 || !ok2 || a.Class() == value.Char || b.Class() == value.Char || len(a.Dims()) != 2 || len(b.Dims()) != 2 {
		return nil, c.Errorf("arguments must be 2-D numeric matrices")
	}
	shape := "full"
	if len(c.Args) == 3 {
		s, ok := laStrOpt(c.Args[2])
		if !ok || (s != "full" && s != "same" && s != "valid") {
			return nil, c.Errorf("SHAPE type not valid")
		}
		shape = s
	}
	ma, na := a.Dims()[0], a.Dims()[1]
	mb, nb := b.Dims()[0], b.Dims()[1]
	single := a.Class() == value.Single || b.Class() == value.Single
	if ma*na == 0 || mb*nb == 0 {
		return one(laCast(value.Zeros(value.Double, 0, 0), single)), nil
	}
	za, zb := a.Complex128s(), b.Complex128s()
	mf, nf := ma+mb-1, na+nb-1
	if err := allocN(mulInt(mf, nf), 2*szComplex); err != nil {
		return nil, err
	}
	full := make([]complex128, mf*nf)
	tk := ticker{c: c}
	for ja := 0; ja < na; ja++ {
		for ia := 0; ia < ma; ia++ {
			if err := tk.add(mb * nb); err != nil {
				return nil, err
			}
			x := za[ia+ja*ma]
			if x == 0 {
				continue
			}
			for jb := 0; jb < nb; jb++ {
				for ib := 0; ib < mb; ib++ {
					full[(ia+ib)+(ja+jb)*mf] += x * zb[ib+jb*mb]
				}
			}
		}
	}
	r0, c0, mr, nr := 0, 0, mf, nf
	switch shape {
	case "same":
		r0, c0, mr, nr = mb/2, nb/2, ma, na
	case "valid":
		r0, c0, mr, nr = mb-1, nb-1, max(ma-mb+1, 0), max(na-nb+1, 0)
	}
	out := make([]complex128, mr*nr)
	for j := 0; j < nr; j++ {
		for i := 0; i < mr; i++ {
			out[i+j*mr] = full[(i+r0)+(j+c0)*mf]
		}
	}
	return one(laCast(value.Narrow(value.ComplexMatrix([]int{mr, nr}, out)), single)), nil
}

// laDeconv implements [b, r] = deconv(y, a): polynomial division.
func laDeconv(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	y, err1 := laPolyArg(c, 0, "Y")
	a, err2 := laPolyArg(c, 1, "A")
	if err1 != nil || err2 != nil || len(y.zs) == 0 || len(a.zs) == 0 {
		return nil, c.Errorf("Y and A must be vectors")
	}
	single := y.single || a.single
	ly, la := len(y.zs), len(a.zs)
	if a.zs[0] == 0 {
		// deconv divides with filter, which reports the zero pivot.
		return nil, &interp.Error{Message: "filter: the first element of A must be nonzero"}
	}
	rem := slices.Clone(y.zs)
	var b []complex128
	if ly < la {
		b = []complex128{0}
	} else {
		b = make([]complex128, ly-la+1)
		for k := range b {
			q := rem[k] / a.zs[0]
			b[k] = q
			rem[k] = 0
			for j := 1; j < la; j++ {
				rem[k+j] -= q * a.zs[j]
			}
		}
	}
	bv := laPolyOut(b, y.column && len(b) > 1, single)
	if c.Nargout < 2 {
		return one(bv), nil
	}
	return []value.Value{bv, laPolyOut(rem, y.column, single)}, nil
}

// laDeriv differentiates a coefficient vector.
func laDeriv(p []complex128) []complex128 {
	n := len(p) - 1
	if n < 1 {
		return []complex128{0}
	}
	d := make([]complex128, n)
	for i := 0; i < n; i++ {
		d[i] = p[i] * complex(float64(n-i), 0)
	}
	return d
}

// laPolyAdd returns a + s*b for coefficient vectors of any lengths.
func laPolyAdd(a, b []complex128, s complex128) []complex128 {
	n := max(len(a), len(b))
	out := make([]complex128, n)
	for i, z := range a {
		out[n-len(a)+i] += z
	}
	for i, z := range b {
		out[n-len(b)+i] += s * z
	}
	return out
}

// laPolyder implements k = polyder(p), k = polyder(a, b) (derivative of
// the product) and [q, d] = polyder(b, a) (derivative of the quotient).
func laPolyder(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	p, err := laPolyArg(c, 0, "argument")
	if err != nil {
		return nil, err
	}
	if len(p.zs) == 0 {
		return nil, c.Errorf("argument must be a vector")
	}
	if len(c.Args) == 1 {
		if c.Nargout == 2 {
			return nil, c.InvalidCall()
		}
		return one(laPolyOut(laTrimLeading(laDeriv(laTrimLeading(p.zs))), false, p.single)), nil
	}
	a, err := laPolyArg(c, 1, "argument")
	if err != nil {
		return nil, err
	}
	single := p.single || a.single
	pz, az := laTrimLeading(p.zs), laTrimLeading(a.zs)
	if len(pz) == 0 {
		pz = []complex128{0}
	}
	if len(az) == 0 {
		az = []complex128{0}
	}
	dp, da := laDeriv(pz), laDeriv(az)
	tk := ticker{c: c}
	var convErr error
	conv := func(x, y []complex128) []complex128 {
		if convErr != nil {
			return nil
		}
		var r []complex128
		r, convErr = laConvFull(x, y, tk.add)
		return r
	}
	if c.Nargout < 2 {
		k := laPolyAdd(conv(dp, az), conv(pz, da), 1)
		if convErr != nil {
			return nil, convErr
		}
		return one(laPolyOut(laTrimLeading(k), false, single)), nil
	}
	// quotient p/a: (p'a - p a') / a^2
	q := laTrimLeading(laPolyAdd(conv(dp, az), conv(pz, da), -1))
	d := conv(az, az)
	if convErr != nil {
		return nil, convErr
	}
	if len(q) == 1 && q[0] == 0 {
		d = []complex128{1}
	}
	return []value.Value{laPolyOut(q, false, single), laPolyOut(d, false, single)}, nil
}

// laPolyint implements polyint(p): the integral with a zero constant term
// (an optional second argument supplies the constant).
func laPolyint(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	p, err := laPolyArg(c, 0, "argument")
	if err != nil {
		return nil, err
	}
	var k complex128
	if len(c.Args) == 2 {
		if k, err = value.ScalarComplex(c.Args[1]); err != nil {
			return nil, c.Errorf("constant of integration must be a scalar")
		}
	}
	n := len(p.zs)
	if n == 0 {
		return one(laCast(value.Zeros(value.Double, 0, 0), p.single)), nil
	}
	out := make([]complex128, n+1)
	for i, z := range p.zs {
		out[i] = z / complex(float64(n-i), 0)
	}
	out[n] = k
	return one(laPolyOut(out, false, p.single)), nil
}
