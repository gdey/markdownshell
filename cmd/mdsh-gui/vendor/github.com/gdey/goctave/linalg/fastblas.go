package linalg

import (
	"gonum.org/v1/gonum/blas"
	blasgonum "gonum.org/v1/gonum/blas/gonum"
)

// fastBLAS is gonum's BLAS with faster pure-Go Dgemm and Dgemv (and Dger and Dtrsm, fastblas_l2.go). gonum
// implements these with SIMD assembly on amd64 and plain Go loops
// elsewhere; under WebAssembly those loops dominate every decomposition
// (LAPACK spends most of its time in them). These versions process four
// rows or columns at a time, so each load of an operand serves four
// results, which is about three times faster under wasm. It is installed
// only where gonum has no assembly worth keeping (fastblas_wasm.go).
//
// Results equal gonum's up to rounding: sums are formed in a different
// order. Calls the fast paths do not cover (both operands transposed) and
// invalid arguments go to gonum unchanged, so its argument checks and
// panics are kept.
type fastBLAS struct{ blasgonum.Implementation }

func isTrans(t blas.Transpose) bool { return t == blas.Trans || t == blas.ConjTrans }

func validTrans(t blas.Transpose) bool {
	return t == blas.NoTrans || t == blas.Trans || t == blas.ConjTrans
}

// Dgemm computes C = alpha * op(A) * op(B) + beta * C (row-major).
func (f fastBLAS) Dgemm(tA, tB blas.Transpose, m, n, k int, alpha float64, a []float64, lda int, b []float64, ldb int, beta float64, c []float64, ldc int) {
	aT, bT := isTrans(tA), isTrans(tB)
	ok := validTrans(tA) && validTrans(tB) && m >= 0 && n >= 0 && k >= 0 && !(aT && bT) && ldc >= max(1, n)
	if ok {
		if aT {
			ok = lda >= max(1, m) && (m == 0 || k == 0 || len(a) >= (k-1)*lda+m)
		} else {
			ok = lda >= max(1, k) && (m == 0 || k == 0 || len(a) >= (m-1)*lda+k)
		}
	}
	if ok {
		if bT {
			ok = ldb >= max(1, k) && (n == 0 || k == 0 || len(b) >= (n-1)*ldb+k)
		} else {
			ok = ldb >= max(1, n) && (n == 0 || k == 0 || len(b) >= (k-1)*ldb+n)
		}
	}
	if ok {
		ok = m == 0 || n == 0 || len(c) >= (m-1)*ldc+n
	}
	if !ok {
		f.Implementation.Dgemm(tA, tB, m, n, k, alpha, a, lda, b, ldb, beta, c, ldc)
		return
	}
	if m == 0 || n == 0 || ((alpha == 0 || k == 0) && beta == 1) {
		return
	}
	scaleRows(c, m, n, ldc, beta)
	if alpha == 0 || k == 0 {
		return
	}
	switch {
	case !aT && !bT:
		gemmNN(m, n, k, alpha, a, lda, b, ldb, c, ldc)
	case !aT && bT:
		gemmNT(m, n, k, alpha, a, lda, b, ldb, c, ldc)
	default:
		gemmTN(m, n, k, alpha, a, lda, b, ldb, c, ldc)
	}
}

// scaleRows multiplies the m x n matrix c by beta; beta 0 clears it (NaNs
// included), as BLAS requires.
func scaleRows(c []float64, m, n, ldc int, beta float64) {
	if beta == 1 {
		return
	}
	for i := 0; i < m; i++ {
		row := c[i*ldc : i*ldc+n]
		if beta == 0 {
			clear(row)
			continue
		}
		for j := range row {
			row[j] *= beta
		}
	}
}

// gemmNN: C += alpha * A * B, four rows of C per pass over a row of B.
func gemmNN(m, n, k int, alpha float64, a []float64, lda int, b []float64, ldb int, c []float64, ldc int) {
	i := 0
	for ; i+4 <= m; i += 4 {
		c0 := c[i*ldc : i*ldc+n]
		c1 := c[(i+1)*ldc : (i+1)*ldc+n][:len(c0)]
		c2 := c[(i+2)*ldc : (i+2)*ldc+n][:len(c0)]
		c3 := c[(i+3)*ldc : (i+3)*ldc+n][:len(c0)]
		l := 0
		for ; l+4 <= k; l += 4 {
			b0 := b[l*ldb : l*ldb+n][:len(c0)]
			b1 := b[(l+1)*ldb : (l+1)*ldb+n][:len(c0)]
			b2 := b[(l+2)*ldb : (l+2)*ldb+n][:len(c0)]
			b3 := b[(l+3)*ldb : (l+3)*ldb+n][:len(c0)]
			r0, r1, r2, r3 := a[i*lda+l:i*lda+l+4], a[(i+1)*lda+l:(i+1)*lda+l+4], a[(i+2)*lda+l:(i+2)*lda+l+4], a[(i+3)*lda+l:(i+3)*lda+l+4]
			a00, a01, a02, a03 := alpha*r0[0], alpha*r0[1], alpha*r0[2], alpha*r0[3]
			a10, a11, a12, a13 := alpha*r1[0], alpha*r1[1], alpha*r1[2], alpha*r1[3]
			a20, a21, a22, a23 := alpha*r2[0], alpha*r2[1], alpha*r2[2], alpha*r2[3]
			a30, a31, a32, a33 := alpha*r3[0], alpha*r3[1], alpha*r3[2], alpha*r3[3]
			for j, v := range b0 {
				w, x, y := b1[j], b2[j], b3[j]
				c0[j] = c0[j] + a00*v + a01*w + a02*x + a03*y
				c1[j] = c1[j] + a10*v + a11*w + a12*x + a13*y
				c2[j] = c2[j] + a20*v + a21*w + a22*x + a23*y
				c3[j] = c3[j] + a30*v + a31*w + a32*x + a33*y
			}
		}
		// Two columns of A per pass: each element of C is loaded and
		// stored once for two products, added in the same order as two
		// single passes would add them.
		for ; l+2 <= k; l += 2 {
			b0 := b[l*ldb : l*ldb+n][:len(c0)]
			b1 := b[(l+1)*ldb : (l+1)*ldb+n][:len(c0)]
			r0, r1, r2, r3 := a[i*lda+l:], a[(i+1)*lda+l:], a[(i+2)*lda+l:], a[(i+3)*lda+l:]
			a00, a01 := alpha*r0[0], alpha*r0[1]
			a10, a11 := alpha*r1[0], alpha*r1[1]
			a20, a21 := alpha*r2[0], alpha*r2[1]
			a30, a31 := alpha*r3[0], alpha*r3[1]
			for j, v := range b0 {
				w := b1[j]
				c0[j] = c0[j] + a00*v + a01*w
				c1[j] = c1[j] + a10*v + a11*w
				c2[j] = c2[j] + a20*v + a21*w
				c3[j] = c3[j] + a30*v + a31*w
			}
		}
		for ; l < k; l++ {
			br := b[l*ldb : l*ldb+n][:len(c0)]
			a0, a1, a2, a3 := alpha*a[i*lda+l], alpha*a[(i+1)*lda+l], alpha*a[(i+2)*lda+l], alpha*a[(i+3)*lda+l]
			for j, v := range br {
				c0[j] += a0 * v
				c1[j] += a1 * v
				c2[j] += a2 * v
				c3[j] += a3 * v
			}
		}
	}
	for ; i < m; i++ {
		ci := c[i*ldc : i*ldc+n]
		for l := 0; l < k; l++ {
			av := alpha * a[i*lda+l]
			br := b[l*ldb : l*ldb+n][:len(ci)]
			for j, v := range br {
				ci[j] += av * v
			}
		}
	}
}

// gemmNT: C += alpha * A * B', four dot products per pass over a row of A.
func gemmNT(m, n, k int, alpha float64, a []float64, lda int, b []float64, ldb int, c []float64, ldc int) {
	for i := 0; i < m; i++ {
		ar := a[i*lda : i*lda+k]
		ci := c[i*ldc : i*ldc+n]
		j := 0
		for ; j+4 <= n; j += 4 {
			b0 := b[j*ldb : j*ldb+k][:len(ar)]
			b1 := b[(j+1)*ldb : (j+1)*ldb+k][:len(ar)]
			b2 := b[(j+2)*ldb : (j+2)*ldb+k][:len(ar)]
			b3 := b[(j+3)*ldb : (j+3)*ldb+k][:len(ar)]
			var s0, s1, s2, s3 float64
			for l, v := range ar {
				s0 += v * b0[l]
				s1 += v * b1[l]
				s2 += v * b2[l]
				s3 += v * b3[l]
			}
			ci[j] += alpha * s0
			ci[j+1] += alpha * s1
			ci[j+2] += alpha * s2
			ci[j+3] += alpha * s3
		}
		for ; j < n; j++ {
			bj := b[j*ldb : j*ldb+k][:len(ar)]
			var s float64
			for l, v := range ar {
				s += v * bj[l]
			}
			ci[j] += alpha * s
		}
	}
}

// gemmTN: C += alpha * A' * B, four rows of C per pass over a row of B.
func gemmTN(m, n, k int, alpha float64, a []float64, lda int, b []float64, ldb int, c []float64, ldc int) {
	i := 0
	for ; i+4 <= m; i += 4 {
		c0 := c[i*ldc : i*ldc+n]
		c1 := c[(i+1)*ldc : (i+1)*ldc+n][:len(c0)]
		c2 := c[(i+2)*ldc : (i+2)*ldc+n][:len(c0)]
		c3 := c[(i+3)*ldc : (i+3)*ldc+n][:len(c0)]
		for l := 0; l < k; l++ {
			br := b[l*ldb : l*ldb+n][:len(c0)]
			ar := a[l*lda+i : l*lda+i+4]
			a0, a1, a2, a3 := alpha*ar[0], alpha*ar[1], alpha*ar[2], alpha*ar[3]
			for j, v := range br {
				c0[j] += a0 * v
				c1[j] += a1 * v
				c2[j] += a2 * v
				c3[j] += a3 * v
			}
		}
	}
	for ; i < m; i++ {
		ci := c[i*ldc : i*ldc+n]
		for l := 0; l < k; l++ {
			av := alpha * a[l*lda+i]
			br := b[l*ldb : l*ldb+n][:len(ci)]
			for j, v := range br {
				ci[j] += av * v
			}
		}
	}
}

// Dgemv computes y = alpha * op(A) * x + beta * y (row-major A, m x n).
func (f fastBLAS) Dgemv(tA blas.Transpose, m, n int, alpha float64, a []float64, lda int, x []float64, incX int, beta float64, y []float64, incY int) {
	aT := isTrans(tA)
	lenX, lenY := n, m
	if aT {
		lenX, lenY = m, n
	}
	ok := validTrans(tA) && m >= 0 && n >= 0 && lda >= max(1, n) && incX != 0 && incY != 0 &&
		(m == 0 || n == 0 || len(a) >= lda*(m-1)+n) &&
		(lenX == 0 || len(x) >= 1+(lenX-1)*abs(incX)) && (lenY == 0 || len(y) >= 1+(lenY-1)*abs(incY))
	if !ok {
		f.Implementation.Dgemv(tA, m, n, alpha, a, lda, x, incX, beta, y, incY)
		return
	}
	if m == 0 || n == 0 || (alpha == 0 && beta == 1) {
		return
	}
	// LAPACK often passes strided vectors (a column of a row-major matrix):
	// work on contiguous copies, which costs O(m+n) against O(m*n) work.
	if incX != 1 {
		x = gatherVec(x, lenX, incX)
	}
	if incY != 1 {
		yc := gatherVec(y, lenY, incY)
		f.Dgemv(tA, m, n, alpha, a, lda, x, 1, beta, yc, 1)
		scatterVec(y, yc, incY)
		return
	}
	y = y[:lenY]
	if beta != 1 {
		if beta == 0 {
			clear(y)
		} else {
			for i := range y {
				y[i] *= beta
			}
		}
	}
	if alpha == 0 {
		return
	}
	x = x[:lenX]
	if !aT {
		// y[i] += alpha * A(i,:) . x, four rows per pass over x.
		i := 0
		for ; i+4 <= m; i += 4 {
			a0 := a[i*lda : i*lda+n][:len(x)]
			a1 := a[(i+1)*lda : (i+1)*lda+n][:len(x)]
			a2 := a[(i+2)*lda : (i+2)*lda+n][:len(x)]
			a3 := a[(i+3)*lda : (i+3)*lda+n][:len(x)]
			var s0, s1, s2, s3 float64
			for j, v := range x {
				s0 += a0[j] * v
				s1 += a1[j] * v
				s2 += a2[j] * v
				s3 += a3[j] * v
			}
			y[i] += alpha * s0
			y[i+1] += alpha * s1
			y[i+2] += alpha * s2
			y[i+3] += alpha * s3
		}
		for ; i < m; i++ {
			ai := a[i*lda : i*lda+n][:len(x)]
			var s float64
			for j, v := range x {
				s += ai[j] * v
			}
			y[i] += alpha * s
		}
		return
	}
	// y += alpha * A' * x: four rows of A per pass over y.
	i := 0
	for ; i+4 <= m; i += 4 {
		a0 := a[i*lda : i*lda+n][:len(y)]
		a1 := a[(i+1)*lda : (i+1)*lda+n][:len(y)]
		a2 := a[(i+2)*lda : (i+2)*lda+n][:len(y)]
		a3 := a[(i+3)*lda : (i+3)*lda+n][:len(y)]
		t0, t1, t2, t3 := alpha*x[i], alpha*x[i+1], alpha*x[i+2], alpha*x[i+3]
		for j := range y {
			y[j] += t0*a0[j] + t1*a1[j] + t2*a2[j] + t3*a3[j]
		}
	}
	for ; i < m; i++ {
		ai := a[i*lda : i*lda+n][:len(y)]
		t := alpha * x[i]
		for j, v := range ai {
			y[j] += t * v
		}
	}
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// gatherVec copies the n elements of the BLAS vector (x, inc) into a new
// contiguous slice. With a negative increment the vector starts at the end
// of x, as BLAS defines.
func gatherVec(x []float64, n, inc int) []float64 {
	out := make([]float64, n)
	k := 0
	if inc < 0 {
		k = (1 - n) * inc
	}
	for i := range out {
		out[i] = x[k]
		k += inc
	}
	return out
}

// scatterVec writes the contiguous src back into the BLAS vector (y, inc).
func scatterVec(y, src []float64, inc int) {
	n := len(src)
	k := 0
	if inc < 0 {
		k = (1 - n) * inc
	}
	for _, v := range src {
		y[k] = v
		k += inc
	}
}
