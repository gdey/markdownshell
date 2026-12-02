package linalg

import (
	"math"
	"math/cmplx"
)

// Balance applies the Parlett-Reinsch diagonal scaling (powers of two, no
// permutations) to a square matrix: B = D^-1 * A * D with D = diag(scale).
// Balancing reduces the norm of badly scaled matrices and improves the
// accuracy of computed eigenvalues.
func Balance(a *Mat) (b *Mat, scale []float64, err error) {
	if err = checkMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	n := a.Rows
	b = a.Clone()
	scale = make([]float64, n)
	for i := range scale {
		scale[i] = 1
	}
	if !a.allFinite() {
		return b, scale, nil
	}
	for pass := 0; pass < 100; pass++ {
		done := true
		for i := 0; i < n; i++ {
			c, r := 0.0, 0.0
			for j := 0; j < n; j++ {
				if j != i {
					c += math.Abs(b.Data[j+i*n])
					r += math.Abs(b.Data[i+j*n])
				}
			}
			if c == 0 || r == 0 {
				continue
			}
			f, s := 1.0, c+r
			g := r / 2
			for c < g {
				f *= 2
				c *= 4
			}
			g = r * 2
			for c >= g {
				f /= 2
				c /= 4
			}
			if (c+r)/f < 0.95*s && f != 1 {
				done = false
				scale[i] *= f
				for j := 0; j < n; j++ {
					b.Data[i+j*n] /= f
				}
				for j := 0; j < n; j++ {
					b.Data[j+i*n] *= f
				}
			}
		}
		if done {
			break
		}
	}
	return b, scale, nil
}

// hessReduce overwrites the square matrix h with its upper Hessenberg form
// and returns the orthogonal P with A = P*H*P' when wantP is true.
func hessReduce(h *Mat, wantP bool) *Mat {
	n := h.Rows
	vs := make([][]float64, 0, n)
	taus := make([]float64, 0, n)
	work := make([]float64, n)
	for k := 0; k < n-2; k++ {
		v := append([]float64(nil), h.col(k)[k+1:]...)
		beta, tau := house(v)
		vs = append(vs, v)
		taus = append(taus, tau)
		if tau == 0 {
			continue
		}
		for j := k + 1; j < n; j++ {
			applyHouse(v, tau, h.col(j)[k+1:])
		}
		for i := range work {
			work[i] = 0
		}
		for j := 0; j < len(v); j++ {
			vj := 1.0
			if j > 0 {
				vj = v[j]
			}
			col := h.col(k + 1 + j)
			for i, c := range col {
				work[i] += c * vj
			}
		}
		for j := 0; j < len(v); j++ {
			vj := tau
			if j > 0 {
				vj = tau * v[j]
			}
			col := h.col(k + 1 + j)
			for i := range col {
				col[i] -= work[i] * vj
			}
		}
		ck := h.col(k)
		ck[k+1] = beta
		for i := k + 2; i < n; i++ {
			ck[i] = 0
		}
	}
	if !wantP {
		return nil
	}
	p := Identity(n)
	for k := len(vs) - 1; k >= 0; k-- {
		if taus[k] == 0 {
			continue
		}
		for j := k + 1; j < n; j++ {
			applyHouse(vs[k], taus[k], p.col(j)[k+1:])
		}
	}
	return p
}

// Hess computes the Hessenberg decomposition A = P*H*P' with P orthogonal
// and H upper Hessenberg.
func Hess(a *Mat) (h, p *Mat, err error) {
	if err = checkMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if useGonum() && a.Rows > 1 && a.allFinite() {
		if h, p, ok := hessGonum(a); ok {
			return h, p, nil
		}
	}
	h = a.Clone()
	p = hessReduce(h, true)
	return h, p, nil
}

// rot2 applies the plane rotation Q = [cs -sn; sn cs] as the similarity
// Q'*H*Q on rows/columns (i, i+1) of the quasi-triangular h, and Z <- Z*Q.
func rot2(h, z *Mat, i int, cs, sn float64) {
	n := h.Rows
	for j := i; j < n; j++ {
		a, b := h.Data[i+j*n], h.Data[i+1+j*n]
		h.Data[i+j*n] = cs*a + sn*b
		h.Data[i+1+j*n] = -sn*a + cs*b
	}
	ci, ci1 := h.col(i), h.col(i+1)
	for r := 0; r <= i+1; r++ {
		a, b := ci[r], ci1[r]
		ci[r] = cs*a + sn*b
		ci1[r] = -sn*a + cs*b
	}
	if z != nil {
		zi, zi1 := z.col(i), z.col(i+1)
		for r, a := range zi {
			b := zi1[r]
			zi[r] = cs*a + sn*b
			zi1[r] = -sn*a + cs*b
		}
	}
}

// standardize2x2 brings the diagonal block at (i, i+1) to standard form:
// upper triangular when its eigenvalues are real, otherwise equal diagonal
// elements and off-diagonal elements of opposite sign.
func standardize2x2(h, z *Mat, i int) {
	n := h.Rows
	a, b := h.Data[i+i*n], h.Data[i+(i+1)*n]
	c, d := h.Data[i+1+i*n], h.Data[i+1+(i+1)*n]
	if c == 0 {
		return
	}
	p := 0.5 * (a - d)
	zz := p*p + b*c
	if zz >= 0 {
		// Real eigenvalues: rotate an eigenvector onto e1.
		x := p + math.Copysign(math.Sqrt(zz), p) // lambda - d
		r := math.Hypot(x, c)
		rot2(h, z, i, x/r, c/r)
		h.Data[i+1+i*n] = 0
		return
	}
	if a == d {
		return
	}
	theta := 0.5 * math.Atan2(-(a-d), b+c)
	rot2(h, z, i, math.Cos(theta), math.Sin(theta))
	// Remove the rounding-level difference between the diagonal entries.
	m := 0.5 * (h.Data[i+i*n] + h.Data[i+1+(i+1)*n])
	if h.Data[i+(i+1)*n]*h.Data[i+1+i*n] < 0 {
		h.Data[i+i*n], h.Data[i+1+(i+1)*n] = m, m
	}
}

// realSchur reduces the upper Hessenberg matrix h (overwritten) to real
// Schur form by the Francis implicit double-shift QR algorithm, accumulating
// the transformations into z when it is non-nil.
func realSchur(h, z *Mat) error {
	n := h.Rows
	norm := 0.0
	for _, v := range h.Data {
		norm += math.Abs(v)
	}
	if norm == 0 {
		return nil
	}
	hd := h.Data
	hi := n - 1
	iter := 0
	const maxIter = 60
	for hi >= 0 {
		l := hi
		for l > 0 {
			s := math.Abs(hd[l-1+(l-1)*n]) + math.Abs(hd[l+l*n])
			if s == 0 {
				s = norm
			}
			if math.Abs(hd[l+(l-1)*n]) <= Eps*s {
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
		if l == hi-1 {
			standardize2x2(h, z, l)
			hi -= 2
			iter = 0
			continue
		}
		if iter >= maxIter {
			return ErrNoConvergence
		}
		iter++
		x, y := hd[hi+hi*n], hd[hi-1+(hi-1)*n]
		w := hd[hi+(hi-1)*n] * hd[hi-1+hi*n]
		s, t := x+y, x*y-w
		if iter%10 == 0 {
			// Exceptional shift to break (near-)cycles.
			ss := math.Abs(hd[hi+(hi-1)*n]) + math.Abs(hd[hi-1+(hi-2)*n])
			if iter%20 == 0 {
				ss = math.Abs(hd[l+1+l*n]) + math.Abs(hd[l+2+(l+1)*n])
			}
			s, t = 1.5*ss, ss*ss
		}
		h00, h10 := hd[l+l*n], hd[l+1+l*n]
		p := h00*h00 + hd[l+(l+1)*n]*h10 - s*h00 + t
		q := h10 * (h00 + hd[l+1+(l+1)*n] - s)
		r := h10 * hd[l+2+(l+1)*n]
		var v [3]float64
		for k := l; k <= hi-2; k++ {
			v[0], v[1], v[2] = p, q, r
			_, tau := house(v[:])
			if tau != 0 {
				c0 := l
				if k > l {
					c0 = k - 1
				}
				for j := c0; j < n; j++ {
					applyHouse(v[:], tau, hd[k+j*n:k+3+j*n])
				}
				top := min(k+3, hi)
				c1, c2, c3 := h.col(k), h.col(k+1), h.col(k+2)
				for i := 0; i <= top; i++ {
					sm := tau * (c1[i] + v[1]*c2[i] + v[2]*c3[i])
					c1[i] -= sm
					c2[i] -= sm * v[1]
					c3[i] -= sm * v[2]
				}
				if z != nil {
					z1, z2, z3 := z.col(k), z.col(k+1), z.col(k+2)
					for i := range z1 {
						sm := tau * (z1[i] + v[1]*z2[i] + v[2]*z3[i])
						z1[i] -= sm
						z2[i] -= sm * v[1]
						z3[i] -= sm * v[2]
					}
				}
			}
			if k > l {
				hd[k+1+(k-1)*n] = 0
				hd[k+2+(k-1)*n] = 0
			}
			p, q = hd[k+1+k*n], hd[k+2+k*n]
			if k < hi-2 {
				r = hd[k+3+k*n]
			}
		}
		// Final 2-element reflector on rows/columns hi-1, hi.
		k := hi - 1
		v2 := []float64{p, q}
		_, tau := house(v2)
		if tau != 0 {
			for j := k - 1; j < n; j++ {
				applyHouse(v2, tau, hd[k+j*n:k+2+j*n])
			}
			c1, c2 := h.col(k), h.col(k+1)
			for i := 0; i <= hi; i++ {
				sm := tau * (c1[i] + v2[1]*c2[i])
				c1[i] -= sm
				c2[i] -= sm * v2[1]
			}
			if z != nil {
				z1, z2 := z.col(k), z.col(k+1)
				for i := range z1 {
					sm := tau * (z1[i] + v2[1]*z2[i])
					z1[i] -= sm
					z2[i] -= sm * v2[1]
				}
			}
		}
		hd[k+1+(k-1)*n] = 0
	}
	return nil
}

// Schur computes the real Schur decomposition A = Z*T*Z' with Z orthogonal
// and T quasi upper triangular: 1x1 diagonal blocks hold real eigenvalues
// and 2x2 blocks (equal diagonal entries, off-diagonal entries of opposite
// sign) hold complex-conjugate pairs.
func Schur(a *Mat) (t, z *Mat, err error) {
	if err = checkMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	if useGonum() && a.Rows > 1 {
		if t, z, ok := schurGonum(a); ok {
			return t, z, nil
		}
	}
	t = a.Clone()
	z = hessReduce(t, true)
	if err = realSchur(t, z); err != nil {
		return nil, nil, err
	}
	return t, z, nil
}

// SchurEigenvalues reads the eigenvalues off the diagonal blocks of a real
// Schur form, in diagonal order (complex pairs as +imag then -imag).
func SchurEigenvalues(t *Mat) []complex128 {
	n := t.Rows
	vals := make([]complex128, 0, n)
	if !t.valid() || t.Rows != t.Cols {
		return vals
	}
	for i := 0; i < n; i++ {
		if i+1 < n && t.Data[i+1+i*n] != 0 {
			a, b := t.Data[i+i*n], t.Data[i+(i+1)*n]
			c, d := t.Data[i+1+i*n], t.Data[i+1+(i+1)*n]
			p := 0.5 * (a - d)
			zz := p*p + b*c
			if zz < 0 {
				im := math.Sqrt(-zz)
				re := d + p
				vals = append(vals, complex(re, im), complex(re, -im))
			} else {
				sq := math.Sqrt(zz)
				vals = append(vals, complex(d+p+sq, 0), complex(d+p-sq, 0))
			}
			i++
			continue
		}
		vals = append(vals, complex(t.Data[i+i*n], 0))
	}
	return vals
}

// schurVectors returns the upper-triangular X whose columns are the
// eigenvectors of the real Schur form t (T*X = X*diag(vals)), computed by
// complex back-substitution.
func schurVectors(t *Mat, vals []complex128) *CMat {
	n := t.Rows
	x := NewC(n, n)
	tnorm := 0.0
	for _, v := range t.Data {
		tnorm = math.Max(tnorm, math.Abs(v))
	}
	small := Eps * tnorm
	if small == 0 {
		small = math.SmallestNonzeroFloat64 * 1e16
	}
	rhs := make([]complex128, n)
	for k := 0; k < n; k++ {
		lam := vals[k]
		xk := x.col(k)
		kend := k
		for i := range rhs {
			rhs[i] = 0
		}
		push := func(m int) {
			// rhs += T(0:m-1, m) * x[m]
			xm := xk[m]
			col := t.col(m)
			for i := 0; i < m; i++ {
				rhs[i] += complex(col[i], 0) * xm
			}
		}
		pair := k+1 < n && t.Data[k+1+k*n] != 0
		if pair {
			kend = k + 1
			a, b := t.Data[k+k*n], t.Data[k+(k+1)*n]
			c, d := t.Data[k+1+k*n], t.Data[k+1+(k+1)*n]
			if math.Abs(b) >= math.Abs(c) {
				xk[k], xk[k+1] = complex(b, 0), lam-complex(a, 0)
			} else {
				xk[k], xk[k+1] = lam-complex(d, 0), complex(c, 0)
			}
			push(k + 1)
			push(k)
		} else {
			xk[k] = 1
			push(k)
		}
		for i := k - 1; i >= 0; i-- {
			if i > 0 && t.Data[i+(i-1)*n] != 0 {
				a := complex(t.Data[i-1+(i-1)*n], 0) - lam
				b := complex(t.Data[i-1+i*n], 0)
				c := complex(t.Data[i+(i-1)*n], 0)
				d := complex(t.Data[i+i*n], 0) - lam
				det := a*d - b*c
				if cmplx.Abs(det) < small*small {
					det = complex(small*small, 0)
				}
				r0, r1 := -rhs[i-1], -rhs[i]
				xk[i-1] = (r0*d - b*r1) / det
				xk[i] = (a*r1 - c*r0) / det
				push(i)
				push(i - 1)
				i--
			} else {
				den := complex(t.Data[i+i*n], 0) - lam
				if cmplx.Abs(den) < small {
					den = complex(small, 0)
				}
				xk[i] = -rhs[i] / den
				push(i)
			}
			// Guard against overflow for defective / nearly defective matrices.
			big := 0.0
			for m := i; m <= kend; m++ {
				big = math.Max(big, math.Max(math.Abs(real(xk[m])), math.Abs(imag(xk[m]))))
			}
			if big > 1e120 {
				sc := complex(1/big, 0)
				for m := 0; m <= kend; m++ {
					xk[m] *= sc
					rhs[m] *= sc
				}
			}
		}
		if pair {
			xn := x.col(k + 1)
			for i := 0; i <= kend; i++ {
				xn[i] = cmplx.Conj(xk[i])
			}
			k++
		}
	}
	return x
}

// normalizeCVec scales a complex vector to unit 2-norm; when rotate is true
// it is also multiplied by a unit complex number that makes its component of
// largest magnitude real (the LAPACK convention for complex eigenvectors).
func normalizeCVec(v []complex128, rotate bool) {
	mx, at := 0.0, -1
	for i, e := range v {
		if a := cmplx.Abs(e); a > mx {
			mx, at = a, i
		}
	}
	if at < 0 || math.IsInf(mx, 0) || mx != mx {
		return
	}
	s := 0.0
	for _, e := range v {
		a := cmplx.Abs(e) / mx
		s += a * a
	}
	f := complex(1/(mx*math.Sqrt(s)), 0)
	if rotate {
		f *= cmplx.Conj(v[at]) / complex(mx, 0)
	}
	for i := range v {
		v[i] *= f
	}
	if rotate {
		// The pivot component is real up to rounding; make it exactly so.
		v[at] = complex(real(v[at]), 0)
	}
}

func eigGeneral(a *Mat, wantV bool) ([]complex128, *CMat, error) {
	n := a.Rows
	if useGonum() && n > 0 {
		if vals, v, ok := eigGonum(a, wantV); ok {
			return vals, v, nil
		}
	}
	b, scale, _ := Balance(a)
	z := hessReduce(b, wantV)
	if err := realSchur(b, z); err != nil {
		return nil, nil, err
	}
	vals := SchurEigenvalues(b)
	if !wantV {
		return vals, nil, nil
	}
	x := schurVectors(b, vals)
	v := NewC(n, n)
	for k := 0; k < n; k++ {
		vk, xk := v.col(k), x.col(k)
		for m, xm := range xk {
			if xm == 0 {
				continue
			}
			zm := z.col(m)
			for i, e := range zm {
				vk[i] += complex(e, 0) * xm
			}
		}
		for i := range vk {
			vk[i] *= complex(scale[i], 0)
		}
		normalizeCVec(vk, imag(vals[k]) != 0)
	}
	return vals, v, nil
}

// Eig computes the eigenvalues and right eigenvectors of a square real
// matrix: A*V = V*diag(vals), each column of V having unit 2-norm.
//
// An exactly symmetric matrix is handled by the symmetric solver (real
// eigenvalues in ascending order, orthonormal eigenvectors). Otherwise the
// matrix is balanced, reduced to Hessenberg form and then to real Schur form
// by the QR algorithm (LAPACK's Dgeev on the gonum backend, a Francis
// double-shift iteration on the native one); eigenvalues appear in the order
// of the Schur diagonal, complex pairs as (re+im*i, re-im*i), and complex
// eigenvectors are rotated so their largest component is real.
func Eig(a *Mat) (vals []complex128, v *CMat, err error) {
	return eig(a, true)
}

// EigVals returns only the eigenvalues of a square real matrix (see [Eig]).
func EigVals(a *Mat) ([]complex128, error) {
	vals, _, err := eig(a, false)
	return vals, err
}

func eig(a *Mat, wantV bool) ([]complex128, *CMat, error) {
	if err := checkMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	if IsSymmetric(a, 0) {
		d, q, err := symEig(a, wantV)
		if err != nil {
			return nil, nil, err
		}
		vals := make([]complex128, len(d))
		for i, e := range d {
			vals[i] = complex(e, 0)
		}
		if !wantV {
			return vals, nil, nil
		}
		return vals, q.ToComplex(), nil
	}
	return eigGeneral(a, wantV)
}
