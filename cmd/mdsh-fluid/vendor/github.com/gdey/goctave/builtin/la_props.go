package builtin

import (
	"math"
	"math/cmplx"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Matrix properties and solvers: det, inv, trace, kron, norm, vecnorm,
// cond, rcond, rank, null, orth, pinv, rref, linsolve, compan and the
// structure predicates.

func registerLaProps(in *interp.Interp) {
	regM(in, laDet, "det")
	regM(in, laInv, "inv", "inverse")
	regM(in, laTrace, "trace")
	regM(in, laKron, "kron")
	regM(in, laNorm, "norm")
	regM(in, laVecnorm, "vecnorm")
	regM(in, laCond, "cond")
	regM(in, laRcond, "rcond")
	regM(in, laRank, "rank")
	regM(in, laNull, "null")
	regM(in, laOrth, "orth")
	regM(in, laPinv, "pinv")
	regM(in, laRref, "rref")
	regM(in, laLinsolve, "linsolve")
	regM(in, laCompan, "compan")
	regM(in, laIsSymmetric, "issymmetric", "ishermitian")
	regM(in, laIsDefinite, "isdefinite")
	regM(in, laIsShape, "isdiag", "istriu", "istril")
	regM(in, laIsBanded, "isbanded")
	in.MarkNonRetaining("issymmetric", "ishermitian", "isdefinite", "isdiag", "istriu", "istril", "isbanded")
}

// laDet implements d = det(A) and [d, rcond] = det(A).
func laDet(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("A must be a square matrix")
	}
	var d value.Value
	rc := math.Inf(1)
	if m.isComplex() {
		z, err := laH(c).CDet(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		d = value.Narrow(value.Complex(real(z), imag(z)))
		if c.Nargout == 2 && m.rows > 0 {
			f, err := laH(c).CLUFactor(m.cx)
			if err != nil {
				return nil, laErr(c, err)
			}
			rc = f.RCond(linalg.CNorm1(m.cx))
		}
	} else {
		f, err := laH(c).LUFactor(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		x, err := f.Det()
		if err != nil {
			return nil, laErr(c, err)
		}
		if m.single {
			// Single precision input is eliminated in single precision,
			// so rounding shows as it does in Octave (det(single([1 2; 3
			// 4])) is not exactly -2).
			x = laDet32(m.v.(*value.Array).Float64s(), m.rows)
		}
		d = num(x)
		if m.rows > 0 {
			rc = f.RCond(linalg.Norm1(m.re))
		}
	}
	return laOuts(c, m.out(d), m.out(num(rc))), nil
}

// laDet32 is the determinant by Gaussian elimination with partial
// pivoting carried out in float32 on column-major data.
func laDet32(xs []float64, n int) float64 {
	a := make([]float32, len(xs))
	for i, x := range xs {
		a[i] = float32(x)
	}
	det := float32(1)
	for k := 0; k < n; k++ {
		p := k
		for i := k + 1; i < n; i++ {
			if math.Abs(float64(a[i+k*n])) > math.Abs(float64(a[p+k*n])) {
				p = i
			}
		}
		if a[p+k*n] == 0 {
			return 0
		}
		if p != k {
			for j := 0; j < n; j++ {
				a[k+j*n], a[p+j*n] = a[p+j*n], a[k+j*n]
			}
			det = -det
		}
		for i := k + 1; i < n; i++ {
			l := a[i+k*n] / a[k+k*n]
			for j := k + 1; j < n; j++ {
				a[i+j*n] -= l * a[k+j*n]
			}
		}
		det *= a[k+k*n]
	}
	return float64(det)
}

// laInv implements x = inv(A) and [x, rcond] = inv(A).
func laInv(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	m, err := laMatVal(c, c.Args[0])
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("A must be a square matrix")
	}
	var x value.Value
	var rc float64
	if m.isComplex() {
		r, rcond, err := laH(c).CInv(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		x, rc = fromCMat(r), rcond
	} else {
		r, rcond, err := laH(c).Inv(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		x, rc = fromMat(r), rcond
	}
	// A scalar is inverted by plain division: no warning for inv(0).
	if c.Nargout < 2 && (rc < linalg.Eps || math.IsNaN(rc)) && m.rows > 1 {
		c.Interp.Warn("Octave:singular-matrix", singularMsg)
	}
	if m.rows == 0 {
		rc = math.Inf(1)
	}
	x = m.out(x)
	// The inverse of a diagonal matrix is a diagonal matrix.
	if src, ok := c.Args[0].(*value.Array); ok && src.IsDiagMatrix() {
		if xa, ok := x.(*value.Array); ok {
			x = value.MarkDiagMatrix(xa)
		}
	}
	return laOuts(c, x, m.out(num(rc))), nil
}

// laTrace implements trace(A).
func laTrace(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok {
		return nil, c.Errorf("wrong type argument '%s'", value.TypeName(c.Args[0]))
	}
	d := a.Dims()
	if len(d) != 2 {
		return nil, c.Errorf("only valid on 2-D objects")
	}
	if a.Numel() == 0 {
		return one(num(0)), nil
	}
	// Octave 11 sums the main diagonal of any 2-D array.
	n, ld := min(d[0], d[1]), d[0]
	if a.IsComplex() {
		zs := a.Complex128s()
		var s complex128
		for i := 0; i < n; i++ {
			s += zs[i+i*ld]
		}
		return one(laCast(value.Narrow(value.Complex(real(s), imag(s))), a.Class() == value.Single)), nil
	}
	xs := a.Float64s()
	s := 0.0
	for i := 0; i < n; i++ {
		s += xs[i+i*ld]
	}
	if cl := a.Class(); cl.IsInteger() || cl == value.Single {
		v, err := value.Convert(num(s), cl)
		return one(v), err
	}
	return one(num(s)), nil
}

// laKron implements the n-ary Kronecker product.
func laKron(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	acc, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	single := acc.single
	for i := 1; i < len(c.Args); i++ {
		b, err := laMatArg(c, i)
		if err != nil {
			return nil, err
		}
		single = single || b.single
		next := &laM{rows: mulInt(acc.rows, b.rows), cols: mulInt(acc.cols, b.cols)}
		if err := allocDims(szComplex, next.rows, next.cols); err != nil {
			return nil, err
		}
		if acc.isComplex() || b.isComplex() {
			ca, cb := acc.complexMat(), b.complexMat()
			r := linalg.NewC(next.rows, next.cols)
			tk := ticker{c: c}
			for ja := 0; ja < ca.Cols; ja++ {
				for ia := 0; ia < ca.Rows; ia++ {
					if err := tk.add(cb.Rows * cb.Cols); err != nil {
						return nil, err
					}
					z := ca.Data[ia+ja*ca.Rows]
					for jb := 0; jb < cb.Cols; jb++ {
						for ib := 0; ib < cb.Rows; ib++ {
							r.Data[(ia*cb.Rows+ib)+(ja*cb.Cols+jb)*r.Rows] = z * cb.Data[ib+jb*cb.Rows]
						}
					}
				}
			}
			next.cx = r
		} else {
			r, err := laH(c).Kron(acc.re, b.re)
			if err != nil {
				return nil, laErr(c, err)
			}
			next.re = r
		}
		acc = next
	}
	var r value.Value
	if acc.isComplex() {
		r = fromCMat(acc.cx)
	} else {
		r = fromMat(acc.re)
	}
	return one(laCast(r, single)), nil
}

// laNormKind is a parsed P argument of norm.
type laNormKind struct {
	p   float64
	fro bool
}

func laParseNormP(c *interp.Call, v value.Value) (laNormKind, error) {
	if s, ok := laStrOpt(v); ok {
		switch s {
		case "fro":
			return laNormKind{p: 2, fro: true}, nil
		case "inf":
			return laNormKind{p: math.Inf(1)}, nil
		case "-inf":
			return laNormKind{p: math.Inf(-1)}, nil
		}
		return laNormKind{}, c.Errorf("unrecognized option: %s", s)
	}
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() {
		return laNormKind{}, c.Errorf("P must be a real scalar or a string")
	}
	return laNormKind{p: a.Float(0)}, nil
}

// laAbs returns |x| of every element of a matrix argument.
func (m *laM) abs() []float64 {
	if m.cx == nil {
		return m.re.Data
	}
	out := make([]float64, len(m.cx.Data))
	for i, z := range m.cx.Data {
		out[i] = cmplx.Abs(z)
	}
	return out
}

// laNorm implements norm(A), norm(A, p) and norm(A, p, opt).
func laNorm(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !(a.Class().IsFloat() || a.Class() == value.Logical) {
		// Octave reports the internal helper's name here.
		return nil, &interp.Error{Message: "xnorm: wrong type argument '" + mathTypeName(c.Args[0]) + "'"}
	}
	if len(a.Dims()) != 2 {
		return nil, c.Errorf("only valid for 2-D objects")
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	kind := laNormKind{p: 2}
	opt := ""
	args := c.Args[1:]
	if len(args) > 0 {
		if s, ok := laStrOpt(args[len(args)-1]); ok && (s == "rows" || s == "columns" || s == "cols") {
			opt = s
			args = args[:len(args)-1]
		}
	}
	if len(args) > 1 {
		return nil, c.Errorf("unrecognized option")
	}
	if len(args) == 1 {
		if kind, err = laParseNormP(c, args[0]); err != nil {
			return nil, err
		}
	}
	if opt != "" {
		abs := m.abs()
		if opt == "rows" {
			out := make([]float64, m.rows)
			row := make([]float64, m.cols)
			for i := range out {
				for j := range row {
					row[j] = abs[i+j*m.rows]
				}
				out[i] = linalg.VecNorm(row, kind.p)
			}
			return one(m.out(laColF(out))), nil
		}
		out := make([]float64, m.cols)
		for j := range out {
			out[j] = linalg.VecNorm(abs[j*m.rows:(j+1)*m.rows], kind.p)
		}
		return one(m.out(laRowF(out))), nil
	}
	r, err := laNormValue(c, m, kind)
	if err != nil {
		return nil, err
	}
	return one(m.out(num(r))), nil
}

// laNormValue computes a vector or matrix norm.
func laNormValue(c *interp.Call, m *laM, kind laNormKind) (float64, error) {
	if m.rows*m.cols == 0 {
		return 0, nil
	}
	if m.rows == 1 || m.cols == 1 {
		return linalg.VecNorm(m.abs(), kind.p), nil
	}
	switch {
	case kind.fro:
		if m.isComplex() {
			return linalg.CNormFro(m.cx), nil
		}
		return linalg.NormFro(m.re), nil
	case kind.p == 1:
		if m.isComplex() {
			return linalg.CNorm1(m.cx), nil
		}
		return linalg.Norm1(m.re), nil
	case math.IsInf(kind.p, 1):
		if m.isComplex() {
			return linalg.CNormInf(m.cx), nil
		}
		return linalg.NormInf(m.re), nil
	case kind.p == 2:
		for _, x := range m.abs() {
			if math.IsNaN(x) {
				return math.NaN(), nil
			}
		}
		for _, x := range m.abs() {
			if math.IsInf(x, 0) {
				return math.Inf(1), nil
			}
		}
		var r float64
		var err error
		if m.isComplex() {
			r, err = laH(c).CNorm2(m.cx)
		} else {
			r, err = laH(c).Norm2(m.re)
		}
		return r, laErr(c, err)
	}
	if m.isComplex() || !(kind.p > 1) {
		return 0, c.Errorf("matrix p-norm is only implemented for p = 1, 2, Inf and \"fro\"")
	}
	return laMatPNorm(m.re.Data, m.rows, m.cols, kind.p), nil
}

// laMatPNorm estimates the induced matrix p-norm (1 < p < Inf) of a real
// column-major matrix with the nonlinear power method (Boyd / Higham):
// x is replaced by the dual vector of A'*dual(A*x) until the norm stops
// growing.
func laMatPNorm(a []float64, rows, cols int, p float64) float64 {
	q := p / (p - 1)
	// dual returns the vector d with |d_i| = |v_i|^(e-1), sign(d_i) =
	// sign(v_i), scaled to unit norm in the conjugate exponent.
	dual := func(v []float64, e float64) []float64 {
		d := make([]float64, len(v))
		mx := 0.0
		for _, x := range v {
			mx = math.Max(mx, math.Abs(x))
		}
		if mx == 0 {
			return d
		}
		for i, x := range v {
			d[i] = math.Copysign(math.Pow(math.Abs(x)/mx, e-1), x)
		}
		conj := e / (e - 1)
		if n := linalg.VecNorm(d, conj); n > 0 {
			for i := range d {
				d[i] /= n
			}
		}
		return d
	}
	// Start from the column with the largest p-norm.
	best, bestNorm := 0, -1.0
	for j := 0; j < cols; j++ {
		if n := linalg.VecNorm(a[j*rows:(j+1)*rows], p); n > bestNorm {
			best, bestNorm = j, n
		}
	}
	x := make([]float64, cols)
	x[best] = 1
	y := make([]float64, rows)
	z := make([]float64, cols)
	gamma := 0.0
	for iter := 0; iter < 512; iter++ {
		for i := range y {
			y[i] = 0
		}
		for j := 0; j < cols; j++ {
			if x[j] == 0 {
				continue
			}
			for i := 0; i < rows; i++ {
				y[i] += a[i+j*rows] * x[j]
			}
		}
		g := linalg.VecNorm(y, p)
		dy := dual(y, p)
		for j := 0; j < cols; j++ {
			s := 0.0
			for i := 0; i < rows; i++ {
				s += a[i+j*rows] * dy[i]
			}
			z[j] = s
		}
		zx := 0.0
		for j := range z {
			zx += z[j] * x[j]
		}
		done := iter > 0 && (linalg.VecNorm(z, q) <= zx*(1+4*linalg.Eps) || g <= gamma*(1+4*linalg.Eps))
		gamma = math.Max(gamma, g)
		if done || g == 0 {
			break
		}
		x = dual(z, q)
	}
	return gamma
}

// laVecnorm implements vecnorm(A), vecnorm(A, p) and vecnorm(A, p, dim).
func laVecnorm(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !a.Class().IsFloat() {
		return nil, c.Errorf("A must be a floating point array")
	}
	p := 2.0
	if len(c.Args) >= 2 {
		pv, ok := c.Args[1].(*value.Array)
		if !ok || pv.Numel() != 1 || pv.IsComplex() || !(pv.Float(0) > 0) {
			return nil, c.Errorf("P must be positive real scalar or Inf")
		}
		p = pv.Float(0)
	}
	dim := 0
	if len(c.Args) == 3 {
		dv, ok := c.Args[2].(*value.Array)
		if !ok || dv.Numel() != 1 || dv.Float(0) < 1 || dv.Float(0) != math.Trunc(dv.Float(0)) {
			return nil, c.Errorf("DIM must be a positive integer")
		}
		dim = int(dv.Float(0))
	}
	var abs []float64
	if a.IsComplex() {
		zs := a.Complex128s()
		abs = make([]float64, len(zs))
		for i, z := range zs {
			abs[i] = cmplx.Abs(z)
		}
	} else {
		abs = a.Float64s()
	}
	src := value.New(append([]int(nil), a.Dims()...), abs)
	r, err := value.ReduceDim(src, dim, func(xs []float64) float64 { return linalg.VecNorm(xs, p) })
	if err != nil {
		return nil, laErr(c, err)
	}
	return one(laCast(r, a.Class() == value.Single)), nil
}

// laCond implements cond(A) and cond(A, p).
func laCond(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	kind := laNormKind{p: 2}
	if len(c.Args) == 2 {
		if kind, err = laParseNormP(c, c.Args[1]); err != nil {
			return nil, err
		}
	}
	if m.rows*m.cols == 0 {
		return one(m.out(num(0))), nil
	}
	if !laFinite(m.abs()) {
		return nil, c.Errorf("A must not contain Inf or NaN values")
	}
	if kind.p == 2 && !kind.fro && !m.isComplex() {
		r, err := laH(c).Cond(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		return one(m.out(num(r))), nil
	}
	if !m.isSquare() {
		if kind.p == 2 && !kind.fro {
			return nil, c.Errorf("2-norm condition of a rectangular complex matrix is not implemented yet")
		}
		return nil, c.Errorf("A must be a square matrix if P != 2")
	}
	na, err := laNormValue(c, m, kind)
	if err != nil {
		return nil, err
	}
	inv := &laM{rows: m.rows, cols: m.cols}
	var rc float64
	if m.isComplex() {
		inv.cx, rc, err = laH(c).CInv(m.cx)
	} else {
		inv.re, rc, err = laH(c).Inv(m.re)
	}
	if err != nil {
		return nil, laErr(c, err)
	}
	if rc == 0 {
		return one(m.out(num(math.Inf(1)))), nil
	}
	ni, err := laNormValue(c, inv, kind)
	if err != nil {
		return nil, err
	}
	return one(m.out(num(na * ni))), nil
}

// laRcond implements rcond(A), the 1-norm reciprocal condition estimate.
func laRcond(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("A must be a square matrix")
	}
	if m.rows == 0 {
		return one(m.out(num(math.Inf(1)))), nil
	}
	abs := m.abs()
	for _, x := range abs {
		if math.IsNaN(x) {
			return one(m.out(num(math.NaN()))), nil
		}
	}
	if !laFinite(abs) {
		return one(m.out(num(0))), nil
	}
	var rc float64
	if m.isComplex() {
		f, err := laH(c).CLUFactor(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		rc = f.RCond(linalg.CNorm1(m.cx))
	} else {
		f, err := laH(c).LUFactor(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		rc = f.RCond(linalg.Norm1(m.re))
	}
	return one(m.out(num(rc))), nil
}

// laTolArg reads the optional tolerance argument i (-1 selects the
// default of the kernel).
func laTolArg(c *interp.Call, i int) (float64, error) {
	if len(c.Args) <= i {
		return -1, nil
	}
	a, ok := c.Args[i].(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() || a.Class() == value.Char {
		return 0, c.Errorf("TOL must be a real scalar")
	}
	return a.Float(0), nil
}

// laRank implements rank(A) and rank(A, tol).
func laRank(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	tol, err := laTolArg(c, 1)
	if err != nil {
		return nil, err
	}
	if m.rows*m.cols == 0 {
		return one(num(0)), nil
	}
	r, err := laH(c).Rank(m.re, tol)
	if err != nil {
		return nil, laErr(c, err)
	}
	return one(num(float64(r))), nil
}

// laNull implements null(A) and null(A, tol).
func laNull(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	tol, err := laTolArg(c, 1)
	if err != nil {
		return nil, err
	}
	if m.rows*m.cols == 0 {
		return one(m.out(value.Zeros(value.Double, 0, 0))), nil
	}
	z, err := laH(c).Null(m.re, tol)
	if err != nil {
		return nil, laErr(c, err)
	}
	if z.Cols == 0 {
		z = linalg.New(m.cols, 0)
	}
	for i, x := range z.Data {
		if math.Abs(x) < linalg.Eps {
			z.Data[i] = 0
		}
	}
	return one(m.out(fromMat(z))), nil
}

// laOrth implements orth(A) and orth(A, tol).
func laOrth(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	tol, err := laTolArg(c, 1)
	if err != nil {
		return nil, err
	}
	if m.rows*m.cols == 0 {
		return one(m.out(value.Zeros(value.Double, 0, 0))), nil
	}
	q, err := laH(c).Orth(m.re, tol)
	if err != nil {
		return nil, laErr(c, err)
	}
	if q.Cols == 0 {
		q = linalg.New(m.rows, 0)
	}
	return one(m.out(fromMat(q))), nil
}

// laPinv implements pinv(A) and pinv(A, tol).
func laPinv(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	tol, err := laTolArg(c, 1)
	if err != nil {
		return nil, err
	}
	if m.rows*m.cols == 0 {
		return one(m.out(value.Zeros(value.Double, m.cols, m.rows))), nil
	}
	p, err := laH(c).Pinv(m.re, tol)
	if err != nil {
		return nil, laErr(c, err)
	}
	return one(m.out(fromMat(p))), nil
}

// laRref implements [r, k] = rref(A, tol): the reduced row echelon form
// by Gauss-Jordan elimination with partial pivoting, and the pivot
// columns.
func laRref(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	rows, cols := m.rows, m.cols
	a := m.re.Clone()
	tol := linalg.Eps * float64(max(rows, cols)) * linalg.NormInf(a)
	if len(c.Args) == 2 {
		if tol, err = laTolArg(c, 1); err != nil {
			return nil, err
		}
	}
	var pivots []float64
	r := 0
	for j := 0; j < cols && r < rows; j++ {
		p, best := r, 0.0
		for i := r; i < rows; i++ {
			if x := math.Abs(a.Data[i+j*rows]); x > best {
				p, best = i, x
			}
		}
		if best <= tol {
			for i := r; i < rows; i++ {
				a.Data[i+j*rows] = 0
			}
			continue
		}
		pivots = append(pivots, float64(j+1))
		if p != r {
			for k := j; k < cols; k++ {
				a.Data[p+k*rows], a.Data[r+k*rows] = a.Data[r+k*rows], a.Data[p+k*rows]
			}
		}
		piv := a.Data[r+j*rows]
		for k := j; k < cols; k++ {
			a.Data[r+k*rows] /= piv
		}
		for i := 0; i < rows; i++ {
			if i == r {
				continue
			}
			f := a.Data[i+j*rows]
			if f == 0 {
				continue
			}
			for k := j; k < cols; k++ {
				a.Data[i+k*rows] -= f * a.Data[r+k*rows]
			}
		}
		r++
	}
	return laOuts(c, m.out(fromMat(a)), laRowF(pivots)), nil
}

// laLinsolve implements x = linsolve(A, b), linsolve(A, b, opts) (only the
// TRANSA option changes the result) and [x, r] = linsolve(...).
func laLinsolve(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	a, b := c.Args[0], c.Args[1]
	for _, v := range []value.Value{a, b} {
		arr, ok := v.(*value.Array)
		if !ok || !(arr.Class().IsFloat() || arr.Class() == value.Logical) {
			return nil, c.Errorf("A and B must be numeric")
		}
	}
	if len(c.Args) == 3 {
		if _, ok := c.Args[2].(*value.Struct); !ok {
			return nil, c.Errorf("OPTS must be a structure")
		}
		if laOptFloat(c.Args[2], "TRANSA", 0) != 0 {
			t, err := value.CTranspose(a)
			if err != nil {
				return nil, laErr(c, err)
			}
			a = t
		}
	}
	if value.Rows(a) != value.Rows(b) {
		return nil, c.Errorf("A and B must have the same number of rows")
	}
	var x value.Value
	var err error
	if c.Nargout == 2 {
		x, _, err = matDivide(laH(c), true, a, b)
	} else if a.Numel() == 1 {
		x, err = value.Binary(value.OpLeftDiv, a, b)
	} else {
		x, err = c.Interp.Binary(value.OpLeftDiv, a, b)
	}
	if err != nil {
		return nil, laErr(c, err)
	}
	if c.Nargout < 2 {
		return one(x), nil
	}
	rc := 0.0
	if value.Rows(a) == value.Cols(a) {
		out, err := laRcond(&interp.Call{Interp: c.Interp, Name: c.Name, Args: []value.Value{a}, Nargout: 1})
		if err != nil {
			return nil, err
		}
		rc, _ = value.ScalarFloat(out[0])
	}
	return []value.Value{x, num(rc)}, nil
}

// laCompan implements compan(c), the companion matrix of a polynomial.
func laCompan(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !laIsVector(a) || a.Numel() == 0 || a.Class() == value.Char {
		return nil, c.Errorf("C must be a vector")
	}
	zs := a.Complex128s()
	n := len(zs) - 1
	r := linalg.NewC(n, n)
	for j := 0; j < n; j++ {
		r.Set(0, j, -zs[j+1]/zs[0])
		if j+1 < n {
			r.Set(j+1, j, 1)
		}
	}
	return one(laCast(fromCMat(r), a.Class() == value.Single)), nil
}

// laPredArg returns the complex data of a 2-d numeric or logical array.
func laPredArg(v value.Value) (zs []complex128, rows, cols int, ok bool) {
	a, isArr := v.(*value.Array)
	if !isArr || a.Class() == value.Char {
		return nil, 0, 0, false
	}
	d := a.Dims()
	if len(d) != 2 {
		return nil, 0, 0, false
	}
	return a.Complex128s(), d[0], d[1], true
}

// laIsSymmetric implements issymmetric(A, tol) and ishermitian(A, tol),
// including the "skew" / "nonskew" option.
func laIsSymmetric(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	herm := c.Name == "ishermitian"
	tol, skew := 0.0, false
	if len(c.Args) == 2 {
		if s, ok := laStrOpt(c.Args[1]); ok {
			switch s {
			case "skew":
				skew = true
			case "nonskew":
			default:
				return nil, c.Errorf("second argument must be a nonnegative scalar or one of \"skew\", \"nonskew\"")
			}
		} else {
			a, ok := c.Args[1].(*value.Array)
			if !ok || a.Numel() != 1 || a.IsComplex() || !(a.Float(0) >= 0) {
				return nil, c.Errorf("TOL must be a scalar >= 0")
			}
			tol = a.Float(0)
		}
	}
	zs, rows, cols, ok := laPredArg(c.Args[0])
	if !ok || rows != cols {
		return one(boolVal(false)), nil
	}
	n := rows
	other := func(i, j int) complex128 {
		z := zs[j+i*n]
		if herm {
			z = cmplx.Conj(z)
		}
		if skew {
			z = -z
		}
		return z
	}
	if tol == 0 {
		for j := 0; j < n; j++ {
			for i := 0; i < n; i++ {
				if zs[i+j*n] != other(i, j) {
					return one(boolVal(false)), nil
				}
			}
		}
		return one(boolVal(true)), nil
	}
	// norm(A - A.', inf) / norm(A, inf) <= tol
	diff, full := 0.0, 0.0
	for i := 0; i < n; i++ {
		d, f := 0.0, 0.0
		for j := 0; j < n; j++ {
			d += cmplx.Abs(zs[i+j*n] - other(i, j))
			f += cmplx.Abs(zs[i+j*n])
		}
		if math.IsNaN(d) {
			return one(boolVal(false)), nil
		}
		diff, full = max(diff, d), max(full, f)
	}
	return one(boolVal(diff == 0 || diff/full <= tol)), nil
}

// laIsDefinite implements isdefinite(A, tol): true when the Hermitian
// matrix A - tol*I has a Cholesky factorisation.
func laIsDefinite(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !(a.Class().IsFloat() || a.Class() == value.Logical) {
		return nil, c.Errorf("A must be a Hermitian matrix")
	}
	if len(a.Dims()) != 2 || a.Dims()[0] != a.Dims()[1] {
		return one(boolVal(false)), nil
	}
	if a.IsComplex() {
		return nil, laNoComplex(c)
	}
	m, err := toMat(a)
	if err != nil {
		return nil, laErr(c, err)
	}
	if !linalg.IsSymmetric(m, 0) {
		return one(boolVal(false)), nil
	}
	tol := 100 * linalg.Eps * linalg.NormFro(m)
	if len(c.Args) == 2 {
		if tol, err = laTolArg(c, 1); err != nil {
			return nil, err
		}
	}
	s := m.Clone()
	for i := 0; i < s.Rows; i++ {
		s.Data[i+i*s.Rows] -= tol
	}
	_, err = laH(c).Cholesky(s)
	return one(boolVal(err == nil)), nil
}

// laIsShape implements isdiag, istriu and istril.
func laIsShape(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	zs, rows, _, ok := laPredArg(c.Args[0])
	if !ok {
		return one(boolVal(false)), nil
	}
	checkLower := c.Name != "istril" // elements below the diagonal must vanish
	checkUpper := c.Name != "istriu"
	for k, z := range zs {
		if z == 0 || rows == 0 {
			continue
		}
		i, j := k%rows, k/rows
		if (i > j && checkLower) || (i < j && checkUpper) {
			return one(boolVal(false)), nil
		}
	}
	return one(boolVal(true)), nil
}

// laIsBanded implements isbanded(A, lower, upper).
func laIsBanded(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	lo, err1 := c.Float(1)
	up, err2 := c.Float(2)
	if err1 != nil || err2 != nil || lo < 0 || up < 0 || lo != math.Trunc(lo) || up != math.Trunc(up) {
		return nil, c.Errorf("LOWER and UPPER must be non-negative integers")
	}
	zs, rows, _, ok := laPredArg(c.Args[0])
	if !ok {
		return one(boolVal(false)), nil
	}
	for k, z := range zs {
		if z == 0 || rows == 0 {
			continue
		}
		i, j := k%rows, k/rows
		if float64(i-j) > lo || float64(j-i) > up {
			return one(boolVal(false)), nil
		}
	}
	return one(boolVal(true)), nil
}
