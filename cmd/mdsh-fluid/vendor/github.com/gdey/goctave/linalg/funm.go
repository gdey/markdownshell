package linalg

import (
	"math"
	"math/cmplx"
)

// Padé-13 coefficients and scaling threshold for the matrix exponential
// (Higham, "The scaling and squaring method for the matrix exponential
// revisited", 2005).
var padeB13 = [14]float64{
	64764752532480000, 32382376266240000, 7771770303897600,
	1187353796428800, 129060195264000, 10559470521600,
	670442572800, 33522128640, 1323241920,
	40840800, 960960, 16380, 182, 1,
}

const theta13 = 5.371920351148152

// lincomb returns sum_i coef[i]*ms[i] + diag*I for equally sized square matrices.
func lincomb(n int, diag float64, coef []float64, ms ...*Mat) *Mat {
	r := New(n, n)
	for k, m := range ms {
		c := coef[k]
		for i, v := range m.Data {
			r.Data[i] += c * v
		}
	}
	for i := 0; i < n; i++ {
		r.Data[i+i*n] += diag
	}
	return r
}

// Expm computes the matrix exponential by scaling and squaring with a
// degree-13 Padé approximant. Non-finite input yields a NaN-filled result.
func Expm(a *Mat) (*Mat, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	if a.Rows != a.Cols {
		return nil, ErrNotSquare
	}
	n := a.Rows
	if n == 0 {
		return New(0, 0), nil
	}
	if !a.allFinite() {
		r := New(n, n)
		for i := range r.Data {
			r.Data[i] = math.NaN()
		}
		return r, nil
	}
	if IsDiagonal(a) {
		r := New(n, n)
		for i := 0; i < n; i++ {
			r.Data[i+i*n] = math.Exp(a.Data[i+i*n])
		}
		return r, nil
	}
	s := 0
	if nrm := Norm1(a); nrm > theta13 {
		s = int(math.Ceil(math.Log2(nrm / theta13)))
	}
	as := Scale(a, math.Ldexp(1, -s))
	b := padeB13
	a2 := mul(as, as)
	a4 := mul(a2, a2)
	a6 := mul(a4, a2)
	u := mul(a6, lincomb(n, 0, []float64{b[13], b[11], b[9]}, a6, a4, a2))
	u, _ = Add(u, lincomb(n, b[1], []float64{b[7], b[5], b[3]}, a6, a4, a2))
	u = mul(as, u)
	v := mul(a6, lincomb(n, 0, []float64{b[12], b[10], b[8]}, a6, a4, a2))
	v, _ = Add(v, lincomb(n, b[0], []float64{b[6], b[4], b[2]}, a6, a4, a2))
	num, _ := Add(v, u)
	den, _ := Sub(v, u)
	f, _ := LUFactor(den)
	f.solveInPlace(num)
	r := num
	for i := 0; i < s; i++ {
		r = mul(r, r)
	}
	return r, nil
}

// CExpm computes the exponential of a complex matrix (see [Expm]).
func CExpm(a *CMat) (*CMat, error) {
	if err := checkCMats(a); err != nil {
		return nil, err
	}
	if a.Rows != a.Cols {
		return nil, ErrNotSquare
	}
	n := a.Rows
	if n == 0 {
		return NewC(0, 0), nil
	}
	if !a.allFinite() {
		r := NewC(n, n)
		for i := range r.Data {
			r.Data[i] = cmplx.NaN()
		}
		return r, nil
	}
	s := 0
	if nrm := CNorm1(a); nrm > theta13 {
		s = int(math.Ceil(math.Log2(nrm / theta13)))
	}
	as := a.Clone()
	sc := complex(math.Ldexp(1, -s), 0)
	for i := range as.Data {
		as.Data[i] *= sc
	}
	comb := func(diag float64, coef []float64, ms ...*CMat) *CMat {
		r := NewC(n, n)
		for k, m := range ms {
			c := complex(coef[k], 0)
			for i, v := range m.Data {
				r.Data[i] += c * v
			}
		}
		for i := 0; i < n; i++ {
			r.Data[i+i*n] += complex(diag, 0)
		}
		return r
	}
	add := func(x, y *CMat, sign complex128) *CMat {
		r := x.Clone()
		for i, v := range y.Data {
			r.Data[i] += sign * v
		}
		return r
	}
	b := padeB13
	a2 := cmul(as, as)
	a4 := cmul(a2, a2)
	a6 := cmul(a4, a2)
	u := cmul(a6, comb(0, []float64{b[13], b[11], b[9]}, a6, a4, a2))
	u = cmul(as, add(u, comb(b[1], []float64{b[7], b[5], b[3]}, a6, a4, a2), 1))
	v := cmul(a6, comb(0, []float64{b[12], b[10], b[8]}, a6, a4, a2))
	v = add(v, comb(b[0], []float64{b[6], b[4], b[2]}, a6, a4, a2), 1)
	num := add(v, u, 1)
	f, _ := CLUFactor(add(v, u, -1))
	f.solveInPlace(num)
	r := num
	for i := 0; i < s; i++ {
		r = cmul(r, r)
	}
	return r, nil
}

// csqrtTri returns the principal square root of an upper triangular matrix
// (Björck-Hammarling recurrence). singular reports a zero eigenvalue.
func csqrtTri(t *CMat) (r *CMat, singular bool) {
	n := t.Rows
	r = NewC(n, n)
	for j := 0; j < n; j++ {
		d := t.Data[j+j*n]
		if d == 0 {
			singular = true
		}
		r.Data[j+j*n] = cmplx.Sqrt(d)
		for i := j - 1; i >= 0; i-- {
			s := t.Data[i+j*n]
			for k := i + 1; k < j; k++ {
				s -= r.Data[i+k*n] * r.Data[k+j*n]
			}
			den := r.Data[i+i*n] + r.Data[j+j*n]
			if den == 0 {
				if s != 0 {
					r.Data[i+j*n] = cmplx.Inf()
				}
				continue
			}
			r.Data[i+j*n] = s / den
		}
	}
	return r, singular
}

// realSpectrumFunc reports whether a primary matrix function with a branch
// cut on the negative real axis maps a real matrix with the given
// eigenvalues to a real matrix: true when no eigenvalue is real and <= 0
// (strict = true) or real and < 0 (strict = false).
func realSpectrumFunc(vals []complex128, scale float64, strict bool) bool {
	for _, l := range vals {
		if math.Abs(imag(l)) <= 100*Eps*scale {
			if real(l) < 0 || (strict && real(l) <= 100*Eps*scale) {
				return false
			}
		}
	}
	return true
}

func diagOf(t *CMat) []complex128 {
	d := make([]complex128, t.Rows)
	for i := range d {
		d[i] = t.Data[i+i*t.Rows]
	}
	return d
}

func dropImag(m *CMat) {
	for i, v := range m.Data {
		m.Data[i] = complex(real(v), 0)
	}
}

// CSqrtm computes the principal square root of a complex matrix via its
// Schur form. singular is true when the matrix has a zero eigenvalue (the
// square root may then not exist; Octave warns).
func CSqrtm(a *CMat) (x *CMat, singular bool, err error) {
	t, z, err := CSchur(a)
	if err != nil {
		return nil, false, err
	}
	r, singular := csqrtTri(t)
	return cmul(cmul(z, r), z.ConjT()), singular, nil
}

// Sqrtm computes the principal square root of a real matrix. The result is
// complex in general; when the matrix has no negative real eigenvalues the
// result is real and its imaginary part is exactly zero (check with
// [CMat.IsReal]). singular is true when the matrix has a zero eigenvalue.
func Sqrtm(a *Mat) (x *CMat, singular bool, err error) {
	if err = checkMats(a); err != nil {
		return nil, false, err
	}
	t, z, err := CSchur(a.ToComplex())
	if err != nil {
		return nil, false, err
	}
	r, singular := csqrtTri(t)
	x = cmul(cmul(z, r), z.ConjT())
	if realSpectrumFunc(diagOf(t), CNorm1(t), false) {
		dropImag(x)
	}
	return x, singular, nil
}

// clogTri computes the principal logarithm of an upper triangular matrix by
// inverse scaling and squaring: repeated square roots bring T close to I,
// then log(R) = 2*atanh((R-I)/(R+I)) is summed as a power series.
func clogTri(t *CMat) (*CMat, error) {
	n := t.Rows
	for i := 0; i < n; i++ {
		if t.Data[i+i*n] == 0 {
			return nil, ErrSingular
		}
	}
	r := t.Clone()
	k := 0
	for ; k < 200; k++ {
		d := r.Clone()
		for i := 0; i < n; i++ {
			d.Data[i+i*n] -= 1
		}
		if CNorm1(d) <= 0.25 {
			break
		}
		r, _ = csqrtTri(r)
	}
	if k == 200 {
		return nil, ErrNoConvergence
	}
	num, den := r.Clone(), r.Clone()
	for i := 0; i < n; i++ {
		num.Data[i+i*n] -= 1
		den.Data[i+i*n] += 1
	}
	// zm = num * inv(den)  <=>  den.' * zm.' = num.'
	f, _ := CLUFactor(den.T())
	zt := num.T()
	f.solveInPlace(zt)
	zm := zt.T()
	z2 := cmul(zm, zm)
	sum := zm.Clone()
	p := zm
	for j := 1; j < 60; j++ {
		p = cmul(p, z2)
		c := complex(1/float64(2*j+1), 0)
		for i, v := range p.Data {
			sum.Data[i] += c * v
		}
		if CNorm1(p) <= Eps*CNorm1(sum) {
			break
		}
	}
	sc := complex(math.Ldexp(2, k), 0)
	for i := range sum.Data {
		sum.Data[i] *= sc
	}
	for i := 0; i < n; i++ {
		sum.Data[i+i*n] = cmplx.Log(t.Data[i+i*n])
	}
	return sum, nil
}

// CLogm computes the principal logarithm of a complex matrix via its Schur
// form and inverse scaling and squaring. A singular matrix yields ErrSingular.
func CLogm(a *CMat) (*CMat, error) {
	t, z, err := CSchur(a)
	if err != nil {
		return nil, err
	}
	l, err := clogTri(t)
	if err != nil {
		return nil, err
	}
	return cmul(cmul(z, l), z.ConjT()), nil
}

// Logm computes the principal logarithm of a real matrix. The result is
// complex in general; when the matrix has no eigenvalues on the closed
// negative real axis the result is real and its imaginary part is exactly
// zero. A singular matrix yields ErrSingular.
func Logm(a *Mat) (*CMat, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	t, z, err := CSchur(a.ToComplex())
	if err != nil {
		return nil, err
	}
	l, err := clogTri(t)
	if err != nil {
		return nil, err
	}
	x := cmul(cmul(z, l), z.ConjT())
	if realSpectrumFunc(diagOf(t), CNorm1(t), true) {
		dropImag(x)
	}
	return x, nil
}

// MatrixPowerInt computes A^p for an integer p by repeated squaring. For
// p < 0 the inverse is powered and rcond is its estimated reciprocal
// condition number (so the caller can warn when rcond < Eps); otherwise
// rcond is 1. A^0 is the identity.
func MatrixPowerInt(a *Mat, p int) (r *Mat, rcond float64, err error) {
	if err = checkMats(a); err != nil {
		return nil, 0, err
	}
	if a.Rows != a.Cols {
		return nil, 0, ErrNotSquare
	}
	rcond = 1
	base := a
	if p < 0 {
		if base, rcond, err = Inv(a); err != nil {
			return nil, 0, err
		}
		p = -p
	}
	r = nil
	for e := uint(p); e > 0; e >>= 1 {
		if e&1 == 1 {
			if r == nil {
				r = base.Clone()
			} else {
				r = mul(r, base)
			}
		}
		if e > 1 {
			base = mul(base, base)
		}
	}
	if r == nil {
		r = Identity(a.Rows)
	}
	return r, rcond, nil
}

// CMatrixPowerInt computes A^p for a complex matrix and integer p (see
// [MatrixPowerInt]).
func CMatrixPowerInt(a *CMat, p int) (r *CMat, rcond float64, err error) {
	if err = checkCMats(a); err != nil {
		return nil, 0, err
	}
	if a.Rows != a.Cols {
		return nil, 0, ErrNotSquare
	}
	rcond = 1
	base := a
	if p < 0 {
		if base, rcond, err = CInv(a); err != nil {
			return nil, 0, err
		}
		p = -p
	}
	for e := uint(p); e > 0; e >>= 1 {
		if e&1 == 1 {
			if r == nil {
				r = base.Clone()
			} else {
				r = cmul(r, base)
			}
		}
		if e > 1 {
			base = cmul(base, base)
		}
	}
	if r == nil {
		r = CIdentity(a.Rows)
	}
	return r, rcond, nil
}

// MatrixPowerFrac computes A^p for any real p through the eigendecomposition
// A = V*D/V, as V*D^p/V (principal branch). The result is complex in
// general; when A has no negative real eigenvalues its imaginary part is set
// to exactly zero. The method is unreliable for defective matrices, whose
// eigenvector matrix is singular (rcond reports its conditioning).
func MatrixPowerFrac(a *Mat, p float64) (r *CMat, rcond float64, err error) {
	vals, v, err := Eig(a)
	if err != nil {
		return nil, 0, err
	}
	n := a.Rows
	if n == 0 {
		return NewC(0, 0), 1, nil
	}
	// r = V * D^p * inv(V): solve V.' * r.' = (V*D^p).'
	vd := v.Clone()
	scale := 0.0
	for j, l := range vals {
		scale = math.Max(scale, cmplx.Abs(l))
		lp := cmplx.Pow(l, complex(p, 0))
		if imag(l) == 0 && real(l) >= 0 {
			lp = complex(math.Pow(real(l), p), 0)
		}
		col := vd.col(j)
		for i := range col {
			col[i] *= lp
		}
	}
	f, _ := CLUFactor(v.T())
	rcond = f.RCond(CNorm1(v.T()))
	rt := vd.T()
	f.solveInPlace(rt)
	r = rt.T()
	if realSpectrumFunc(vals, scale, false) {
		dropImag(r)
	}
	return r, rcond, nil
}

// MatrixPower computes A^p. For integral p it uses repeated squaring (the
// inverse for negative p) and returns a real matrix in re; otherwise it
// uses the eigendecomposition and returns the result in cx (see
// [MatrixPowerFrac]). Exactly one of re and cx is non-nil on success.
// rcond is the reciprocal condition estimate of the matrix that had to be
// inverted (1 when none was).
func MatrixPower(a *Mat, p float64) (re *Mat, cx *CMat, rcond float64, err error) {
	if err = checkMats(a); err != nil {
		return nil, nil, 0, err
	}
	if a.Rows != a.Cols {
		return nil, nil, 0, ErrNotSquare
	}
	if p == math.Trunc(p) && math.Abs(p) < 1<<31 {
		re, rcond, err = MatrixPowerInt(a, int(p))
		return re, nil, rcond, err
	}
	cx, rcond, err = MatrixPowerFrac(a, p)
	return nil, cx, rcond, err
}
