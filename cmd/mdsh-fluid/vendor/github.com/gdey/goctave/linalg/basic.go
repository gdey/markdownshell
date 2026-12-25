package linalg

import "math"

// Mul returns the matrix product a*b.
func Mul(a, b *Mat) (*Mat, error) {
	if err := checkMats(a, b); err != nil {
		return nil, err
	}
	if a.Cols != b.Rows {
		return nil, ErrDimMismatch{"Mul", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	return mul(a, b), nil
}

// mul multiplies conformant matrices, with gonum's Dgemm when that backend
// is selected and a is all finite (see mulGonum), otherwise natively.
func mul(a, b *Mat) *Mat {
	if useGonum() && a.Rows > 0 && a.Cols > 0 && b.Cols > 0 && a.allFinite() {
		if c, ok := mulGonum(a, b); ok {
			return c
		}
	}
	return mulNative(a, b)
}

// mulNative multiplies conformant matrices. The j-k-i loop order walks both
// the result and a down their columns (axpy form), which is cache friendly
// for column-major storage.
func mulNative(a, b *Mat) *Mat {
	c := New(a.Rows, b.Cols)
	m := a.Rows
	if m == 0 {
		return c
	}
	for j := 0; j < b.Cols; j++ {
		cj := c.Data[j*m : (j+1)*m]
		bj := b.Data[j*b.Rows : (j+1)*b.Rows]
		for k, bkj := range bj {
			// No zero-skip: 0*Inf and 0*NaN must propagate as NaN.
			ak := a.Data[k*m : (k+1)*m]
			for i, v := range ak {
				cj[i] += v * bkj
			}
		}
	}
	return c
}

// MulVec returns a*x for a vector x of length a.Cols.
func MulVec(a *Mat, x []float64) ([]float64, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	if a.Cols != len(x) {
		return nil, ErrDimMismatch{"MulVec", a.Rows, a.Cols, len(x), 1}
	}
	y := make([]float64, a.Rows)
	for k, xk := range x {
		ak := a.col(k)
		for i, v := range ak {
			y[i] += v * xk
		}
	}
	return y, nil
}

// Add returns a+b.
func Add(a, b *Mat) (*Mat, error) {
	if err := checkMats(a, b); err != nil {
		return nil, err
	}
	if a.Rows != b.Rows || a.Cols != b.Cols {
		return nil, ErrDimMismatch{"Add", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	c := a.Clone()
	for i, v := range b.Data {
		c.Data[i] += v
	}
	return c, nil
}

// Sub returns a-b.
func Sub(a, b *Mat) (*Mat, error) {
	if err := checkMats(a, b); err != nil {
		return nil, err
	}
	if a.Rows != b.Rows || a.Cols != b.Cols {
		return nil, ErrDimMismatch{"Sub", a.Rows, a.Cols, b.Rows, b.Cols}
	}
	c := a.Clone()
	for i, v := range b.Data {
		c.Data[i] -= v
	}
	return c, nil
}

// Scale returns s*a.
func Scale(a *Mat, s float64) *Mat {
	c := a.Clone()
	for i := range c.Data {
		c.Data[i] *= s
	}
	return c
}

// Kron returns the Kronecker product of a and b.
func Kron(a, b *Mat) (*Mat, error) {
	if err := checkMats(a, b); err != nil {
		return nil, err
	}
	k := New(a.Rows*b.Rows, a.Cols*b.Cols)
	for ja := 0; ja < a.Cols; ja++ {
		for jb := 0; jb < b.Cols; jb++ {
			col := k.col(ja*b.Cols + jb)
			for ia := 0; ia < a.Rows; ia++ {
				av := a.Data[ia+ja*a.Rows]
				for ib := 0; ib < b.Rows; ib++ {
					col[ia*b.Rows+ib] = av * b.Data[ib+jb*b.Rows]
				}
			}
		}
	}
	return k, nil
}

// Trace returns the sum of the diagonal of a square matrix (0 for empty).
func Trace(a *Mat) (float64, error) {
	if err := checkMats(a); err != nil {
		return 0, err
	}
	if a.Rows != a.Cols {
		return 0, ErrNotSquare
	}
	t := 0.0
	for i := 0; i < a.Rows; i++ {
		t += a.Data[i+i*a.Rows]
	}
	return t, nil
}

// Bandwidth returns the lower and upper bandwidth of a: the largest i-j
// (lower) and j-i (upper) over the non-zero elements.
func Bandwidth(a *Mat) (lower, upper int) {
	if !a.valid() {
		return 0, 0
	}
	for j := 0; j < a.Cols; j++ {
		for i := 0; i < a.Rows; i++ {
			if a.Data[i+j*a.Rows] != 0 {
				if i-j > lower {
					lower = i - j
				}
				if j-i > upper {
					upper = j - i
				}
			}
		}
	}
	return lower, upper
}

// IsBanded reports whether a has lower bandwidth <= lower and upper
// bandwidth <= upper (Octave's isbanded).
func IsBanded(a *Mat, lower, upper int) bool {
	l, u := Bandwidth(a)
	return a.valid() && l <= lower && u <= upper
}

// IsUpperTriangular reports whether all elements below the diagonal are zero.
func IsUpperTriangular(a *Mat) bool {
	l, _ := Bandwidth(a)
	return a.valid() && l == 0
}

// IsLowerTriangular reports whether all elements above the diagonal are zero.
func IsLowerTriangular(a *Mat) bool {
	_, u := Bandwidth(a)
	return a.valid() && u == 0
}

// IsDiagonal reports whether all off-diagonal elements are zero.
func IsDiagonal(a *Mat) bool {
	l, u := Bandwidth(a)
	return a.valid() && l == 0 && u == 0
}

// IsSymmetric reports whether a is square and |a(i,j)-a(j,i)| <= tol*norm1(a)
// for all i, j. tol = 0 demands exact symmetry. NaN elements make it false.
func IsSymmetric(a *Mat, tol float64) bool {
	if !a.valid() || a.Rows != a.Cols {
		return false
	}
	n := a.Rows
	thr := 0.0
	if tol > 0 {
		thr = tol * Norm1(a)
	}
	for j := 0; j < n; j++ {
		for i := 0; i <= j; i++ {
			x, y := a.Data[i+j*n], a.Data[j+i*n]
			if x != x || y != y {
				return false
			}
			if x != y && !(math.Abs(x-y) <= thr) {
				return false
			}
		}
	}
	return true
}

// Norm1 returns the matrix 1-norm (maximum absolute column sum).
func Norm1(a *Mat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	mx := 0.0
	for j := 0; j < a.Cols; j++ {
		s := 0.0
		for _, v := range a.col(j) {
			s += math.Abs(v)
		}
		if s > mx || s != s {
			mx = s
			if s != s {
				return s
			}
		}
	}
	return mx
}

// NormInf returns the matrix infinity-norm (maximum absolute row sum).
func NormInf(a *Mat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	sums := make([]float64, a.Rows)
	for j := 0; j < a.Cols; j++ {
		for i, v := range a.col(j) {
			sums[i] += math.Abs(v)
		}
	}
	mx := 0.0
	for _, s := range sums {
		if s != s {
			return s
		}
		if s > mx {
			mx = s
		}
	}
	return mx
}

// NormFro returns the Frobenius norm.
func NormFro(a *Mat) float64 {
	if !a.valid() {
		return math.NaN()
	}
	return nrm2(a.Data)
}

// Norm2 returns the spectral norm (largest singular value); 0 for empty.
func Norm2(a *Mat) (float64, error) {
	if err := checkMats(a); err != nil {
		return 0, err
	}
	if a.IsEmpty() {
		return 0, nil
	}
	if a.Rows == 1 || a.Cols == 1 {
		return nrm2(a.Data), nil
	}
	if !a.allFinite() {
		for _, v := range a.Data {
			if v != v {
				return math.NaN(), nil
			}
		}
		return math.Inf(1), nil
	}
	s, err := SingularValues(a)
	if err != nil {
		return 0, err
	}
	return s[0], nil
}

// VecNorm returns the p-norm of a vector. p may be +Inf (max |x|), -Inf
// (min |x|), 0 (number of non-zeros), or any other real number, for which it
// is (sum |x|^p)^(1/p). The empty vector has norm 0.
func VecNorm(x []float64, p float64) float64 {
	if len(x) == 0 {
		return 0
	}
	for _, v := range x {
		if v != v {
			return math.NaN()
		}
	}
	if p != p {
		return math.NaN()
	}
	mx, mn := 0.0, math.Inf(1)
	for _, v := range x {
		a := math.Abs(v)
		mx = math.Max(mx, a)
		mn = math.Min(mn, a)
	}
	switch {
	case math.IsInf(p, 1):
		return mx
	case math.IsInf(p, -1):
		return mn
	case p == 0:
		c := 0.0
		for _, v := range x {
			if v != 0 {
				c++
			}
		}
		return c
	case p == 2:
		return nrm2(x)
	case p == 1:
		s := 0.0
		for _, v := range x {
			s += math.Abs(v)
		}
		return s
	}
	if p < 0 {
		if mn == 0 {
			return 0
		}
		if math.IsInf(mn, 0) {
			return mn
		}
		s := 0.0
		for _, v := range x {
			s += math.Pow(math.Abs(v)/mn, p)
		}
		return mn * math.Pow(s, 1/p)
	}
	if mx == 0 || math.IsInf(mx, 0) {
		return mx
	}
	s := 0.0
	for _, v := range x {
		s += math.Pow(math.Abs(v)/mx, p)
	}
	return mx * math.Pow(s, 1/p)
}
