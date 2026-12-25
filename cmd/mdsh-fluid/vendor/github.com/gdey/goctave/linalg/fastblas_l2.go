package linalg

import "gonum.org/v1/gonum/blas"

// Dger computes A += alpha * x * y' (row-major), four rows at a time so
// each load of y serves four rows. Every element gets the same operation
// as in gonum (a += (alpha*x[i]) * y[j]), so results are identical where
// the compiler does not fuse multiply-adds (wasm, amd64). Strides other
// than a positive incX and a unit incY, and invalid arguments, go to gonum.
func (f fastBLAS) Dger(m, n int, alpha float64, x []float64, incX int, y []float64, incY int, a []float64, lda int) {
	if m < 0 || n < 0 || incX <= 0 || incY != 1 || lda < max(1, n) {
		f.Implementation.Dger(m, n, alpha, x, incX, y, incY, a, lda)
		return
	}
	if m == 0 || n == 0 {
		return
	}
	if len(x) <= (m-1)*incX || len(y) < n || len(a) < lda*(m-1)+n {
		f.Implementation.Dger(m, n, alpha, x, incX, y, incY, a, lda)
		return
	}
	if alpha == 0 {
		return
	}
	y = y[:n]
	i := 0
	for ; i+4 <= m; i += 4 {
		t0, t1 := alpha*x[i*incX], alpha*x[(i+1)*incX]
		t2, t3 := alpha*x[(i+2)*incX], alpha*x[(i+3)*incX]
		r0 := a[i*lda : i*lda+n]
		r1 := a[(i+1)*lda : (i+1)*lda+n]
		r2 := a[(i+2)*lda : (i+2)*lda+n]
		r3 := a[(i+3)*lda : (i+3)*lda+n]
		for j, yj := range y {
			r0[j] += t0 * yj
			r1[j] += t1 * yj
			r2[j] += t2 * yj
			r3[j] += t3 * yj
		}
	}
	for ; i < m; i++ {
		t := alpha * x[i*incX]
		r := a[i*lda : i*lda+n]
		for j, yj := range y {
			r[j] += t * yj
		}
	}
}

// Dtrsm solves op(A) * X = alpha * B or X * op(A) = alpha * B, writing X
// over B (row-major). The left-side, untransposed cases (those of LU
// factorisation and solves) subtract four earlier rows of X at a time, in
// the same order and with the same skipping of zero coefficients as gonum,
// so each row of B is loaded once per four rows instead of once per row.
// Other cases and invalid arguments go to gonum.
func (f fastBLAS) Dtrsm(s blas.Side, ul blas.Uplo, tA blas.Transpose, d blas.Diag, m, n int, alpha float64, a []float64, lda int, b []float64, ldb int) {
	ok := s == blas.Left && tA == blas.NoTrans && (ul == blas.Lower || ul == blas.Upper) &&
		(d == blas.Unit || d == blas.NonUnit) && m >= 0 && n >= 0 && lda >= max(1, m) && ldb >= max(1, n)
	if ok && m > 0 && n > 0 {
		ok = len(a) >= lda*(m-1)+m && len(b) >= ldb*(m-1)+n
	}
	if !ok {
		f.Implementation.Dtrsm(s, ul, tA, d, m, n, alpha, a, lda, b, ldb)
		return
	}
	if m == 0 || n == 0 {
		return
	}
	if alpha == 0 {
		for i := 0; i < m; i++ {
			clear(b[i*ldb : i*ldb+n])
		}
		return
	}
	nonUnit := d == blas.NonUnit
	row := func(k int) []float64 { return b[k*ldb : k*ldb+n] }
	solveRow := func(i int, ks []int) {
		bi := row(i)
		if alpha != 1 {
			for j := range bi {
				bi[j] *= alpha
			}
		}
		// ks lists the columns of row i of A to eliminate, in gonum's order.
		ai := a[i*lda:]
		p := 0
		for p < len(ks) {
			// Gather up to four nonzero coefficients, as gonum skips zeros.
			var kk [4]int
			var vv [4]float64
			c := 0
			for p < len(ks) && c < 4 {
				if v := ai[ks[p]]; v != 0 {
					kk[c], vv[c] = ks[p], v
					c++
				}
				p++
			}
			switch c {
			case 4:
				r0, r1, r2, r3 := row(kk[0]), row(kk[1]), row(kk[2]), row(kk[3])
				v0, v1, v2, v3 := -vv[0], -vv[1], -vv[2], -vv[3]
				for j := range bi {
					x := bi[j]
					x += v0 * r0[j]
					x += v1 * r1[j]
					x += v2 * r2[j]
					x += v3 * r3[j]
					bi[j] = x
				}
			default:
				for q := 0; q < c; q++ {
					r, v := row(kk[q]), -vv[q]
					for j := range bi {
						bi[j] += v * r[j]
					}
				}
			}
		}
		if nonUnit {
			t := 1 / ai[i]
			for j := range bi {
				bi[j] *= t
			}
		}
	}
	ks := make([]int, 0, m)
	if ul == blas.Upper {
		for i := m - 1; i >= 0; i-- {
			ks = ks[:0]
			for k := i + 1; k < m; k++ {
				ks = append(ks, k)
			}
			solveRow(i, ks)
		}
		return
	}
	for i := 0; i < m; i++ {
		ks = ks[:0]
		for k := 0; k < i; k++ {
			ks = append(ks, k)
		}
		solveRow(i, ks)
	}
}
