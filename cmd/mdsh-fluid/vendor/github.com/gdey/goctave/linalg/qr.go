package linalg

import "math"

// QRFact is a Householder QR factorisation A*P = Q*R of an m-by-n matrix,
// stored compactly: R on and above the diagonal of QR, the essential parts
// of the Householder vectors below it.
type QRFact struct {
	QR  *Mat
	Tau []float64
	// Perm is the column permutation (column j of A*P is column Perm[j] of
	// A); nil when the factorisation was computed without pivoting.
	Perm []int
}

// QRFactor computes a Householder QR factorisation, optionally with column
// pivoting (which makes |diag(R)| non-increasing).
func QRFactor(a *Mat, pivot bool) (*QRFact, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	if useGonum() && !a.IsEmpty() && a.allFinite() {
		if f, ok := qrFactorGonum(a, pivot); ok {
			return f, nil
		}
	}
	return qrFactorNative(a, pivot), nil
}

// qrFactorNative is the package's own unblocked Householder QR.
func qrFactorNative(a *Mat, pivot bool) *QRFact {
	m, n := a.Rows, a.Cols
	qr := a.Clone()
	k := min(m, n)
	f := &QRFact{QR: qr, Tau: make([]float64, k)}
	if pivot {
		f.Perm = make([]int, n)
		for j := range f.Perm {
			f.Perm[j] = j
		}
	}
	for c := 0; c < k; c++ {
		if pivot {
			// Choose the remaining column of largest norm. Norms are
			// recomputed, which is O(mn) per step but immune to the
			// cancellation that plagues norm downdating.
			p, best := c, -1.0
			for j := c; j < n; j++ {
				if v := nrm2(qr.col(j)[c:]); v > best {
					p, best = j, v
				}
			}
			if p != c {
				cc, cp := qr.col(c), qr.col(p)
				for i := range cc {
					cc[i], cp[i] = cp[i], cc[i]
				}
				f.Perm[c], f.Perm[p] = f.Perm[p], f.Perm[c]
			}
		}
		v := qr.col(c)[c:]
		_, tau := house(v)
		f.Tau[c] = tau
		if tau == 0 {
			continue
		}
		for j := c + 1; j < n; j++ {
			applyHouse(v, tau, qr.col(j)[c:])
		}
	}
	return f
}

// applyHouse overwrites y with (I - tau*v*v')*y where v[0] is implicitly 1.
func applyHouse(v []float64, tau float64, y []float64) {
	s := y[0]
	for i := 1; i < len(v); i++ {
		s += v[i] * y[i]
	}
	s *= tau
	y[0] -= s
	for i := 1; i < len(v); i++ {
		y[i] -= s * v[i]
	}
}

// R returns the upper-trapezoidal factor: m-by-n, or min(m,n)-by-n when
// economy is true.
func (f *QRFact) R(economy bool) *Mat {
	m, n := f.QR.Rows, f.QR.Cols
	rows := m
	if economy {
		rows = min(m, n)
	}
	r := New(rows, n)
	for j := 0; j < n; j++ {
		for i := 0; i <= j && i < rows; i++ {
			r.Data[i+j*rows] = f.QR.Data[i+j*m]
		}
	}
	return r
}

// Q returns the orthogonal factor: m-by-m, or m-by-min(m,n) when economy is true.
func (f *QRFact) Q(economy bool) *Mat {
	m := f.QR.Rows
	cols := m
	if economy {
		cols = min(m, f.QR.Cols)
	}
	if useGonum() && cols > 0 && len(f.Tau) > 0 && len(f.Tau) <= cols && finiteSlice(f.QR.Data) && finiteSlice(f.Tau) {
		if q, ok := qrQGonum(f, cols); ok {
			return q
		}
	}
	q := New(m, cols)
	for i := 0; i < cols; i++ {
		q.Data[i+i*m] = 1
	}
	f.mulQ(q)
	return q
}

// mulQ overwrites b (m rows) with Q*b.
func (f *QRFact) mulQ(b *Mat) {
	for c := len(f.Tau) - 1; c >= 0; c-- {
		if f.Tau[c] == 0 {
			continue
		}
		v := f.QR.col(c)[c:]
		for j := 0; j < b.Cols; j++ {
			applyHouse(v, f.Tau[c], b.col(j)[c:])
		}
	}
}

// mulQT overwrites b (m rows) with Q'*b.
func (f *QRFact) mulQT(b *Mat) {
	for c := 0; c < len(f.Tau); c++ {
		if f.Tau[c] == 0 {
			continue
		}
		v := f.QR.col(c)[c:]
		for j := 0; j < b.Cols; j++ {
			applyHouse(v, f.Tau[c], b.col(j)[c:])
		}
	}
}

// QTMul returns Q'*b for a matrix b with m rows.
func (f *QRFact) QTMul(b *Mat) (*Mat, error) {
	if err := checkMats(b); err != nil {
		return nil, err
	}
	if b.Rows != f.QR.Rows {
		return nil, ErrDimMismatch{"QTMul", f.QR.Rows, f.QR.Rows, b.Rows, b.Cols}
	}
	c := b.Clone()
	f.mulQT(c)
	return c, nil
}

// QMul returns Q*b for a matrix b with m rows.
func (f *QRFact) QMul(b *Mat) (*Mat, error) {
	if err := checkMats(b); err != nil {
		return nil, err
	}
	if b.Rows != f.QR.Rows {
		return nil, ErrDimMismatch{"QMul", f.QR.Rows, f.QR.Rows, b.Rows, b.Cols}
	}
	c := b.Clone()
	f.mulQ(c)
	return c, nil
}

// QR computes A = Q*R by Householder reflections. With economy false Q is
// m-by-m and R m-by-n; with economy true Q is m-by-k and R k-by-n,
// k = min(m,n) (Octave's qr(A, 0) / qr(A, "econ")).
func QR(a *Mat, economy bool) (q, r *Mat, err error) {
	f, err := QRFactor(a, false)
	if err != nil {
		return nil, nil, err
	}
	return f.Q(economy), f.R(economy), nil
}

// QRPivot computes A(:, perm) = Q*R with column pivoting; perm is 0-based
// and |diag(R)| is non-increasing. The permutation matrix of Octave's
// [Q, R, P] = qr(A) has P(perm[j], j) = 1.
func QRPivot(a *Mat, economy bool) (q, r *Mat, perm []int, err error) {
	f, err := QRFactor(a, true)
	if err != nil {
		return nil, nil, nil, err
	}
	return f.Q(economy), f.R(economy), f.Perm, nil
}

// orthComplete overwrites columns k.. of the m-by-c matrix u (c <= m) with
// orthonormal vectors orthogonal to its first k columns, which must
// themselves be orthonormal.
func orthComplete(u *Mat, k int) {
	m := u.Rows
	if k >= u.Cols {
		return
	}
	head := New(m, k)
	copy(head.Data, u.Data[:m*k])
	f, _ := QRFactor(head, false)
	q := f.Q(false)
	copy(u.Data[m*k:], q.Data[m*k:m*u.Cols])
}

// Polyfit returns the coefficients (highest power first) of the polynomial
// of degree n that best fits the points (x[i], y[i]) in the least-squares
// sense. The Vandermonde system is solved by Householder QR; if it is
// numerically rank deficient the minimum-norm solution is returned.
func Polyfit(x, y []float64, n int) ([]float64, error) {
	if len(x) != len(y) {
		return nil, ErrDimMismatch{"Polyfit", len(x), 1, len(y), 1}
	}
	if n < 0 {
		return nil, ErrBadShape
	}
	m := len(x)
	v := New(m, n+1)
	for i, xi := range x {
		p := 1.0
		for j := n; j >= 0; j-- {
			v.Data[i+j*m] = p
			p *= xi
		}
	}
	b := &Mat{Rows: m, Cols: 1, Data: append([]float64(nil), y...)}
	if m >= n+1 && v.allFinite() {
		f, _ := QRFactor(v, false)
		f.mulQT(b)
		rmax, rmin := 0.0, math.Inf(1)
		for i := 0; i <= n; i++ {
			d := math.Abs(f.QR.Data[i+i*m])
			rmax = math.Max(rmax, d)
			rmin = math.Min(rmin, d)
		}
		if rmin > float64(m)*Eps*rmax {
			c := make([]float64, n+1)
			for i := n; i >= 0; i-- {
				s := b.Data[i]
				for j := i + 1; j <= n; j++ {
					s -= f.QR.Data[i+j*m] * c[j]
				}
				c[i] = s / f.QR.Data[i+i*m]
			}
			return c, nil
		}
		b = &Mat{Rows: m, Cols: 1, Data: append([]float64(nil), y...)}
	}
	sol, _, err := LeastSquares(v, b, -1)
	if err != nil {
		return nil, err
	}
	return sol.Data, nil
}
