package linalg

import "math"

// LUFact is a compact LU factorisation with partial (row) pivoting of an
// m-by-n matrix: P*A = L*U.
type LUFact struct {
	// LU holds U on and above the diagonal and the multipliers of the unit
	// lower-triangular L below it.
	LU *Mat
	// Perm is the row permutation: row i of P*A is row Perm[i] of A.
	Perm []int
	// Sign is the sign of the permutation (+1 or -1).
	Sign int
	// ZeroPivot is true when an exactly zero pivot was met (U is singular).
	ZeroPivot bool
}

// LUFactor computes the LU factorisation with partial pivoting of a (any shape).
func LUFactor(a *Mat) (*LUFact, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	if useGonum() && !a.IsEmpty() && a.allFinite() {
		if f, ok := luFactorGonum(a); ok {
			return f, nil
		}
	}
	return luFactorNative(a), nil
}

// luFactorNative is the package's own right-looking LU with partial pivoting.
func luFactorNative(a *Mat) *LUFact {
	m, n := a.Rows, a.Cols
	lu := a.Clone()
	f := &LUFact{LU: lu, Perm: make([]int, m), Sign: 1}
	for i := range f.Perm {
		f.Perm[i] = i
	}
	d := lu.Data
	k := min(m, n)
	for c := 0; c < k; c++ {
		colc := d[c*m : (c+1)*m]
		p, best := c, math.Abs(colc[c])
		for i := c + 1; i < m; i++ {
			if v := math.Abs(colc[i]); v > best {
				p, best = i, v
			}
		}
		if p != c {
			for j := 0; j < n; j++ {
				d[c+j*m], d[p+j*m] = d[p+j*m], d[c+j*m]
			}
			f.Perm[c], f.Perm[p] = f.Perm[p], f.Perm[c]
			f.Sign = -f.Sign
		}
		piv := colc[c]
		if piv == 0 {
			f.ZeroPivot = true
			continue
		}
		for i := c + 1; i < m; i++ {
			colc[i] /= piv
		}
		for j := c + 1; j < n; j++ {
			colj := d[j*m : (j+1)*m]
			t := colj[c]
			for i := c + 1; i < m; i++ {
				colj[i] -= colc[i] * t
			}
		}
	}
	return f
}

// L returns the m-by-min(m,n) unit lower-trapezoidal factor.
func (f *LUFact) L() *Mat {
	m, n := f.LU.Rows, f.LU.Cols
	k := min(m, n)
	l := New(m, k)
	for j := 0; j < k; j++ {
		l.Data[j+j*m] = 1
		for i := j + 1; i < m; i++ {
			l.Data[i+j*m] = f.LU.Data[i+j*m]
		}
	}
	return l
}

// U returns the min(m,n)-by-n upper-trapezoidal factor.
func (f *LUFact) U() *Mat {
	m, n := f.LU.Rows, f.LU.Cols
	k := min(m, n)
	u := New(k, n)
	for j := 0; j < n; j++ {
		for i := 0; i <= j && i < k; i++ {
			u.Data[i+j*k] = f.LU.Data[i+j*m]
		}
	}
	return u
}

// P returns the m-by-m permutation matrix with P*A = L*U.
func (f *LUFact) P() *Mat {
	return PermMatrix(f.Perm)
}

// PermMatrix returns the matrix P with P(i, perm[i]) = 1, so that row i of
// P*A is row perm[i] of A. Out-of-range entries are ignored.
func PermMatrix(perm []int) *Mat {
	m := len(perm)
	p := New(m, m)
	for i, pi := range perm {
		if pi >= 0 && pi < m {
			p.Data[i+pi*m] = 1
		}
	}
	return p
}

// LU returns the factors of Octave's [L, U, P] = lu(A): L is m-by-k unit
// lower trapezoidal, U is k-by-n upper trapezoidal (k = min(m,n)), P is the
// m-by-m permutation matrix with P*A = L*U, and perm is the same permutation
// as a vector (row i of P*A is row perm[i] of A). For the two-output form
// [L, U] = lu(A) the caller uses P'*L.
func LU(a *Mat) (l, u, p *Mat, perm []int, err error) {
	f, err := LUFactor(a)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return f.L(), f.U(), f.P(), f.Perm, nil
}

// Det returns the determinant of the factored square matrix.
func (f *LUFact) Det() (float64, error) {
	n := f.LU.Rows
	if n != f.LU.Cols {
		return 0, ErrNotSquare
	}
	d := float64(f.Sign)
	for i := 0; i < n; i++ {
		d *= f.LU.Data[i+i*n]
	}
	return d, nil
}

// solveInPlace overwrites the n-by-k right-hand side b with A\b.
func (f *LUFact) solveInPlace(b *Mat) {
	n := f.LU.Rows
	lu := f.LU.Data
	tmp := make([]float64, n)
	// The gonum triangular solves skip zero entries of the solution, which
	// is only exact for finite factors; a zero pivot or non-finite data go
	// through the native loops, where Inf and NaN arise as the arithmetic
	// dictates.
	viaBLAS := useGonum() && !f.ZeroPivot && n > 0 && b.Cols > 0 && finiteSlice(lu) && b.allFinite()
	var saved []float64
	if viaBLAS {
		saved = append(saved, b.Data...)
		for j := 0; j < b.Cols; j++ {
			x := b.col(j)
			for i, p := range f.Perm {
				tmp[i] = x[p]
			}
			copy(x, tmp)
		}
		if luSolveGonum(lu, n, b) {
			return
		}
		copy(b.Data, saved)
	}
	for j := 0; j < b.Cols; j++ {
		x := b.col(j)
		for i, p := range f.Perm {
			tmp[i] = x[p]
		}
		copy(x, tmp)
		for c := 0; c < n; c++ { // L*y = Pb, unit diagonal
			t := x[c]
			col := lu[c*n : (c+1)*n]
			for i := c + 1; i < n; i++ {
				x[i] -= col[i] * t
			}
		}
		for c := n - 1; c >= 0; c-- { // U*x = y
			col := lu[c*n : (c+1)*n]
			x[c] /= col[c]
			t := x[c]
			for i := 0; i < c; i++ {
				x[i] -= col[i] * t
			}
		}
	}
}

// solveTVec overwrites x with A'\x (used by the condition estimator).
func (f *LUFact) solveTVec(x []float64) {
	n := f.LU.Rows
	lu := f.LU.Data
	for c := 0; c < n; c++ { // U'*y = x
		col := lu[c*n : (c+1)*n]
		s := x[c]
		for i := 0; i < c; i++ {
			s -= col[i] * x[i]
		}
		x[c] = s / col[c]
	}
	for c := n - 1; c >= 0; c-- { // L'*z = y
		col := lu[c*n : (c+1)*n]
		s := x[c]
		for i := c + 1; i < n; i++ {
			s -= col[i] * x[i]
		}
		x[c] = s
	}
	tmp := make([]float64, n)
	for i, p := range f.Perm {
		tmp[p] = x[i]
	}
	copy(x, tmp)
}

// Solve returns A\b for the factored square matrix. A zero pivot produces
// Inf/NaN entries, exactly as the arithmetic dictates.
func (f *LUFact) Solve(b *Mat) (*Mat, error) {
	if err := checkMats(b); err != nil {
		return nil, err
	}
	n := f.LU.Rows
	if n != f.LU.Cols {
		return nil, ErrNotSquare
	}
	if b.Rows != n {
		return nil, ErrDimMismatch{"Solve", n, n, b.Rows, b.Cols}
	}
	x := b.Clone()
	f.solveInPlace(x)
	return x, nil
}

// RCond estimates the reciprocal 1-norm condition number of the factored
// square matrix, given anorm = Norm1(A). It is 0 for an exactly singular
// matrix, 1 for an empty one (Inf for 0x0 in Octave is the caller's concern).
func (f *LUFact) RCond(anorm float64) float64 {
	n := f.LU.Rows
	if n != f.LU.Cols {
		return 0
	}
	if n == 0 {
		return math.Inf(1)
	}
	if anorm != anorm {
		return math.NaN()
	}
	if f.ZeroPivot || anorm == 0 {
		return 0
	}
	if math.IsInf(anorm, 0) {
		return 0
	}
	if useGonum() && anorm > 0 && finiteSlice(f.LU.Data) {
		if rc, ok := luRCondGonum(f.LU, anorm); ok {
			return rc
		}
	}
	one := New(n, 1)
	est := invNorm1Est(n, func(x []float64) {
		copy(one.Data, x)
		f.solveInPlace(one)
		copy(x, one.Data)
	}, f.solveTVec)
	if est != est {
		return math.NaN()
	}
	if est == 0 || math.IsInf(est, 0) {
		return 0
	}
	return 1 / anorm / est
}

// invNorm1Est estimates norm1(inv(A)) with Hager's method as refined by
// Higham: solve overwrites x with A\x and solveT with A'\x.
func invNorm1Est(n int, solve, solveT func([]float64)) float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = 1 / float64(n)
	}
	sum1 := func(v []float64) float64 {
		s := 0.0
		for _, e := range v {
			s += math.Abs(e)
		}
		return s
	}
	est := 0.0
	z := make([]float64, n)
	last := -1
	for iter := 0; iter < 5; iter++ {
		solve(x)
		e := sum1(x)
		if e != e {
			return e
		}
		if iter > 0 && e <= est {
			break
		}
		est = e
		for i, v := range x {
			if v >= 0 {
				z[i] = 1
			} else {
				z[i] = -1
			}
		}
		solveT(z)
		j, mx := 0, -1.0
		for i, v := range z {
			if a := math.Abs(v); a > mx {
				j, mx = i, a
			}
		}
		if j == last {
			break
		}
		last = j
		for i := range x {
			x[i] = 0
		}
		x[j] = 1
	}
	// Higham's alternating-sign safeguard vector.
	if n > 1 {
		for i := range x {
			v := 1 + float64(i)/float64(n-1)
			if i%2 == 1 {
				v = -v
			}
			x[i] = v
		}
		solve(x)
		if alt := 2 * sum1(x) / (3 * float64(n)); alt > est {
			est = alt
		}
	}
	return est
}

// isSingularRCond applies Octave's "singular to machine precision" test.
func isSingularRCond(rc float64) bool { return !(rc >= Eps) }

// Solve solves the square system A*X = B by LU with partial pivoting.
//
// It never fails for a singular A: it returns the LU result (which contains
// Inf/NaN when a pivot is exactly zero) together with rcond, the estimated
// reciprocal 1-norm condition number, and singular = rcond < eps (also true
// when rcond is NaN). Callers that want Octave's A\B behaviour, which falls
// back to a minimum-norm solution, should use [LeftDivide].
func Solve(a, b *Mat) (x *Mat, rcond float64, singular bool, err error) {
	if err = checkMats(a, b); err != nil {
		return nil, 0, false, err
	}
	if a.Rows != a.Cols {
		return nil, 0, false, ErrNotSquare
	}
	if a.Rows != b.Rows {
		return nil, 0, false, ErrDimMismatch{"Solve", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	if useGonum() && a.Rows > 0 && b.Cols > 0 && a.allFinite() && b.allFinite() {
		if x, rcond, ok := solveGonum(a, b); ok {
			return x, rcond, isSingularRCond(rcond), nil
		}
	}
	f, _ := LUFactor(a)
	x = b.Clone()
	f.solveInPlace(x)
	rcond = f.RCond(Norm1(a))
	return x, rcond, isSingularRCond(rcond), nil
}

// Det returns the determinant of a square matrix; det of the empty matrix is 1.
func Det(a *Mat) (float64, error) {
	if err := checkMats(a); err != nil {
		return 0, err
	}
	if a.Rows != a.Cols {
		return 0, ErrNotSquare
	}
	f, _ := LUFactor(a)
	return f.Det()
}

// Inv returns the inverse of a square matrix with the estimated reciprocal
// condition number. When a pivot is exactly zero the result is filled with
// Inf and rcond is 0 (Octave's inv of a singular matrix); when the matrix is
// merely ill-conditioned the computed inverse is returned and the caller can
// warn if rcond < Eps. inv([]) is [] with rcond Inf.
func Inv(a *Mat) (inv *Mat, rcond float64, err error) {
	if err = checkMats(a); err != nil {
		return nil, 0, err
	}
	if a.Rows != a.Cols {
		return nil, 0, ErrNotSquare
	}
	n := a.Rows
	if useGonum() && n > 0 && a.allFinite() {
		// LAPACK's own sequence: factor, estimate, invert from the factors.
		if inv, rcond, singular, ok := invGonum(a); ok {
			if singular {
				return infMat(n), 0, nil
			}
			return inv, rcond, nil
		}
	}
	f := luFactorNative(a)
	rcond = f.RCond(Norm1(a))
	if n > 0 && (f.ZeroPivot || rcond == 0) {
		return infMat(n), 0, nil
	}
	inv = Identity(n)
	f.solveInPlace(inv)
	return inv, rcond, nil
}

// infMat returns the n-by-n matrix of Inf that stands for the inverse of a
// singular matrix.
func infMat(n int) *Mat {
	inv := New(n, n)
	for i := range inv.Data {
		inv.Data[i] = math.Inf(1)
	}
	return inv
}

// BackSubst solves U*X = B for upper-triangular U (only the upper triangle
// of u is read). A zero on the diagonal yields Inf/NaN.
func BackSubst(u, b *Mat) (*Mat, error) {
	if err := checkTri("BackSubst", u, b); err != nil {
		return nil, err
	}
	x := b.Clone()
	n := u.Rows
	for j := 0; j < x.Cols; j++ {
		xc := x.col(j)
		for c := n - 1; c >= 0; c-- {
			col := u.col(c)
			xc[c] /= col[c]
			t := xc[c]
			for i := 0; i < c; i++ {
				xc[i] -= col[i] * t
			}
		}
	}
	return x, nil
}

// ForwardSubst solves L*X = B for lower-triangular L (only the lower
// triangle of l is read). A zero on the diagonal yields Inf/NaN.
func ForwardSubst(l, b *Mat) (*Mat, error) {
	if err := checkTri("ForwardSubst", l, b); err != nil {
		return nil, err
	}
	x := b.Clone()
	n := l.Rows
	for j := 0; j < x.Cols; j++ {
		xc := x.col(j)
		for c := 0; c < n; c++ {
			col := l.col(c)
			xc[c] /= col[c]
			t := xc[c]
			for i := c + 1; i < n; i++ {
				xc[i] -= col[i] * t
			}
		}
	}
	return x, nil
}

func checkTri(op string, t, b *Mat) error {
	if err := checkMats(t, b); err != nil {
		return err
	}
	if t.Rows != t.Cols {
		return ErrNotSquare
	}
	if t.Rows != b.Rows {
		return ErrDimMismatch{op, t.Rows, t.Cols, b.Rows, b.Cols}
	}
	return nil
}

// triRCond estimates the reciprocal 1-norm condition number of a triangular matrix.
func triRCond(t *Mat, upper bool) float64 {
	n := t.Rows
	if n == 0 {
		return math.Inf(1)
	}
	anorm := Norm1(t)
	if anorm != anorm {
		return anorm
	}
	for i := 0; i < n; i++ {
		if t.Data[i+i*n] == 0 {
			return 0
		}
	}
	if math.IsInf(anorm, 0) {
		return 0
	}
	if useGonum() && t.allFinite() {
		if rc, ok := triRCondGonum(t, upper); ok {
			return rc
		}
	}
	tt := t.T()
	one := New(n, 1)
	mk := func(m *Mat, up bool) func([]float64) {
		return func(x []float64) {
			copy(one.Data, x)
			var r *Mat
			if up {
				r, _ = BackSubst(m, one)
			} else {
				r, _ = ForwardSubst(m, one)
			}
			copy(x, r.Data)
		}
	}
	est := invNorm1Est(n, mk(t, upper), mk(tt, !upper))
	if est != est {
		return est
	}
	if est == 0 || math.IsInf(est, 0) {
		return 0
	}
	return 1 / anorm / est
}

// SolveInfo describes how a division was carried out.
type SolveInfo struct {
	// RCond is the estimated reciprocal 1-norm condition number for square
	// systems (NaN when not computed, i.e. for rectangular systems).
	RCond float64
	// Singular is true when a square matrix is singular to machine precision
	// (RCond < Eps); Octave then prints "warning: matrix singular to machine
	// precision".
	Singular bool
	// LeastSquares is true when the result is the minimum-norm least-squares
	// solution (rectangular systems and singular square systems).
	LeastSquares bool
	// Rank is the numerical rank found by the least-squares solver, or the
	// matrix order for regular square systems.
	Rank int
}

// LeftDivide computes Octave's A \ B.
//
// Square A: upper/lower triangular matrices are solved by substitution,
// others by LU with partial pivoting. If the matrix is singular to machine
// precision (info.Singular) the minimum-norm least-squares solution is
// returned instead, which is what Octave does after printing its warning;
// if A contains NaN the plain LU result is returned. Rectangular A: the
// minimum-norm least-squares solution (via SVD).
func LeftDivide(a, b *Mat) (*Mat, SolveInfo, error) {
	info := SolveInfo{RCond: math.NaN()}
	if err := checkMats(a, b); err != nil {
		return nil, info, err
	}
	if a.Rows != b.Rows {
		return nil, info, ErrDimMismatch{"LeftDivide", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	if a.Rows != a.Cols {
		x, rank, err := LeastSquares(a, b, -1)
		info.LeastSquares, info.Rank = true, rank
		return x, info, err
	}
	n := a.Rows
	if n == 0 {
		info.RCond = math.Inf(1)
		return New(0, b.Cols), info, nil
	}
	var x *Mat
	switch {
	case IsUpperTriangular(a):
		x, _ = BackSubst(a, b)
		info.RCond = triRCond(a, true)
	case IsLowerTriangular(a):
		x, _ = ForwardSubst(a, b)
		info.RCond = triRCond(a, false)
	default:
		x, info.RCond, _, _ = Solve(a, b)
	}
	info.Rank = n
	info.Singular = isSingularRCond(info.RCond)
	if info.Singular && info.RCond == info.RCond && a.allFinite() {
		ls, rank, err := LeastSquares(a, b, -1)
		if err == nil {
			info.LeastSquares, info.Rank = true, rank
			return ls, info, nil
		}
	}
	return x, info, nil
}

// RightDivide computes Octave's B / A, i.e. (A' \ B')'.
func RightDivide(b, a *Mat) (*Mat, SolveInfo, error) {
	if err := checkMats(a, b); err != nil {
		return nil, SolveInfo{RCond: math.NaN()}, err
	}
	if a.Cols != b.Cols {
		return nil, SolveInfo{RCond: math.NaN()}, ErrDimMismatch{"RightDivide", b.Rows, b.Cols, a.Rows, a.Cols}
	}
	x, info, err := LeftDivide(a.T(), b.T())
	if err != nil {
		return nil, info, err
	}
	return x.T(), info, nil
}
