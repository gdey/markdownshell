package linalg

import (
	"math"
	"sort"
)

// tridiagonalize reduces the symmetric matrix s (overwritten) to
// tridiagonal form by Householder similarity transformations. It returns the
// diagonal d, the sub-diagonal e (e[i] couples d[i] and d[i+1]; e[n-1] = 0)
// and, when wantQ is true, the orthogonal Q with A = Q*T*Q'.
func tridiagonalize(s *Mat, wantQ bool) (d, e []float64, q *Mat) {
	n := s.Rows
	d = make([]float64, n)
	e = make([]float64, n)
	taus := make([]float64, n)
	p := make([]float64, n)
	for k := 0; k < n-2; k++ {
		v := s.col(k)[k+1:]
		beta, tau := house(v)
		taus[k] = tau
		d[k] = s.Data[k+k*n]
		e[k] = beta
		if tau == 0 {
			continue
		}
		r := n - k - 1
		// p = tau * S22 * v, with v[0] = 1.
		pp := p[:r]
		for i := range pp {
			pp[i] = 0
		}
		for j := 0; j < r; j++ {
			vj := 1.0
			if j > 0 {
				vj = v[j]
			}
			col := s.col(k + 1 + j)[k+1:]
			t := tau * vj
			for i, c := range col {
				pp[i] += c * t
			}
		}
		dot := pp[0]
		for i := 1; i < r; i++ {
			dot += pp[i] * v[i]
		}
		kk := 0.5 * tau * dot
		pp[0] -= kk
		for i := 1; i < r; i++ {
			pp[i] -= kk * v[i]
		}
		// S22 -= v*w' + w*v'
		for j := 0; j < r; j++ {
			vj := 1.0
			if j > 0 {
				vj = v[j]
			}
			wj := pp[j]
			col := s.col(k + 1 + j)[k+1:]
			col[0] -= wj + pp[0]*vj
			for i := 1; i < r; i++ {
				col[i] -= v[i]*wj + pp[i]*vj
			}
		}
	}
	if n >= 2 {
		d[n-2] = s.Data[(n-2)+(n-2)*n]
		e[n-2] = s.Data[(n-1)+(n-2)*n]
	}
	if n >= 1 {
		d[n-1] = s.Data[(n-1)+(n-1)*n]
	}
	if !wantQ {
		return d, e, nil
	}
	q = Identity(n)
	for k := n - 3; k >= 0; k-- {
		if taus[k] == 0 {
			continue
		}
		v := s.col(k)[k+1:]
		for j := k + 1; j < n; j++ {
			applyHouse(v, taus[k], q.col(j)[k+1:])
		}
	}
	return d, e, q
}

// tridiagQL finds the eigenvalues of the symmetric tridiagonal matrix (d, e)
// by the implicit QL algorithm with Wilkinson shifts, accumulating the
// rotations into the columns of z when it is non-nil.
func tridiagQL(d, e []float64, z *Mat) error {
	n := len(d)
	const maxIter = 60
	for l := 0; l < n; l++ {
		for iter := 0; ; iter++ {
			m := l
			for ; m < n-1; m++ {
				if math.Abs(e[m]) <= Eps*(math.Abs(d[m])+math.Abs(d[m+1])) {
					break
				}
			}
			if m == l {
				break
			}
			if iter == maxIter {
				return ErrNoConvergence
			}
			g := (d[l+1] - d[l]) / (2 * e[l])
			r := math.Hypot(g, 1)
			g = d[m] - d[l] + e[l]/(g+math.Copysign(r, g))
			s, c, p := 1.0, 1.0, 0.0
			i := m - 1
			for ; i >= l; i-- {
				f := s * e[i]
				b := c * e[i]
				r = math.Hypot(f, g)
				e[i+1] = r
				if r == 0 {
					d[i+1] -= p
					e[m] = 0
					break
				}
				s = f / r
				c = g / r
				g = d[i+1] - p
				r = (d[i]-g)*s + 2*c*b
				p = s * r
				d[i+1] = g + p
				g = c*r - b
				if z != nil {
					zi, zi1 := z.col(i), z.col(i+1)
					for k, a := range zi {
						f := zi1[k]
						zi1[k] = s*a + c*f
						zi[k] = c*a - s*f
					}
				}
			}
			if r == 0 && i >= l {
				continue
			}
			d[l] -= p
			e[l] = g
			e[m] = 0
		}
	}
	return nil
}

func symEig(a *Mat, wantV bool) ([]float64, *Mat, error) {
	if err := checkMats(a); err != nil {
		return nil, nil, err
	}
	if a.Rows != a.Cols {
		return nil, nil, ErrNotSquare
	}
	if !a.allFinite() {
		return nil, nil, ErrNonFinite
	}
	n := a.Rows
	s := New(n, n)
	scale := 0.0
	for j := 0; j < n; j++ {
		for i := j; i < n; i++ {
			v := a.Data[i+j*n]
			s.Data[i+j*n] = v
			s.Data[j+i*n] = v
			scale = math.Max(scale, math.Abs(v))
		}
	}
	if scale == 0 {
		scale = 1
	}
	// Scale to avoid overflow/underflow in the reductions.
	scale = math.Pow(2, math.Round(math.Log2(scale)))
	for i := range s.Data {
		s.Data[i] /= scale
	}
	d, e, q := tridiagonalize(s, wantV)
	if err := tridiagQL(d, e, q); err != nil {
		return nil, nil, err
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return d[order[i]] < d[order[j]] })
	vals := make([]float64, n)
	var v *Mat
	if wantV {
		v = New(n, n)
	}
	for j, o := range order {
		vals[j] = d[o] * scale
		if wantV {
			copy(v.col(j), q.col(o))
		}
	}
	return vals, v, nil
}

// SymEig computes the eigenvalues (ascending) and orthonormal eigenvectors
// (columns of v) of a real symmetric matrix by Householder
// tridiagonalisation followed by implicit QL iteration. Only the lower
// triangle of a is read.
func SymEig(a *Mat) (vals []float64, v *Mat, err error) {
	return symEig(a, true)
}

// SymEigVals returns the eigenvalues of a real symmetric matrix in ascending
// order. Only the lower triangle of a is read.
func SymEigVals(a *Mat) ([]float64, error) {
	vals, _, err := symEig(a, false)
	return vals, err
}
