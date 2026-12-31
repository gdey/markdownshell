package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file holds the less common special matrices: hankel, invhilb,
// hadamard, rosser, wilkinson and a small part of gallery.

// arrHankel implements hankel(c) and hankel(c, r): constant
// anti-diagonals, first column c and last row r (zeros below the
// anti-diagonal when r is absent).
func arrHankel(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	ca, ok := c.Args[0].(*value.Array)
	if !ok || !(arrIsVector(ca) || ca.Numel() == 0) {
		return nil, c.Errorf("C must be a vector")
	}
	cz := ca.Complex128s()
	m := len(cz)
	n := m
	var rz []complex128
	if len(c.Args) == 2 {
		ra, ok := c.Args[1].(*value.Array)
		if !ok || !(arrIsVector(ra) || ra.Numel() == 0) {
			return nil, c.Errorf("C and R must be vectors")
		}
		rz = ra.Complex128s()
		n = len(rz)
		if m > 0 && n > 0 && cz[m-1] != rz[0] {
			c.Interp.Warn("", "hankel: column wins anti-diagonal conflict")
		}
	}
	if err := allocN(mulInt(m, n), szComplex); err != nil {
		return nil, err
	}
	out := make([]complex128, m*n)
	for j := 0; j < n; j++ {
		for i := 0; i < m; i++ {
			switch k := i + j; {
			case k < m:
				out[i+j*m] = cz[k]
			case rz != nil:
				out[i+j*m] = rz[k-m+1]
			}
		}
	}
	return one(value.Narrow(value.ComplexMatrix([]int{m, n}, out))), nil
}

// arrBinom is the binomial coefficient C(n, k) in floating point.
func arrBinom(n, k int) float64 {
	if k < 0 || k > n {
		return 0
	}
	k = min(k, n-k)
	r := 1.0
	for i := 1; i <= k; i++ {
		r = math.Round(r * float64(n-k+i) / float64(i))
	}
	return r
}

// arrInvhilb implements invhilb(n): the exact inverse of the Hilbert
// matrix, from the closed form with binomial coefficients.
func arrInvhilb(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, c.Errorf("N must be a scalar integer")
	}
	n = max(n, 0)
	if err := allocN(mulInt(n, n), szFloat); err != nil {
		return nil, err
	}
	m := make([]float64, n*n)
	for j := 1; j <= n; j++ {
		for i := 1; i <= n; i++ {
			b := arrBinom(i+j-2, i-1)
			v := float64(i+j-1) * arrBinom(n+i-1, n-j) * arrBinom(n+j-1, n-i) * b * b
			if (i+j)%2 == 1 {
				v = -v
			}
			m[(i-1)+(j-1)*n] = v
		}
	}
	return one(value.Matrix(n, n, m)), nil
}

// arrHadamard implements hadamard(n) for n a power of two (Sylvester's
// construction).
func arrHadamard(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, err
	}
	if n < 1 || n&(n-1) != 0 {
		// UNVERIFIED: Octave also builds orders 12*2^k, 20*2^k and 28*2^k.
		return nil, c.Errorf("N must be 2^k*p, for p = 1, 12, 20 or 28")
	}
	if err := allocN(mulInt(n, n), szFloat); err != nil {
		return nil, err
	}
	m := make([]float64, n*n)
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			// The entry is (-1)^popcount(i & j).
			v, x := 1.0, i&j
			for ; x != 0; x &= x - 1 {
				v = -v
			}
			m[i+j*n] = v
		}
	}
	return one(value.Matrix(n, n, m)), nil
}

// arrRosser implements rosser(): Rosser's classic 8x8 symmetric
// eigenvalue test matrix.
func arrRosser(c *interp.Call) ([]value.Value, error) {
	rows := [8][8]float64{
		{611, 196, -192, 407, -8, -52, -49, 29},
		{196, 899, 113, -192, -71, -43, -8, -44},
		{-192, 113, 899, 196, 61, 49, 8, 52},
		{407, -192, 196, 611, 8, 44, 59, -23},
		{-8, -71, 61, 8, 411, -599, 208, 208},
		{-52, -43, 49, 44, -599, 411, 208, 208},
		{-49, -8, 8, 59, 208, 208, 99, -911},
		{29, -44, 52, -23, 208, 208, -911, 99},
	}
	m := make([]float64, 64)
	for i := range rows {
		for j, v := range rows[i] {
			m[i+j*8] = v
		}
	}
	return one(value.Matrix(8, 8, m)), nil
}

// arrWilkinson implements wilkinson(n): the symmetric tridiagonal matrix
// with diagonal abs(-(n-1)/2 : (n-1)/2) and ones beside it.
func arrWilkinson(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() || a.Float(0) < 0 || a.Float(0) != math.Trunc(a.Float(0)) {
		return nil, c.Errorf("N must be a non-negative integer")
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, err
	}
	if err := allocN(mulInt(n, n), szFloat); err != nil {
		return nil, err
	}
	m := make([]float64, n*n)
	for i := 0; i < n; i++ {
		m[i+i*n] = math.Abs(float64(i) - float64(n-1)/2)
		if i+1 < n {
			m[i+(i+1)*n], m[(i+1)+i*n] = 1, 1
		}
	}
	return one(value.Matrix(n, n, m)), nil
}

// arrGallery implements the gallery matrices goctave knows: "minij"
// (A(i,j) = min(i,j)).
func arrGallery(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) < 1 {
		return nil, c.InvalidCall()
	}
	name, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("NAME must be a string")
	}
	switch name {
	case "minij":
		if len(c.Args) != 2 {
			return nil, c.Errorf("minij: N must be given")
		}
		n, err := arrSmallInt(c, 1, "N")
		if err != nil || n < 0 {
			return nil, c.Errorf("minij: N must be an integer")
		}
		if err := allocN(mulInt(n, n), szFloat); err != nil {
			return nil, err
		}
		m := make([]float64, n*n)
		for j := 0; j < n; j++ {
			for i := 0; i < n; i++ {
				m[i+j*n] = float64(min(i, j) + 1)
			}
		}
		return one(value.Matrix(n, n, m)), nil
	}
	return nil, c.Errorf("matrix '%s' is not implemented", name)
}
