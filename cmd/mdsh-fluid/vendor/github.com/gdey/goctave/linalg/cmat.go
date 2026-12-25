package linalg

import (
	"math"
	"math/cmplx"
)

// CMat is a dense complex matrix stored in column-major order: element
// (i,j) lives at Data[i+j*Rows].
type CMat struct {
	Rows, Cols int
	Data       []complex128
}

// NewC returns a zero-filled r-by-c complex matrix. Negative sizes are treated as 0.
func NewC(r, c int) *CMat {
	if r < 0 {
		r = 0
	}
	if c < 0 {
		c = 0
	}
	return &CMat{Rows: r, Cols: c, Data: make([]complex128, r*c)}
}

// NewCFromData wraps column-major data (not copied) as an r-by-c complex matrix.
func NewCFromData(r, c int, data []complex128) (*CMat, error) {
	if r < 0 || c < 0 || len(data) != r*c {
		return nil, ErrBadShape
	}
	return &CMat{Rows: r, Cols: c, Data: data}, nil
}

// CFromRows builds a complex matrix from row slices; short rows are zero padded.
func CFromRows(rows [][]complex128) *CMat {
	c := 0
	for _, r := range rows {
		if len(r) > c {
			c = len(r)
		}
	}
	m := NewC(len(rows), c)
	for i, r := range rows {
		for j, v := range r {
			m.Data[i+j*m.Rows] = v
		}
	}
	return m
}

// CIdentity returns the n-by-n complex identity matrix.
func CIdentity(n int) *CMat {
	m := NewC(n, n)
	for i := 0; i < m.Rows; i++ {
		m.Data[i+i*m.Rows] = 1
	}
	return m
}

// At returns element (i,j); out-of-range indices yield NaN.
func (m *CMat) At(i, j int) complex128 {
	if i < 0 || j < 0 || i >= m.Rows || j >= m.Cols {
		return cmplx.NaN()
	}
	return m.Data[i+j*m.Rows]
}

// Set stores v at (i,j); out-of-range indices are ignored.
func (m *CMat) Set(i, j int, v complex128) {
	if i < 0 || j < 0 || i >= m.Rows || j >= m.Cols {
		return
	}
	m.Data[i+j*m.Rows] = v
}

// Clone returns a deep copy.
func (m *CMat) Clone() *CMat {
	c := &CMat{Rows: m.Rows, Cols: m.Cols, Data: make([]complex128, len(m.Data))}
	copy(c.Data, m.Data)
	return c
}

// T returns the plain (non-conjugate) transpose.
func (m *CMat) T() *CMat {
	t := NewC(m.Cols, m.Rows)
	for j := 0; j < m.Cols; j++ {
		for i := 0; i < m.Rows; i++ {
			t.Data[j+i*t.Rows] = m.Data[i+j*m.Rows]
		}
	}
	return t
}

// ConjT returns the conjugate transpose.
func (m *CMat) ConjT() *CMat {
	t := NewC(m.Cols, m.Rows)
	for j := 0; j < m.Cols; j++ {
		for i := 0; i < m.Rows; i++ {
			t.Data[j+i*t.Rows] = cmplx.Conj(m.Data[i+j*m.Rows])
		}
	}
	return t
}

// Real returns the real part as a real matrix.
func (m *CMat) Real() *Mat {
	r := New(m.Rows, m.Cols)
	for i, v := range m.Data {
		r.Data[i] = real(v)
	}
	return r
}

// Imag returns the imaginary part as a real matrix.
func (m *CMat) Imag() *Mat {
	r := New(m.Rows, m.Cols)
	for i, v := range m.Data {
		r.Data[i] = imag(v)
	}
	return r
}

// IsReal reports whether every element has a zero imaginary part.
func (m *CMat) IsReal() bool {
	for _, v := range m.Data {
		if imag(v) != 0 {
			return false
		}
	}
	return true
}

// IsEmpty reports whether the matrix has no elements.
func (m *CMat) IsEmpty() bool { return m.Rows == 0 || m.Cols == 0 }

func (m *CMat) col(j int) []complex128 { return m.Data[j*m.Rows : (j+1)*m.Rows] }

func (m *CMat) valid() bool {
	return m != nil && m.Rows >= 0 && m.Cols >= 0 && len(m.Data) == m.Rows*m.Cols
}

func checkCMats(ms ...*CMat) error {
	for _, m := range ms {
		if !m.valid() {
			return ErrBadShape
		}
	}
	return nil
}

func (m *CMat) allFinite() bool {
	for _, v := range m.Data {
		if cmplx.IsNaN(v) || cmplx.IsInf(v) {
			return false
		}
	}
	return true
}

// abs1 is the cheap |re|+|im| magnitude used for pivoting.
func abs1(z complex128) float64 { return math.Abs(real(z)) + math.Abs(imag(z)) }

// cnrm2 is an overflow-safe Euclidean norm of a complex vector.
func cnrm2(x []complex128) float64 {
	mx := 0.0
	for _, v := range x {
		mx = math.Max(mx, math.Max(math.Abs(real(v)), math.Abs(imag(v))))
	}
	if mx == 0 || math.IsInf(mx, 0) || mx != mx {
		for _, v := range x {
			if cmplx.IsNaN(v) {
				return math.NaN()
			}
		}
		return mx
	}
	s := 0.0
	for _, v := range x {
		re, im := real(v)/mx, imag(v)/mx
		s += re*re + im*im
	}
	return mx * math.Sqrt(s)
}

// CMul returns the complex matrix product a*b.
func CMul(a, b *CMat) (*CMat, error) {
	if err := checkCMats(a, b); err != nil {
		return nil, err
	}
	if a.Cols != b.Rows {
		return nil, ErrDimMismatch{"CMul", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	return cmul(a, b), nil
}

func cmul(a, b *CMat) *CMat {
	c := NewC(a.Rows, b.Cols)
	m := a.Rows
	if m == 0 {
		return c
	}
	for j := 0; j < b.Cols; j++ {
		cj := c.col(j)
		for k, bkj := range b.col(j) {
			ak := a.Data[k*m : (k+1)*m]
			for i, v := range ak {
				cj[i] += v * bkj
			}
		}
	}
	return c
}

// CNorm1 returns the 1-norm (maximum absolute column sum) of a complex matrix.
func CNorm1(a *CMat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	mx := 0.0
	for j := 0; j < a.Cols; j++ {
		s := 0.0
		for _, v := range a.col(j) {
			s += cmplx.Abs(v)
		}
		if s != s {
			return s
		}
		mx = math.Max(mx, s)
	}
	return mx
}

// CNormInf returns the infinity-norm (maximum absolute row sum) of a complex matrix.
func CNormInf(a *CMat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	sums := make([]float64, a.Rows)
	for j := 0; j < a.Cols; j++ {
		for i, v := range a.col(j) {
			sums[i] += cmplx.Abs(v)
		}
	}
	mx := 0.0
	for _, s := range sums {
		if s != s {
			return s
		}
		mx = math.Max(mx, s)
	}
	return mx
}

// CNormFro returns the Frobenius norm of a complex matrix.
func CNormFro(a *CMat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	return cnrm2(a.Data)
}

// CNorm2 returns the spectral norm of a complex matrix, computed as the
// square root of the largest eigenvalue of A'*A (adequate for a norm; it is
// not a substitute for a complex SVD when small singular values matter).
func CNorm2(a *CMat) (float64, error) {
	if err := checkCMats(a); err != nil {
		return 0, err
	}
	if a.IsEmpty() {
		return 0, nil
	}
	if a.Rows == 1 || a.Cols == 1 {
		return cnrm2(a.Data), nil
	}
	sc := 0.0
	for _, v := range a.Data {
		sc = math.Max(sc, cmplx.Abs(v))
	}
	if sc == 0 {
		return 0, nil
	}
	if sc != sc || math.IsInf(sc, 0) {
		return 0, ErrNonFinite
	}
	b := a.Clone()
	for i := range b.Data {
		b.Data[i] /= complex(sc, 0)
	}
	var g *CMat
	if a.Rows >= a.Cols {
		g = cmul(b.ConjT(), b)
	} else {
		g = cmul(b, b.ConjT())
	}
	vals, _, err := CEigHermitian(g)
	if err != nil {
		return 0, err
	}
	return sc * math.Sqrt(math.Max(vals[len(vals)-1], 0)), nil
}

// CVecNorm returns the p-norm of a complex vector (see [VecNorm]).
func CVecNorm(x []complex128, p float64) float64 {
	if p == 2 {
		return cnrm2(x)
	}
	a := make([]float64, len(x))
	for i, v := range x {
		a[i] = cmplx.Abs(v)
	}
	return VecNorm(a, p)
}

// CLUFact is a compact LU factorisation with partial pivoting of a complex
// matrix, P*A = L*U (fields as in [LUFact]).
type CLUFact struct {
	LU        *CMat
	Perm      []int
	Sign      int
	ZeroPivot bool
}

// CLUFactor computes the LU factorisation with partial pivoting of a complex matrix.
func CLUFactor(a *CMat) (*CLUFact, error) {
	if err := checkCMats(a); err != nil {
		return nil, err
	}
	m, n := a.Rows, a.Cols
	lu := a.Clone()
	f := &CLUFact{LU: lu, Perm: make([]int, m), Sign: 1}
	for i := range f.Perm {
		f.Perm[i] = i
	}
	d := lu.Data
	for c := 0; c < min(m, n); c++ {
		colc := d[c*m : (c+1)*m]
		p, best := c, cmplx.Abs(colc[c])
		for i := c + 1; i < m; i++ {
			if v := cmplx.Abs(colc[i]); v > best {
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
	return f, nil
}

// L returns the m-by-min(m,n) unit lower-trapezoidal factor.
func (f *CLUFact) L() *CMat {
	m, n := f.LU.Rows, f.LU.Cols
	k := min(m, n)
	l := NewC(m, k)
	for j := 0; j < k; j++ {
		l.Data[j+j*m] = 1
		for i := j + 1; i < m; i++ {
			l.Data[i+j*m] = f.LU.Data[i+j*m]
		}
	}
	return l
}

// U returns the min(m,n)-by-n upper-trapezoidal factor.
func (f *CLUFact) U() *CMat {
	m, n := f.LU.Rows, f.LU.Cols
	k := min(m, n)
	u := NewC(k, n)
	for j := 0; j < n; j++ {
		for i := 0; i <= j && i < k; i++ {
			u.Data[i+j*k] = f.LU.Data[i+j*m]
		}
	}
	return u
}

// P returns the m-by-m (real) permutation matrix with P*A = L*U.
func (f *CLUFact) P() *Mat { return PermMatrix(f.Perm) }

// CLU returns L, U, the permutation matrix P and the permutation vector of
// P*A = L*U for a complex matrix (see [LU]).
func CLU(a *CMat) (l, u *CMat, p *Mat, perm []int, err error) {
	f, err := CLUFactor(a)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return f.L(), f.U(), f.P(), f.Perm, nil
}

func (f *CLUFact) solveInPlace(b *CMat) {
	n := f.LU.Rows
	lu := f.LU.Data
	tmp := make([]complex128, n)
	for j := 0; j < b.Cols; j++ {
		x := b.col(j)
		for i, p := range f.Perm {
			tmp[i] = x[p]
		}
		copy(x, tmp)
		for c := 0; c < n; c++ {
			t := x[c]
			col := lu[c*n : (c+1)*n]
			for i := c + 1; i < n; i++ {
				x[i] -= col[i] * t
			}
		}
		for c := n - 1; c >= 0; c-- {
			col := lu[c*n : (c+1)*n]
			x[c] /= col[c]
			t := x[c]
			for i := 0; i < c; i++ {
				x[i] -= col[i] * t
			}
		}
	}
}

// solveHVec overwrites x with A^H \ x.
func (f *CLUFact) solveHVec(x []complex128) {
	n := f.LU.Rows
	lu := f.LU.Data
	for c := 0; c < n; c++ {
		col := lu[c*n : (c+1)*n]
		s := x[c]
		for i := 0; i < c; i++ {
			s -= cmplx.Conj(col[i]) * x[i]
		}
		x[c] = s / cmplx.Conj(col[c])
	}
	for c := n - 1; c >= 0; c-- {
		col := lu[c*n : (c+1)*n]
		s := x[c]
		for i := c + 1; i < n; i++ {
			s -= cmplx.Conj(col[i]) * x[i]
		}
		x[c] = s
	}
	tmp := make([]complex128, n)
	for i, p := range f.Perm {
		tmp[p] = x[i]
	}
	copy(x, tmp)
}

// RCond estimates the reciprocal 1-norm condition number given anorm = CNorm1(A).
func (f *CLUFact) RCond(anorm float64) float64 {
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
	if f.ZeroPivot || anorm == 0 || math.IsInf(anorm, 0) {
		return 0
	}
	// Hager/Higham estimator in complex arithmetic.
	x := make([]complex128, n)
	for i := range x {
		x[i] = complex(1/float64(n), 0)
	}
	one := &CMat{Rows: n, Cols: 1, Data: x}
	sum1 := func() float64 {
		s := 0.0
		for _, e := range x {
			s += cmplx.Abs(e)
		}
		return s
	}
	est, last := 0.0, -1
	for iter := 0; iter < 5; iter++ {
		f.solveInPlace(one)
		e := sum1()
		if e != e {
			return math.NaN()
		}
		if iter > 0 && e <= est {
			break
		}
		est = e
		for i, v := range x {
			if a := cmplx.Abs(v); a != 0 {
				x[i] = v / complex(a, 0)
			} else {
				x[i] = 1
			}
		}
		f.solveHVec(x)
		j, mx := 0, -1.0
		for i, v := range x {
			if a := cmplx.Abs(v); a > mx {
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
	if n > 1 {
		for i := range x {
			v := 1 + float64(i)/float64(n-1)
			if i%2 == 1 {
				v = -v
			}
			x[i] = complex(v, 0)
		}
		f.solveInPlace(one)
		if alt := 2 * sum1() / (3 * float64(n)); alt > est {
			est = alt
		}
	}
	if est == 0 || math.IsInf(est, 0) {
		return 0
	}
	return 1 / anorm / est
}

// CSolve solves the square complex system A*X = B by LU with partial
// pivoting; see [Solve] for the meaning of rcond and singular.
func CSolve(a, b *CMat) (x *CMat, rcond float64, singular bool, err error) {
	if err = checkCMats(a, b); err != nil {
		return nil, 0, false, err
	}
	if a.Rows != a.Cols {
		return nil, 0, false, ErrNotSquare
	}
	if a.Rows != b.Rows {
		return nil, 0, false, ErrDimMismatch{"CSolve", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	f, _ := CLUFactor(a)
	x = b.Clone()
	f.solveInPlace(x)
	rcond = f.RCond(CNorm1(a))
	return x, rcond, isSingularRCond(rcond), nil
}

// CDet returns the determinant of a square complex matrix (1 for empty).
func CDet(a *CMat) (complex128, error) {
	if err := checkCMats(a); err != nil {
		return 0, err
	}
	if a.Rows != a.Cols {
		return 0, ErrNotSquare
	}
	f, _ := CLUFactor(a)
	d := complex(float64(f.Sign), 0)
	for i := 0; i < a.Rows; i++ {
		d *= f.LU.Data[i+i*a.Rows]
	}
	return d, nil
}

// CInv returns the inverse of a square complex matrix and its estimated
// reciprocal condition number. An exactly singular matrix yields an
// Inf-filled result with rcond 0 (see [Inv]).
func CInv(a *CMat) (inv *CMat, rcond float64, err error) {
	if err = checkCMats(a); err != nil {
		return nil, 0, err
	}
	if a.Rows != a.Cols {
		return nil, 0, ErrNotSquare
	}
	n := a.Rows
	f, _ := CLUFactor(a)
	rcond = f.RCond(CNorm1(a))
	if n > 0 && (f.ZeroPivot || rcond == 0) {
		inv = NewC(n, n)
		for i := range inv.Data {
			inv.Data[i] = complex(math.Inf(1), 0)
		}
		return inv, 0, nil
	}
	inv = CIdentity(n)
	f.solveInPlace(inv)
	return inv, rcond, nil
}

// CLeftDivide computes A \ B for complex matrices. Square systems are
// solved by LU with partial pivoting (the plain LU result is returned even
// when info.Singular is set; there is no minimum-norm fallback for complex
// matrices). Rectangular systems are solved by Householder QR: the
// least-squares solution for full-column-rank overdetermined systems and
// the minimum-norm solution for full-row-rank underdetermined ones;
// rank-deficient rectangular systems are reported through info.Singular.
func CLeftDivide(a, b *CMat) (*CMat, SolveInfo, error) {
	info := SolveInfo{RCond: math.NaN()}
	if err := checkCMats(a, b); err != nil {
		return nil, info, err
	}
	if a.Rows != b.Rows {
		return nil, info, ErrDimMismatch{"CLeftDivide", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	if a.Rows != a.Cols {
		x, rank, err := CLeastSquares(a, b)
		info.LeastSquares, info.Rank = true, rank
		info.Singular = rank < min(a.Rows, a.Cols)
		return x, info, err
	}
	x, rc, sing, err := CSolve(a, b)
	info.RCond, info.Singular, info.Rank = rc, sing, a.Rows
	return x, info, err
}

// CRightDivide computes B / A for complex matrices, i.e. (A.' \ B.').'.
func CRightDivide(b, a *CMat) (*CMat, SolveInfo, error) {
	if err := checkCMats(a, b); err != nil {
		return nil, SolveInfo{RCond: math.NaN()}, err
	}
	if a.Cols != b.Cols {
		return nil, SolveInfo{RCond: math.NaN()}, ErrDimMismatch{"CRightDivide", b.Rows, b.Cols, a.Rows, a.Cols}
	}
	x, info, err := CLeftDivide(a.T(), b.T())
	if err != nil {
		return nil, info, err
	}
	return x.T(), info, nil
}
