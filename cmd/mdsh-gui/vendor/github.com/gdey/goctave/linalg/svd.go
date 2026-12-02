package linalg

import (
	"math"
	"sort"
)

// maxJacobiSweeps bounds the one-sided Jacobi iteration; convergence is
// normally reached in fewer than ten sweeps.
const maxJacobiSweeps = 75

// jacobiOrth orthogonalises the columns of x by one-sided (Hestenes) Jacobi
// rotations applied from the right. When acc is non-nil the same rotations
// are applied to its columns.
func jacobiOrth(x, acc *Mat) error {
	n := x.Cols
	for sweep := 0; sweep < maxJacobiSweeps; sweep++ {
		rotated := false
		for p := 0; p < n-1; p++ {
			xp := x.col(p)
			for q := p + 1; q < n; q++ {
				xq := x.col(q)
				var alpha, beta, gamma float64
				for i, a := range xp {
					b := xq[i]
					alpha += a * a
					beta += b * b
					gamma += a * b
				}
				if gamma == 0 || math.Abs(gamma) <= Eps*math.Sqrt(alpha*beta) {
					continue
				}
				rotated = true
				zeta := (beta - alpha) / (2 * gamma)
				t := math.Copysign(1, zeta) / (math.Abs(zeta) + math.Hypot(1, zeta))
				c := 1 / math.Hypot(1, t)
				s := c * t
				for i, a := range xp {
					b := xq[i]
					xp[i] = c*a - s*b
					xq[i] = s*a + c*b
				}
				if acc != nil {
					ap, aq := acc.col(p), acc.col(q)
					for i, a := range ap {
						b := aq[i]
						ap[i] = c*a - s*b
						aq[i] = s*a + c*b
					}
				}
			}
		}
		if !rotated {
			return nil
		}
	}
	return ErrNoConvergence
}

// svdTall handles m >= n. It first reduces A*P = Q*R by pivoted Householder
// QR and then runs one-sided Jacobi on R' (the Drmac-Veselic
// preconditioning), which converges quickly and computes small singular
// values to high relative accuracy.
func svdTall(a *Mat, wantUV, economy bool) (u *Mat, s []float64, v *Mat, err error) {
	m, n := a.Rows, a.Cols
	f, _ := QRFactor(a, true)
	x := New(n, n)
	scale := 0.0
	for j := 0; j < n; j++ {
		for i := 0; i <= j; i++ {
			r := f.QR.Data[i+j*m]
			x.Data[j+i*n] = r
			scale = math.Max(scale, math.Abs(r))
		}
	}
	if scale > 0 {
		for i := range x.Data {
			x.Data[i] /= scale
		}
	}
	var rot *Mat
	if wantUV {
		rot = Identity(n)
	}
	if err = jacobiOrth(x, rot); err != nil {
		return nil, nil, nil, err
	}
	norms := make([]float64, n)
	order := make([]int, n)
	for j := range norms {
		norms[j] = nrm2(x.col(j))
		order[j] = j
	}
	sort.SliceStable(order, func(i, j int) bool { return norms[order[i]] > norms[order[j]] })
	s = make([]float64, n)
	for j, o := range order {
		s[j] = norms[o] * scale
	}
	if !wantUV {
		return nil, s, nil, nil
	}
	w := New(n, n)
	rank := 0
	for j, o := range order {
		if norms[o] == 0 {
			continue
		}
		rank = j + 1
		src, dst := x.col(o), w.col(j)
		for i, e := range src {
			dst[i] = e / norms[o]
		}
	}
	orthComplete(w, rank)
	ucols := m
	if economy {
		ucols = n
	}
	u = New(m, ucols)
	for j, o := range order {
		copy(u.col(j)[:n], rot.col(o))
	}
	for j := n; j < ucols; j++ {
		u.Data[j+j*m] = 1
	}
	f.mulQ(u)
	v = New(n, n)
	for j := 0; j < n; j++ {
		wj, vj := w.col(j), v.col(j)
		for i, p := range f.Perm {
			vj[p] = wj[i]
		}
	}
	return u, s, v, nil
}

func svdAny(a *Mat, wantUV, economy bool) (u *Mat, s []float64, v *Mat, err error) {
	if err = checkMats(a); err != nil {
		return nil, nil, nil, err
	}
	if !a.allFinite() {
		return nil, nil, nil, ErrNonFinite
	}
	m, n := a.Rows, a.Cols
	if m == 0 || n == 0 {
		s = []float64{}
		if wantUV {
			if economy {
				return New(m, 0), s, New(n, 0), nil
			}
			return Identity(m), s, Identity(n), nil
		}
		return nil, s, nil, nil
	}
	if useGonum() {
		if u, s, v, ok := svdGonum(a, wantUV, economy); ok {
			return u, s, v, nil
		}
	}
	if m >= n {
		return svdTall(a, wantUV, economy)
	}
	v, s, u, err = svdTall(a.T(), wantUV, economy)
	return u, s, v, err
}

// SVD computes the singular value decomposition A = U*diag(s)*V' with the
// singular values in descending order. With economy false U is m-by-m and V
// n-by-n (diag(s) is understood as m-by-n); with economy true U is m-by-k
// and V n-by-k, k = min(m,n). Inf or NaN input yields ErrNonFinite.
func SVD(a *Mat, economy bool) (u *Mat, s []float64, v *Mat, err error) {
	return svdAny(a, true, economy)
}

// SingularValues returns the singular values of a in descending order.
func SingularValues(a *Mat) ([]float64, error) {
	_, s, _, err := svdAny(a, false, true)
	return s, err
}

// defaultTol is Octave's rank tolerance max(size(A)) * sigma_max * eps.
func defaultTol(a *Mat, s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	return float64(max(a.Rows, a.Cols)) * s[0] * Eps
}

func numRank(s []float64, tol float64) int {
	r := 0
	for _, v := range s {
		if v > tol {
			r++
		}
	}
	return r
}

// Rank returns the number of singular values greater than tol. A negative
// tol selects Octave's default max(size(A)) * sigma_max * eps.
func Rank(a *Mat, tol float64) (int, error) {
	s, err := SingularValues(a)
	if err != nil {
		return 0, err
	}
	if tol < 0 {
		tol = defaultTol(a, s)
	}
	return numRank(s, tol), nil
}

// Pinv returns the Moore-Penrose pseudo-inverse. Singular values <= tol are
// treated as zero; a negative tol selects max(size(A)) * sigma_max * eps.
func Pinv(a *Mat, tol float64) (*Mat, error) {
	u, s, v, err := SVD(a, true)
	if err != nil {
		return nil, err
	}
	if tol < 0 {
		tol = defaultTol(a, s)
	}
	r := numRank(s, tol)
	p := New(a.Cols, a.Rows)
	for k := 0; k < r; k++ {
		uk, vk := u.col(k), v.col(k)
		inv := 1 / s[k]
		for j, uj := range uk {
			t := uj * inv
			pj := p.col(j)
			for i, vi := range vk {
				pj[i] += vi * t
			}
		}
	}
	return p, nil
}

// LeastSquares returns the minimum-norm solution X of min ||A*X - B||_2
// (computed through the SVD, so it is valid for any shape and rank) and the
// numerical rank used. Singular values <= tol are treated as zero; a
// negative tol selects max(size(A)) * sigma_max * eps.
func LeastSquares(a, b *Mat, tol float64) (x *Mat, rank int, err error) {
	if err = checkMats(a, b); err != nil {
		return nil, 0, err
	}
	if a.Rows != b.Rows {
		return nil, 0, ErrDimMismatch{"LeastSquares", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	u, s, v, err := SVD(a, true)
	if err != nil {
		return nil, 0, err
	}
	if tol < 0 {
		tol = defaultTol(a, s)
	}
	rank = numRank(s, tol)
	x = New(a.Cols, b.Cols)
	for j := 0; j < b.Cols; j++ {
		bj, xj := b.col(j), x.col(j)
		for k := 0; k < rank; k++ {
			uk, vk := u.col(k), v.col(k)
			t := 0.0
			for i, e := range uk {
				t += e * bj[i]
			}
			t /= s[k]
			for i, e := range vk {
				xj[i] += e * t
			}
		}
	}
	return x, rank, nil
}

// Null returns an orthonormal basis (as columns) of the null space of a. A
// negative tol selects max(size(A)) * sigma_max * eps.
func Null(a *Mat, tol float64) (*Mat, error) {
	_, s, v, err := SVD(a, false)
	if err != nil {
		return nil, err
	}
	if tol < 0 {
		tol = defaultTol(a, s)
	}
	r := numRank(s, tol)
	n := a.Cols
	z := New(n, n-r)
	copy(z.Data, v.Data[r*n:])
	return z, nil
}

// Orth returns an orthonormal basis (as columns) of the range of a. A
// negative tol selects max(size(A)) * sigma_max * eps.
func Orth(a *Mat, tol float64) (*Mat, error) {
	u, s, _, err := SVD(a, true)
	if err != nil {
		return nil, err
	}
	if tol < 0 {
		tol = defaultTol(a, s)
	}
	r := numRank(s, tol)
	o := New(a.Rows, r)
	copy(o.Data, u.Data[:r*a.Rows])
	return o, nil
}

// Cond returns the 2-norm condition number sigma_max/sigma_min (Inf for a
// singular matrix, 0 for an empty one).
func Cond(a *Mat) (float64, error) {
	s, err := SingularValues(a)
	if err != nil {
		return 0, err
	}
	if len(s) == 0 {
		return 0, nil
	}
	if s[len(s)-1] == 0 {
		return math.Inf(1), nil
	}
	return s[0] / s[len(s)-1], nil
}

// Cond1 returns the 1-norm condition number norm1(A)*norm1(inv(A)) of a
// square matrix (Inf when singular, 0 when empty).
func Cond1(a *Mat) (float64, error) {
	inv, rc, err := Inv(a)
	if err != nil {
		return 0, err
	}
	if a.Rows == 0 {
		return 0, nil
	}
	if rc == 0 {
		return math.Inf(1), nil
	}
	return Norm1(a) * Norm1(inv), nil
}
