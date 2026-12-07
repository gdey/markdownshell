package linalg

import (
	"math"

	"gonum.org/v1/gonum/blas"
	blasgonum "gonum.org/v1/gonum/blas/gonum"
	"gonum.org/v1/gonum/lapack"
	lapackgonum "gonum.org/v1/gonum/lapack/gonum"
)

// The gonum kernels. gonum stores matrices row-major while Mat is
// column-major, so a Mat buffer read row-major is the transpose of the
// matrix. Where the transposed problem is the same computation (matrix
// product, Cholesky, triangular solves, triangular condition numbers) the
// buffer is handed over as it is; elsewhere the matrix is transposed on the
// way in and out, which costs O(mn) next to an O(n^3) factorisation and
// keeps LAPACK's pivoting, signs and orderings exactly as LAPACK defines
// them for A (and not for A').
//
// The symmetric eigensolver is deliberately not here. gonum v0.17.0's
// tridiagonal QL/QR routines mishandle matrices that contain decoupled
// blocks of very different magnitude: Dsterf (eigenvalues only) panics when
// it rescales a block, because it passes the matrix order as the stride of
// a vector to Dlascl, and Dsteqr does not reset its "block was rescaled"
// flag from one block to the next, so it silently multiplies the
// eigenvalues of a later block by the scale factor of an earlier one (the
// tridiagonal matrix diag(2e-140, 2e-140, 2, 2) with off-diagonals
// (1e-140, 0, 1) comes back with eigenvalues near 1e122 instead of 1 and
// 3). Dsyev is built on both and is also no faster than the native
// tridiagonal QL kernel at the sizes measured, so symEig stays native on
// every backend.
//
// Every function here returns ok == false when gonum reported a failure or
// panicked; the caller then runs the native kernel. Callers pass only
// non-empty, well-formed, all-finite matrices.

var (
	// gblas is the BLAS of the direct calls below: gonum's, or fastBLAS
	// where that is installed (fastblas_wasm.go).
	gblas   blas.Float64 = blasgonum.Implementation{}
	glapack lapackgonum.Implementation
)

// transposeBuf writes the transpose of the r-by-c column-major matrix src
// into dst, as a c-by-r column-major matrix: equivalently it converts an
// r-by-c matrix from column-major to row-major, or (called with the
// dimensions swapped) from row-major to column-major.
func transposeBuf(dst, src []float64, r, c int) {
	if r == 1 || c == 1 {
		copy(dst, src[:r*c])
		return
	}
	for j := 0; j < c; j++ {
		col := src[j*r : (j+1)*r]
		for i, v := range col {
			dst[i*c+j] = v
		}
	}
}

// rowMajor returns a row-major copy of m.
func rowMajor(m *Mat) []float64 {
	d := make([]float64, len(m.Data))
	transposeBuf(d, m.Data, m.Rows, m.Cols)
	return d
}

// fromRowMajor returns the r-by-c Mat whose row-major data is d.
func fromRowMajor(r, c int, d []float64) *Mat {
	m := New(r, c)
	transposeBuf(m.Data, d, c, r)
	return m
}

// transposeSquare transposes an n-by-n buffer in place.
func transposeSquare(d []float64, n int) {
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			d[i*n+j], d[j*n+i] = d[j*n+i], d[i*n+j]
		}
	}
}

func finiteSlice(d []float64) bool {
	for _, v := range d {
		if math.IsInf(v, 0) || v != v {
			return false
		}
	}
	return true
}

// lworkOf converts the optimal workspace size reported by a LAPACK
// workspace query into a slice length of at least minimum.
func lworkOf(q float64, minimum int) int {
	n := minimum
	if q == q && q < 1<<40 && int(q) > n {
		n = int(q)
	}
	return max(n, 1)
}

// mulGonum computes a*b with Dgemm. Read row-major the buffers hold a', b'
// and c', and c' = b'*a', so no copy is needed.
//
// Dgemm skips the terms whose left factor (here: an entry of b) is zero,
// which is only correct when the skipped products are zero, so the caller
// must ensure that a is all finite; b may hold anything.
func mulGonum(a, b *Mat) (c *Mat, ok bool) {
	m, k, n := a.Rows, a.Cols, b.Cols
	c = New(m, n)
	ok = viaGonum(func() {
		gblas.Dgemm(blas.NoTrans, blas.NoTrans, n, m, k, 1, b.Data, k, a.Data, m, 0, c.Data, m)
	})
	return c, ok
}

// permFromIpiv turns LAPACK's sequence of row interchanges into the
// permutation vector and its sign.
func permFromIpiv(m int, ipiv []int) (perm []int, sign int) {
	perm = make([]int, m)
	for i := range perm {
		perm[i] = i
	}
	sign = 1
	for i, p := range ipiv {
		if p != i {
			perm[i], perm[p] = perm[p], perm[i]
			sign = -sign
		}
	}
	return perm, sign
}

// luFactorGonum is LUFactor on Dgetrf.
func luFactorGonum(a *Mat) (f *LUFact, ok bool) {
	m, n := a.Rows, a.Cols
	rm := rowMajor(a)
	ipiv := make([]int, min(m, n))
	var regular bool
	if !viaGonum(func() { regular = glapack.Dgetrf(m, n, rm, n, ipiv) }) {
		return nil, false
	}
	f = &LUFact{LU: fromRowMajor(m, n, rm), ZeroPivot: !regular}
	f.Perm, f.Sign = permFromIpiv(m, ipiv)
	return f, true
}

// luSolveGonum overwrites the already row-permuted right-hand side b with
// U\(L\b) using two triangular solves. Read row-major the buffer of the
// compact factor holds L' above the diagonal (unit) and U' on and below it,
// and b holds b', so L*Y = B becomes Y'*L' = B' and U*X = Y becomes
// X'*U' = Y'.
func luSolveGonum(lu []float64, n int, b *Mat) bool {
	return viaGonum(func() {
		gblas.Dtrsm(blas.Right, blas.Upper, blas.NoTrans, blas.Unit, b.Cols, n, 1, lu, n, b.Data, n)
		gblas.Dtrsm(blas.Right, blas.Lower, blas.NoTrans, blas.NonUnit, b.Cols, n, 1, lu, n, b.Data, n)
	})
}

// solveGonum is Solve on LAPACK's own sequence Dgetrf, Dgecon, Dgetrs,
// for all-finite a and b. ok is false, and the caller redoes the work
// natively, when a pivot is exactly zero or the factors overflow: the
// Inf/NaN pattern of such a solution is defined by the native loops.
func solveGonum(a, b *Mat) (x *Mat, rcond float64, ok bool) {
	n, k := a.Rows, b.Cols
	rm := rowMajor(a)
	bm := rowMajor(b)
	ipiv := make([]int, n)
	anorm := Norm1(a)
	regular := false
	ok = viaGonum(func() {
		if !glapack.Dgetrf(n, n, rm, n, ipiv) || !finiteSlice(rm) {
			return
		}
		regular = true
		rcond = glapack.Dgecon(lapack.MaxColumnSum, n, rm, n, anorm, make([]float64, 4*n), make([]int, n))
		glapack.Dgetrs(blas.NoTrans, n, k, rm, n, ipiv, bm, k)
	})
	if !ok || !regular {
		return nil, 0, false
	}
	return fromRowMajor(n, k, bm), rcond, true
}

// luRCondGonum is LAPACK's 1-norm reciprocal condition estimate (Dgecon)
// for the compact n-by-n factor lu of a matrix with 1-norm anorm.
func luRCondGonum(lu *Mat, anorm float64) (rc float64, ok bool) {
	n := lu.Rows
	rm := rowMajor(lu)
	ok = viaGonum(func() {
		rc = glapack.Dgecon(lapack.MaxColumnSum, n, rm, n, anorm, make([]float64, 4*n), make([]int, n))
	})
	return rc, ok
}

// invGonum is Inv on Dgetrf, Dgecon and Dgetri. singular reports an exactly
// zero pivot or a zero condition estimate, for which no inverse is formed.
func invGonum(a *Mat) (inv *Mat, rcond float64, singular, ok bool) {
	n := a.Rows
	rm := rowMajor(a)
	ipiv := make([]int, n)
	anorm := Norm1(a)
	ok = viaGonum(func() {
		if !glapack.Dgetrf(n, n, rm, n, ipiv) {
			singular = true
			return
		}
		rcond = glapack.Dgecon(lapack.MaxColumnSum, n, rm, n, anorm, make([]float64, 4*n), make([]int, n))
		if rcond == 0 {
			singular = true
			return
		}
		var q [1]float64
		glapack.Dgetri(n, rm, n, ipiv, q[:], -1)
		work := make([]float64, lworkOf(q[0], n))
		if !glapack.Dgetri(n, rm, n, ipiv, work, len(work)) {
			singular = true
		}
	})
	if !ok || singular {
		return nil, 0, singular, ok
	}
	return fromRowMajor(n, n, rm), rcond, false, true
}

// triRCondGonum is LAPACK's 1-norm reciprocal condition estimate (Dtrcon)
// of a triangular matrix. Read row-major the buffer holds t', which is
// triangular the other way round, and rcond_1(t) = rcond_inf(t').
func triRCondGonum(t *Mat, upper bool) (rc float64, ok bool) {
	n := t.Rows
	uplo := blas.Lower
	if !upper {
		uplo = blas.Upper
	}
	ok = viaGonum(func() {
		rc = glapack.Dtrcon(lapack.MaxRowSum, uplo, blas.NonUnit, n, t.Data, n, make([]float64, 3*n), make([]int, n))
	})
	return rc, ok
}

// choleskyGonum is the successful path of Cholesky on Dpotrf. Read
// row-major the buffer holds a', whose lower triangle is the upper triangle
// of a; its lower Cholesky factor L, stored row-major, is the buffer of the
// upper factor R = L' stored column-major. ok is false when a is not
// positive definite (Dpotrf does not say where it stopped).
func choleskyGonum(a *Mat) (r *Mat, ok bool) {
	n := a.Rows
	r = a.Clone()
	var posdef bool
	if !viaGonum(func() { posdef = glapack.Dpotrf(blas.Lower, n, r.Data, n) }) || !posdef {
		return nil, false
	}
	for j := 0; j < n; j++ {
		col := r.Data[j*n : (j+1)*n]
		for i := j + 1; i < n; i++ {
			col[i] = 0
		}
	}
	return r, finiteSlice(r.Data)
}

// qrFactorGonum is QRFactor on Dgeqrf, or Dgeqp3 with column pivoting. The
// compact storage (R above, Householder vectors with implicit unit head
// below, tau) is the one QRFact uses.
func qrFactorGonum(a *Mat, pivot bool) (f *QRFact, ok bool) {
	m, n := a.Rows, a.Cols
	rm := rowMajor(a)
	tau := make([]float64, min(m, n))
	var jpvt []int
	ok = viaGonum(func() {
		var q [1]float64
		if pivot {
			jpvt = make([]int, n)
			for j := range jpvt {
				jpvt[j] = -1 // every column is free
			}
			glapack.Dgeqp3(m, n, rm, n, jpvt, tau, q[:], -1)
			work := make([]float64, lworkOf(q[0], 3*n+1))
			glapack.Dgeqp3(m, n, rm, n, jpvt, tau, work, len(work))
			return
		}
		glapack.Dgeqrf(m, n, rm, n, tau, q[:], -1)
		work := make([]float64, lworkOf(q[0], n))
		glapack.Dgeqrf(m, n, rm, n, tau, work, len(work))
	})
	if !ok {
		return nil, false
	}
	if pivot {
		seen := make([]bool, n)
		for _, p := range jpvt {
			if p < 0 || p >= n || seen[p] {
				return nil, false
			}
			seen[p] = true
		}
	}
	return &QRFact{QR: fromRowMajor(m, n, rm), Tau: tau, Perm: jpvt}, true
}

// qrQGonum forms the first cols columns of Q with Dorgqr.
func qrQGonum(f *QRFact, cols int) (q *Mat, ok bool) {
	m, k := f.QR.Rows, len(f.Tau)
	rm := make([]float64, m*cols)
	for j := 0; j < k; j++ {
		col := f.QR.Data[j*m : (j+1)*m]
		for i := j + 1; i < m; i++ {
			rm[i*cols+j] = col[i]
		}
	}
	ok = viaGonum(func() {
		var w [1]float64
		glapack.Dorgqr(m, cols, k, rm, cols, f.Tau, w[:], -1)
		work := make([]float64, lworkOf(w[0], cols))
		glapack.Dorgqr(m, cols, k, rm, cols, f.Tau, work, len(work))
	})
	if !ok {
		return nil, false
	}
	return fromRowMajor(m, cols, rm), true
}

// eigGonum is the general real eigensolver on Dgeev: eigenvalues in
// LAPACK's order (a complex pair as +imag then -imag), right eigenvectors
// of unit 2-norm, complex ones rotated so their largest component is real.
func eigGonum(a *Mat, wantV bool) (vals []complex128, v *CMat, ok bool) {
	n := a.Rows
	rm := rowMajor(a)
	wr, wi := make([]float64, n), make([]float64, n)
	job := lapack.RightEVNone
	var vr []float64
	ldvr := 1
	if wantV {
		job = lapack.RightEVCompute
		vr = make([]float64, n*n)
		ldvr = n
	}
	first := -1
	ok = viaGonum(func() {
		var q [1]float64
		glapack.Dgeev(lapack.LeftEVNone, job, n, rm, n, wr, wi, nil, 1, vr, ldvr, q[:], -1)
		work := make([]float64, lworkOf(q[0], 4*n))
		first = glapack.Dgeev(lapack.LeftEVNone, job, n, rm, n, wr, wi, nil, 1, vr, ldvr, work, len(work))
	})
	if !ok || first != 0 || !finiteSlice(wr) || !finiteSlice(wi) {
		return nil, nil, false
	}
	vals = make([]complex128, n)
	for j := range vals {
		vals[j] = complex(wr[j], wi[j])
	}
	if !wantV {
		return vals, nil, true
	}
	v = NewC(n, n)
	for j := 0; j < n; j++ {
		if wi[j] == 0 || j+1 >= n {
			col := v.col(j)
			for i := range col {
				col[i] = complex(vr[i*n+j], 0)
			}
			continue
		}
		c0, c1 := v.col(j), v.col(j+1)
		for i := range c0 {
			re, im := vr[i*n+j], vr[i*n+j+1]
			c0[i] = complex(re, im)
			c1[i] = complex(re, -im)
		}
		j++
	}
	return vals, v, true
}

// hessGonum is Hess on Dgehrd and Dorghr.
func hessGonum(a *Mat) (h, p *Mat, ok bool) {
	n := a.Rows
	rm := rowMajor(a)
	pm := make([]float64, n*n)
	tau := make([]float64, n-1)
	ok = viaGonum(func() {
		var q [1]float64
		glapack.Dgehrd(n, 0, n-1, rm, n, tau, q[:], -1)
		work := make([]float64, lworkOf(q[0], n))
		glapack.Dgehrd(n, 0, n-1, rm, n, tau, work, len(work))
		copy(pm, rm)
		glapack.Dorghr(n, 0, n-1, pm, n, tau, q[:], -1)
		work = make([]float64, lworkOf(q[0], n))
		glapack.Dorghr(n, 0, n-1, pm, n, tau, work, len(work))
	})
	if !ok {
		return nil, nil, false
	}
	clearBelowSubdiag(rm, n)
	return fromRowMajor(n, n, rm), fromRowMajor(n, n, pm), true
}

// clearBelowSubdiag zeroes the entries below the first subdiagonal of a
// row-major n-by-n matrix (where Dgehrd leaves its Householder vectors).
func clearBelowSubdiag(rm []float64, n int) {
	for i := 2; i < n; i++ {
		row := rm[i*n : i*n+i-1]
		for j := range row {
			row[j] = 0
		}
	}
}

// schurGonum is the real Schur decomposition as LAPACK's Dgees computes it
// without eigenvalue sorting: scale a matrix of extreme norm into range,
// isolate eigenvalues by permutation (Dgebal),
// reduce to Hessenberg form (Dgehrd, Dorghr), run the multishift QR
// algorithm (Dhseqr) and undo the permutation on the Schur vectors
// (Dgebak). 2-by-2 diagonal blocks come out in LAPACK's standard form.
func schurGonum(a *Mat) (t, z *Mat, ok bool) {
	n := a.Rows
	rm := rowMajor(a)
	// Dgees brings a matrix of extreme norm into range before iterating
	// (Dhseqr's deflation tests assume it); an exact power of two does it.
	scale, big := 1.0, 0.0
	for _, e := range rm {
		big = math.Max(big, math.Abs(e))
	}
	if big != 0 && (big < 1e-100 || big > 1e100) {
		scale = math.Pow(2, math.Round(math.Log2(big)))
		for i := range rm {
			rm[i] /= scale
		}
	}
	zm := make([]float64, n*n)
	unconverged := -1
	ok = viaGonum(func() {
		scale := make([]float64, n)
		ilo, ihi := glapack.Dgebal(lapack.Permute, n, rm, n, scale)
		tau := make([]float64, n-1)
		var q [1]float64
		glapack.Dgehrd(n, ilo, ihi, rm, n, tau, q[:], -1)
		work := make([]float64, lworkOf(q[0], n))
		glapack.Dgehrd(n, ilo, ihi, rm, n, tau, work, len(work))
		copy(zm, rm)
		glapack.Dorghr(n, ilo, ihi, zm, n, tau, q[:], -1)
		work = make([]float64, lworkOf(q[0], n))
		glapack.Dorghr(n, ilo, ihi, zm, n, tau, work, len(work))
		clearBelowSubdiag(rm, n)
		wr, wi := make([]float64, n), make([]float64, n)
		glapack.Dhseqr(lapack.EigenvaluesAndSchur, lapack.SchurOrig, n, ilo, ihi, rm, n, wr, wi, zm, n, q[:], -1)
		work = make([]float64, lworkOf(q[0], n))
		unconverged = glapack.Dhseqr(lapack.EigenvaluesAndSchur, lapack.SchurOrig, n, ilo, ihi, rm, n, wr, wi, zm, n, work, len(work))
		if unconverged != 0 {
			return
		}
		glapack.Dgebak(lapack.Permute, lapack.EVRight, n, ilo, ihi, scale, n, zm, n)
	})
	if scale != 1 {
		for i := range rm {
			rm[i] *= scale
		}
	}
	if !ok || unconverged != 0 || !finiteSlice(rm) || !finiteSlice(zm) {
		return nil, nil, false
	}
	clearBelowSubdiag(rm, n)
	return fromRowMajor(n, n, rm), fromRowMajor(n, n, zm), true
}

// svdGonum is the singular value decomposition on Dgesvd, with singular
// vector signs as LAPACK produces them for a (not for a'). The row-major
// buffer of V' that Dgesvd fills is the column-major buffer of V.
func svdGonum(a *Mat, wantUV, economy bool) (u *Mat, s []float64, v *Mat, ok bool) {
	m, n := a.Rows, a.Cols
	k := min(m, n)
	rm := rowMajor(a)
	s = make([]float64, k)
	jobU, jobVT := lapack.SVDNone, lapack.SVDNone
	ucols, vcols := m, n
	var um, vt []float64
	ldu, ldvt := 1, 1
	if wantUV {
		jobU, jobVT = lapack.SVDAll, lapack.SVDAll
		if economy {
			jobU, jobVT = lapack.SVDStore, lapack.SVDStore
			ucols, vcols = k, k
		}
		um, vt = make([]float64, m*ucols), make([]float64, vcols*n)
		ldu, ldvt = ucols, n
	}
	var converged bool
	ok = viaGonum(func() {
		var q [1]float64
		glapack.Dgesvd(jobU, jobVT, m, n, rm, n, s, um, ldu, vt, ldvt, q[:], -1)
		work := make([]float64, lworkOf(q[0], max(5*k, 3*k+max(m, n))))
		converged = glapack.Dgesvd(jobU, jobVT, m, n, rm, n, s, um, ldu, vt, ldvt, work, len(work))
	})
	if !ok || !converged || !finiteSlice(s) {
		return nil, nil, nil, false
	}
	if !wantUV {
		return nil, s, nil, true
	}
	return fromRowMajor(m, ucols, um), s, &Mat{Rows: n, Cols: vcols, Data: vt}, true
}
