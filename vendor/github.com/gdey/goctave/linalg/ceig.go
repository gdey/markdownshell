package linalg

import (
	"math"
	"math/cmplx"
	"sort"
)

// chouse computes a complex Householder reflector H = I - tau*v*v^H with
// v[0] = 1 such that H^H*x = beta*e1 with beta real. On return x[1:] holds
// v[1:] and x[0] holds beta.
func chouse(x []complex128) (beta float64, tau complex128) {
	if len(x) == 0 {
		return 0, 0
	}
	alpha := x[0]
	xn := cnrm2(x[1:])
	if xn == 0 && imag(alpha) == 0 {
		return real(alpha), 0
	}
	norm := math.Hypot(math.Hypot(real(alpha), imag(alpha)), xn)
	beta = -math.Copysign(norm, real(alpha))
	tau = complex((beta-real(alpha))/beta, -imag(alpha)/beta)
	sc := 1 / (alpha - complex(beta, 0))
	for i := 1; i < len(x); i++ {
		x[i] *= sc
	}
	x[0] = complex(beta, 0)
	return beta, tau
}

// applyCHouse overwrites y with (I - tau*v*v^H)*y where v[0] is implicitly 1.
func applyCHouse(v []complex128, tau complex128, y []complex128) {
	s := y[0]
	for i := 1; i < len(v); i++ {
		s += cmplx.Conj(v[i]) * y[i]
	}
	s *= tau
	y[0] -= s
	for i := 1; i < len(v); i++ {
		y[i] -= s * v[i]
	}
}

// CQRFact is a Householder QR factorisation A = Q*R of a complex matrix in
// compact form; diag(R) is real.
type CQRFact struct {
	QR  *CMat
	Tau []complex128
}

// CQRFactor computes the (unpivoted) Householder QR factorisation of a complex matrix.
func CQRFactor(a *CMat) (*CQRFact, error) {
	if err := checkCMats(a); err != nil {
		return nil, err
	}
	m, n := a.Rows, a.Cols
	qr := a.Clone()
	k := min(m, n)
	f := &CQRFact{QR: qr, Tau: make([]complex128, k)}
	for c := 0; c < k; c++ {
		v := qr.col(c)[c:]
		_, tau := chouse(v)
		f.Tau[c] = tau
		if tau == 0 {
			continue
		}
		for j := c + 1; j < n; j++ {
			applyCHouse(v, cmplx.Conj(tau), qr.col(j)[c:])
		}
	}
	return f, nil
}

func (f *CQRFact) mulQ(b *CMat) {
	for c := len(f.Tau) - 1; c >= 0; c-- {
		if f.Tau[c] == 0 {
			continue
		}
		v := f.QR.col(c)[c:]
		for j := 0; j < b.Cols; j++ {
			applyCHouse(v, f.Tau[c], b.col(j)[c:])
		}
	}
}

func (f *CQRFact) mulQH(b *CMat) {
	for c := 0; c < len(f.Tau); c++ {
		if f.Tau[c] == 0 {
			continue
		}
		v := f.QR.col(c)[c:]
		for j := 0; j < b.Cols; j++ {
			applyCHouse(v, cmplx.Conj(f.Tau[c]), b.col(j)[c:])
		}
	}
}

// Q returns the unitary factor: m-by-m, or m-by-min(m,n) when economy is true.
func (f *CQRFact) Q(economy bool) *CMat {
	m := f.QR.Rows
	cols := m
	if economy {
		cols = min(m, f.QR.Cols)
	}
	q := NewC(m, cols)
	for i := 0; i < cols; i++ {
		q.Data[i+i*m] = 1
	}
	f.mulQ(q)
	return q
}

// R returns the upper-trapezoidal factor: m-by-n, or min(m,n)-by-n when economy is true.
func (f *CQRFact) R(economy bool) *CMat {
	m, n := f.QR.Rows, f.QR.Cols
	rows := m
	if economy {
		rows = min(m, n)
	}
	r := NewC(rows, n)
	for j := 0; j < n; j++ {
		for i := 0; i <= j && i < rows; i++ {
			r.Data[i+j*rows] = f.QR.Data[i+j*m]
		}
	}
	return r
}

// CQR computes A = Q*R for a complex matrix by Householder reflections (see [QR]).
func CQR(a *CMat, economy bool) (q, r *CMat, err error) {
	f, err := CQRFactor(a)
	if err != nil {
		return nil, nil, err
	}
	return f.Q(economy), f.R(economy), nil
}

// CLeastSquares solves a full-rank rectangular (or square) complex system
// in the least-squares sense by Householder QR: the least-squares solution
// when m >= n, the minimum-norm solution when m < n. rank is a crude
// estimate from diag(R); when rank < min(m,n) the result is unreliable
// (rank-deficient complex least squares is not implemented).
func CLeastSquares(a, b *CMat) (x *CMat, rank int, err error) {
	if err = checkCMats(a, b); err != nil {
		return nil, 0, err
	}
	if a.Rows != b.Rows {
		return nil, 0, ErrDimMismatch{"CLeastSquares", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	m, n := a.Rows, a.Cols
	k := min(m, n)
	x = NewC(n, b.Cols)
	if k == 0 {
		return x, 0, nil
	}
	src := a
	if m < n {
		src = a.ConjT()
	}
	f, _ := CQRFactor(src)
	ld := src.Rows
	rmax := 0.0
	for i := 0; i < k; i++ {
		rmax = math.Max(rmax, cmplx.Abs(f.QR.Data[i+i*ld]))
	}
	for i := 0; i < k; i++ {
		if cmplx.Abs(f.QR.Data[i+i*ld]) > float64(max(m, n))*Eps*rmax {
			rank++
		}
	}
	if m >= n {
		c := b.Clone()
		f.mulQH(c)
		for j := 0; j < b.Cols; j++ {
			cj, xj := c.col(j), x.col(j)
			for i := n - 1; i >= 0; i-- {
				s := cj[i]
				for l := i + 1; l < n; l++ {
					s -= f.QR.Data[i+l*ld] * xj[l]
				}
				xj[i] = s / f.QR.Data[i+i*ld]
			}
		}
		return x, rank, nil
	}
	// A = R^H * Q^H: solve R^H*y = b, then x = Q*[y; 0].
	for j := 0; j < b.Cols; j++ {
		bj, xj := b.col(j), x.col(j)
		for i := 0; i < m; i++ {
			s := bj[i]
			for l := 0; l < i; l++ {
				s -= cmplx.Conj(f.QR.Data[l+i*ld]) * xj[l]
			}
			xj[i] = s / cmplx.Conj(f.QR.Data[i+i*ld])
		}
	}
	f.mulQ(x)
	return x, rank, nil
}

// chessReduce overwrites h with its upper Hessenberg form and returns the
// unitary P with A = P*H*P^H when wantP is true.
func chessReduce(h *CMat, wantP bool) *CMat {
	n := h.Rows
	vs := make([][]complex128, 0, n)
	taus := make([]complex128, 0, n)
	work := make([]complex128, n)
	for k := 0; k < n-2; k++ {
		v := append([]complex128(nil), h.col(k)[k+1:]...)
		beta, tau := chouse(v)
		vs = append(vs, v)
		taus = append(taus, tau)
		if tau == 0 {
			continue
		}
		for j := k + 1; j < n; j++ {
			applyCHouse(v, cmplx.Conj(tau), h.col(j)[k+1:])
		}
		for i := range work {
			work[i] = 0
		}
		for j := 0; j < len(v); j++ {
			vj := complex128(1)
			if j > 0 {
				vj = v[j]
			}
			for i, c := range h.col(k + 1 + j) {
				work[i] += c * vj
			}
		}
		for j := 0; j < len(v); j++ {
			vj := tau
			if j > 0 {
				vj = tau * cmplx.Conj(v[j])
			}
			col := h.col(k + 1 + j)
			for i := range col {
				col[i] -= work[i] * vj
			}
		}
		ck := h.col(k)
		ck[k+1] = complex(beta, 0)
		for i := k + 2; i < n; i++ {
			ck[i] = 0
		}
	}
	if !wantP {
		return nil
	}
	p := CIdentity(n)
	for k := len(vs) - 1; k >= 0; k-- {
		if taus[k] == 0 {
			continue
		}
		for j := k + 1; j < n; j++ {
			applyCHouse(vs[k], taus[k], p.col(j)[k+1:])
		}
	}
	return p
}

// CHess computes the Hessenberg decomposition A = P*H*P^H of a complex matrix.
func CHess(a *CMat) (h, p *CMat, err error) {
	if err = checkCMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	h = a.Clone()
	p = chessReduce(h, true)
	return h, p, nil
}

// cgivens returns c (real), s with [c s; -conj(s) c]*[f; g] = [r; 0].
func cgivens(f, g complex128) (c float64, s, r complex128) {
	if g == 0 {
		return 1, 0, f
	}
	ag := cmplx.Abs(g)
	if f == 0 {
		return 0, cmplx.Conj(g) / complex(ag, 0), complex(ag, 0)
	}
	af := cmplx.Abs(f)
	norm := math.Hypot(af, ag)
	ph := f / complex(af, 0)
	return af / norm, ph * cmplx.Conj(g) / complex(norm, 0), ph * complex(norm, 0)
}

// complexSchur reduces the upper Hessenberg matrix h (overwritten) to upper
// triangular form by the implicit single-shift QR algorithm with Wilkinson
// shifts, accumulating the rotations into z when it is non-nil.
func complexSchur(h, z *CMat) error {
	n := h.Rows
	norm := 0.0
	for _, v := range h.Data {
		norm += abs1(v)
	}
	if norm == 0 {
		return nil
	}
	hd := h.Data
	hi := n - 1
	iter := 0
	const maxIter = 60
	for hi > 0 {
		l := hi
		for l > 0 {
			s := abs1(hd[l-1+(l-1)*n]) + abs1(hd[l+l*n])
			if s == 0 {
				s = norm
			}
			if abs1(hd[l+(l-1)*n]) <= Eps*s {
				break
			}
			l--
		}
		if l > 0 {
			hd[l+(l-1)*n] = 0
		}
		if l == hi {
			hi--
			iter = 0
			continue
		}
		if iter >= maxIter {
			return ErrNoConvergence
		}
		iter++
		a, b := hd[hi-1+(hi-1)*n], hd[hi-1+hi*n]
		c, d := hd[hi+(hi-1)*n], hd[hi+hi*n]
		var mu complex128
		if iter%10 == 0 {
			// Exceptional shift.
			e := cmplx.Abs(c)
			if hi-2 >= l {
				e += cmplx.Abs(hd[hi-1+(hi-2)*n])
			}
			mu = d + complex(0.75*e, 0)
		} else {
			half := (a + d) / 2
			disc := cmplx.Sqrt((a-d)*(a-d)/4 + b*c)
			m1, m2 := half+disc, half-disc
			mu = m1
			if cmplx.Abs(m2-d) < cmplx.Abs(m1-d) {
				mu = m2
			}
		}
		x, y := hd[l+l*n]-mu, hd[l+1+l*n]
		for k := l; k < hi; k++ {
			if k > l {
				x, y = hd[k+(k-1)*n], hd[k+1+(k-1)*n]
			}
			cs, sn, r := cgivens(x, y)
			if k > l {
				hd[k+(k-1)*n] = r
				hd[k+1+(k-1)*n] = 0
			}
			cc, sc := complex(cs, 0), cmplx.Conj(sn)
			for j := k; j < n; j++ {
				p, q := hd[k+j*n], hd[k+1+j*n]
				hd[k+j*n] = cc*p + sn*q
				hd[k+1+j*n] = -sc*p + cc*q
			}
			top := min(k+2, hi)
			c1, c2 := h.col(k), h.col(k+1)
			for i := 0; i <= top; i++ {
				p, q := c1[i], c2[i]
				c1[i] = cc*p + sc*q
				c2[i] = -sn*p + cc*q
			}
			if z != nil {
				z1, z2 := z.col(k), z.col(k+1)
				for i, p := range z1 {
					q := z2[i]
					z1[i] = cc*p + sc*q
					z2[i] = -sn*p + cc*q
				}
			}
		}
	}
	return nil
}

// CSchur computes the complex Schur decomposition A = Z*T*Z^H with Z unitary
// and T upper triangular (eigenvalues on its diagonal).
func CSchur(a *CMat) (t, z *CMat, err error) {
	if err = checkCMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	t = a.Clone()
	z = chessReduce(t, true)
	if err = complexSchur(t, z); err != nil {
		return nil, nil, err
	}
	n := t.Rows
	for j := 0; j < n; j++ {
		for i := j + 1; i < n; i++ {
			t.Data[i+j*n] = 0
		}
	}
	return t, z, nil
}

// ctriVectors returns the eigenvectors of an upper triangular matrix as the
// columns of an upper triangular X (T*X = X*diag(diag(T))).
func ctriVectors(t *CMat) *CMat {
	n := t.Rows
	x := NewC(n, n)
	tnorm := 0.0
	for j := 0; j < n; j++ {
		for i := 0; i <= j; i++ {
			tnorm = math.Max(tnorm, abs1(t.Data[i+j*n]))
		}
	}
	small := Eps * tnorm
	if small == 0 {
		small = math.SmallestNonzeroFloat64 * 1e16
	}
	rhs := make([]complex128, n)
	for k := 0; k < n; k++ {
		lam := t.Data[k+k*n]
		xk := x.col(k)
		xk[k] = 1
		for i := 0; i < k; i++ {
			rhs[i] = t.Data[i+k*n]
		}
		for i := k - 1; i >= 0; i-- {
			den := t.Data[i+i*n] - lam
			if abs1(den) < small {
				den = complex(small, 0)
			}
			xk[i] = -rhs[i] / den
			col := t.col(i)
			for m := 0; m < i; m++ {
				rhs[m] += col[m] * xk[i]
			}
			if big := abs1(xk[i]); big > 1e120 {
				sc := complex(1/big, 0)
				for m := 0; m <= k; m++ {
					xk[m] *= sc
					rhs[m] *= sc
				}
			}
		}
	}
	return x
}

func isHermitian(a *CMat) bool {
	n := a.Rows
	for j := 0; j < n; j++ {
		for i := 0; i <= j; i++ {
			if a.Data[i+j*n] != cmplx.Conj(a.Data[j+i*n]) {
				return false
			}
		}
	}
	return true
}

// CEig computes the eigenvalues and unit-norm right eigenvectors of a
// square complex matrix by Hessenberg reduction and shifted QR iteration.
// An exactly Hermitian matrix yields real eigenvalues in ascending order
// with orthonormal eigenvectors.
func CEig(a *CMat) (vals []complex128, v *CMat, err error) {
	return ceig(a, true)
}

// CEigVals returns only the eigenvalues of a square complex matrix (see [CEig]).
func CEigVals(a *CMat) ([]complex128, error) {
	vals, _, err := ceig(a, false)
	return vals, err
}

func ceig(a *CMat, wantV bool) ([]complex128, *CMat, error) {
	if err := checkCMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	n := a.Rows
	if isHermitian(a) {
		d, q, err := CEigHermitian(a)
		if err != nil {
			return nil, nil, err
		}
		vals := make([]complex128, n)
		for i, e := range d {
			vals[i] = complex(e, 0)
		}
		return vals, q, nil
	}
	t := a.Clone()
	z := chessReduce(t, wantV)
	if err := complexSchur(t, z); err != nil {
		return nil, nil, err
	}
	vals := make([]complex128, n)
	for i := range vals {
		vals[i] = t.Data[i+i*n]
	}
	if !wantV {
		return vals, nil, nil
	}
	v := cmul(z, ctriVectors(t))
	for k := 0; k < n; k++ {
		normalizeCVec(v.col(k), true)
	}
	return vals, v, nil
}

// CEigHermitian computes the eigenvalues (real, ascending) and orthonormal
// eigenvectors of a complex Hermitian matrix. The matrix is assumed
// Hermitian; for a normal matrix the Schur vectors are the eigenvectors.
func CEigHermitian(a *CMat) (vals []float64, v *CMat, err error) {
	if err = checkCMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	n := a.Rows
	t := a.Clone()
	z := chessReduce(t, true)
	if err = complexSchur(t, z); err != nil {
		return nil, nil, err
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return real(t.Data[order[i]*(n+1)]) < real(t.Data[order[j]*(n+1)])
	})
	vals = make([]float64, n)
	v = NewC(n, n)
	for j, o := range order {
		vals[j] = real(t.Data[o*(n+1)])
		copy(v.col(j), z.col(o))
	}
	return vals, v, nil
}
