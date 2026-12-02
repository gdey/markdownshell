package linalg

import "math"

// Cholesky computes the upper-triangular R with R'*R = A for a symmetric
// positive-definite matrix. Only the upper triangle of a is read.
//
// If A is not positive definite the error is ErrNotPosDef{Index: p} and the
// returned matrix is the (p-1)-by-(p-1) factor of the leading block, i.e.
// R'*R = A(1:p-1, 1:p-1), matching Octave's [R, p] = chol(A).
func Cholesky(a *Mat) (*Mat, error) {
	if err := checkMats(a); err != nil {
		return nil, err
	}
	if a.Rows != a.Cols {
		return nil, ErrNotSquare
	}
	n := a.Rows
	if useGonum() && n > 0 && a.allFinite() {
		// A failure (not positive definite) is redone natively, which finds
		// the index of the offending pivot and the partial factor.
		if r, ok := choleskyGonum(a); ok {
			return r, nil
		}
	}
	r := New(n, n)
	for j := 0; j < n; j++ {
		rj := r.col(j)
		for i := 0; i < j; i++ {
			ri := r.col(i)
			s := a.Data[i+j*n]
			for k := 0; k < i; k++ {
				s -= ri[k] * rj[k]
			}
			rj[i] = s / ri[i]
		}
		d := a.Data[j+j*n]
		for k := 0; k < j; k++ {
			d -= rj[k] * rj[k]
		}
		if !(d > 0) || math.IsInf(d, 0) {
			part := New(j, j)
			for c := 0; c < j; c++ {
				copy(part.col(c), r.col(c)[:j])
			}
			return part, ErrNotPosDef{Index: j + 1}
		}
		rj[j] = math.Sqrt(d)
	}
	return r, nil
}
