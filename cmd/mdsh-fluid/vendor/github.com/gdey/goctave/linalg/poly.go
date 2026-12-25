package linalg

import (
	"math"
	"math/cmplx"
)

// Roots returns the roots of the polynomial with real coefficients c
// (highest power first), computed as the eigenvalues of the companion
// matrix. Leading zeros are dropped; trailing zeros contribute exact zero
// roots, which are appended after the others. Inf/NaN coefficients yield
// ErrNonFinite.
func Roots(c []float64) ([]complex128, error) {
	for _, v := range c {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, ErrNonFinite
		}
	}
	lo, hi := 0, len(c)
	for lo < hi && c[lo] == 0 {
		lo++
	}
	for hi > lo && c[hi-1] == 0 {
		hi--
	}
	nz := len(c) - hi
	if lo == hi {
		return []complex128{}, nil
	}
	c = c[lo:hi]
	n := len(c) - 1
	roots := make([]complex128, 0, n+nz)
	if n > 0 {
		comp := New(n, n)
		for j := 0; j < n; j++ {
			comp.Data[j*n] = -c[j+1] / c[0]
			if j+1 < n {
				comp.Data[j+1+j*n] = 1
			}
		}
		vals, err := EigVals(comp)
		if err != nil {
			return nil, err
		}
		roots = append(roots, vals...)
	}
	for i := 0; i < nz; i++ {
		roots = append(roots, 0)
	}
	return roots, nil
}

// CRoots returns the roots of a polynomial with complex coefficients (see [Roots]).
func CRoots(c []complex128) ([]complex128, error) {
	for _, v := range c {
		if cmplx.IsNaN(v) || cmplx.IsInf(v) {
			return nil, ErrNonFinite
		}
	}
	lo, hi := 0, len(c)
	for lo < hi && c[lo] == 0 {
		lo++
	}
	for hi > lo && c[hi-1] == 0 {
		hi--
	}
	nz := len(c) - hi
	if lo == hi {
		return []complex128{}, nil
	}
	c = c[lo:hi]
	n := len(c) - 1
	roots := make([]complex128, 0, n+nz)
	if n > 0 {
		comp := NewC(n, n)
		for j := 0; j < n; j++ {
			comp.Data[j*n] = -c[j+1] / c[0]
			if j+1 < n {
				comp.Data[j+1+j*n] = 1
			}
		}
		vals, err := CEigVals(comp)
		if err != nil {
			return nil, err
		}
		roots = append(roots, vals...)
	}
	for i := 0; i < nz; i++ {
		roots = append(roots, 0)
	}
	return roots, nil
}

// Poly returns the coefficients (highest power first, leading 1) of the
// monic polynomial with the given roots. When the roots are closed under
// complex conjugation the coefficients are real and their imaginary parts
// are set to exactly zero.
func Poly(roots []complex128) []complex128 {
	c := make([]complex128, 1, len(roots)+1)
	c[0] = 1
	for _, r := range roots {
		c = append(c, 0)
		for i := len(c) - 1; i >= 1; i-- {
			c[i] -= r * c[i-1]
		}
	}
	if conjClosed(roots) {
		for i, v := range c {
			c[i] = complex(real(v), 0)
		}
	}
	return c
}

// conjClosed reports whether the multiset of roots equals its conjugate.
func conjClosed(roots []complex128) bool {
	used := make([]bool, len(roots))
	for i, r := range roots {
		if imag(r) == 0 || used[i] {
			continue
		}
		found := false
		for j := i + 1; j < len(roots); j++ {
			if !used[j] && roots[j] == cmplx.Conj(r) {
				used[j], found = true, true
				break
			}
		}
		if !found {
			return false
		}
		used[i] = true
	}
	return true
}

// CharPoly returns the coefficients of the characteristic polynomial
// det(z*I - A) of a square real matrix (Octave's poly(A)), highest power first.
func CharPoly(a *Mat) ([]float64, error) {
	vals, err := EigVals(a)
	if err != nil {
		return nil, err
	}
	c := Poly(vals)
	out := make([]float64, len(c))
	for i, v := range c {
		out[i] = real(v)
	}
	return out, nil
}
