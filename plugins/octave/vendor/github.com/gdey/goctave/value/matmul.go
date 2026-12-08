package value

import "math"

// matMul computes the matrix product of two non-scalar arrays.
func matMul(a, b *Array) (Value, error) {
	if a.class.IsInteger() || b.class.IsInteger() {
		// Octave defines integer matrix products only with a scalar factor.
		return nil, binopErr(OpMul, a, b)
	}
	if len(a.dims) != 2 || len(b.dims) != 2 {
		// Octave reports an N-d operand as a matrix with its trailing
		// dimensions folded into the columns.
		return nil, errID(IDNonconformant, "operator *: nonconformant arguments (op1 is %s, op2 is %s)",
			DimsString(foldDims(a.dims, 2)), DimsString(foldDims(b.dims, 2)))
	}
	m, k, n := a.dims[0], a.dims[1], b.dims[1]
	if k != b.dims[0] {
		return nil, errID(IDNonconformant, "operator *: nonconformant arguments (op1 is %s, op2 is %s)", DimsString(a.dims), DimsString(b.dims))
	}
	rc := Double
	if a.class == Single || b.class == Single {
		rc = Single
	}
	rd := []int{m, n}
	if a.IsComplex() || b.IsComplex() {
		return complexResult(rc, rd, mulKernel(storeC128(a.data), storeC128(b.data), m, k, n)), nil
	}
	return newArray(rc, rd, fromF64(rc, mulKernel(storeF64(a.data), storeF64(b.data), m, k, n))), nil
}

// pollWork is the number of inner-loop operations between two polls for a
// stop request in the long-running kernels.
const pollWork = 1 << 22

// mulKernel multiplies an m x k by a k x n column-major matrix, walking
// columns so the inner loop is a contiguous axpy.
func mulKernel[T float64 | complex128](a, b []T, m, k, n int) []T {
	c := mk[T](satMul(m, n))
	if m == 0 || n == 0 {
		return c
	}
	if af, ok := any(a).([]float64); ok {
		// Real products accumulate each inner product in k order with a
		// fused multiply-add, like the BLAS of the reference Octave
		// build: hilb(2) * invhilb(2) is not exactly the identity.
		bf, cf := any(b).([]float64), any(c).([]float64)
		step := GemmChunk(m, k)
		for j := 0; j < n; j += step {
			checkPoll()
			GemmColumns(cf, af, bf, m, k, n, j, min(j+step, n))
		}
		return c
	}
	work := 0
	for j := 0; j < n; j++ {
		cj := c[j*m : (j+1)*m]
		for p := 0; p < k; p++ {
			if work += m; work >= pollWork {
				work = 0
				checkPoll()
			}
			s := b[p+j*k]
			ap := a[p*m : (p+1)*m]
			for i, x := range ap {
				cj[i] += x * s
			}
		}
	}
	return c
}

func eye(c Class, n int) *Array {
	a := Zeros(c, n, n)
	one := fromF64(c, []float64{1})
	for i := 0; i < n; i++ {
		a.data.scatter([]int{i + i*n}, one)
	}
	return a
}

// matPow computes a ^ b when at least one operand is not a scalar. A square
// matrix raised to a non-negative integer scalar is computed here by
// repeated squaring; everything else is delegated to Hooks.MatrixPower.
func matPow(a, b *Array) (Value, error) {
	if b.Numel() == 1 && !b.IsComplex() && !a.class.IsInteger() && !b.class.IsInteger() {
		if len(a.dims) != 2 || a.dims[0] != a.dims[1] {
			return nil, errf("for x^y, only square matrix arguments are permitted and one argument must be scalar.  Use .^ for elementwise power.")
		}
		e := b.Float(0)
		if e >= 0 && e == math.Trunc(e) && e <= 1<<30 {
			rc := Double
			if a.class == Single || b.class == Single {
				rc = Single
			}
			if e == 0 {
				// A^0 is the identity, a diagonal matrix.
				return MarkDiagMatrix(eye(rc, a.dims[0])), nil
			}
			var result Value = eye(rc, a.dims[0])
			var base Value = a
			var err error
			for n := int(e); n > 0; n >>= 1 {
				if n&1 == 1 {
					if result, err = matMulAny(result, base); err != nil {
						return nil, err
					}
				}
				if n > 1 {
					if base, err = matMulAny(base, base); err != nil {
						return nil, err
					}
				}
			}
			return result, nil
		}
	}
	if a.class.IsInteger() || b.class.IsInteger() {
		return nil, binopErr(OpPow, a, b)
	}
	if a.Numel() != 1 && b.Numel() != 1 {
		if len(a.dims) == 2 && len(b.dims) == 2 && a.dims[0] == a.dims[1] && b.dims[0] == b.dims[1] {
			return nil, errf("can't do A ^ B for A and B both matrices")
		}
		return nil, errf("for x^y, only square matrix arguments are permitted and one argument must be scalar.  Use .^ for elementwise power.")
	}
	if Hooks.MatrixPower == nil {
		return nil, errf("operator ^: matrix power is not wired (value.Hooks.MatrixPower is nil)")
	}
	return Hooks.MatrixPower(a, b)
}

// matMulAny multiplies two arrays that may have degenerated to scalars.
func matMulAny(a, b Value) (Value, error) {
	return Binary(OpMul, a, b)
}

func transposeValue(v Value, conj bool) (Value, error) {
	if v == nil {
		return nil, errf("invalid use of undefined value")
	}
	d := v.Dims()
	if len(d) != 2 {
		return nil, errf("transpose not defined for N-D objects")
	}
	perm := []int{1, 0}
	rd := []int{d[1], d[0]}
	switch x := v.(type) {
	case *Array:
		out := newArray(x.class, rd, x.data.permute(d, perm))
		out.dq = x.dq
		if conj {
			conjInPlace(out)
		}
		// The transpose of a diagonal matrix is a diagonal matrix.
		if x.diag && out.Numel() > 1 {
			out.diag = true
		}
		return out, nil
	case *Cell:
		data := permuteSlice(x.data, d, perm)
		shareAll(data)
		return &Cell{dims: rd, data: data}, nil
	case *Struct:
		out := &Struct{dims: rd, keys: append([]string(nil), x.keys...), vals: make([][]Value, len(x.keys))}
		for f := range x.keys {
			out.vals[f] = permuteSlice(x.vals[f], d, perm)
			shareAll(out.vals[f])
		}
		return out, nil
	}
	if conj {
		return nil, unopErr(OpHermitian, v)
	}
	return nil, unopErr(OpTranspose, v)
}

func conjInPlace(a *Array) {
	switch d := a.data.(type) {
	case vec[complex128]:
		for i, z := range d {
			d[i] = complex(real(z), -imag(z))
		}
	case vec[complex64]:
		for i, z := range d {
			d[i] = complex(real(z), -imag(z))
		}
	}
}

// Transpose implements the .' operator (plain transpose) for arrays, cells
// and struct arrays. N-d values are an error.
func Transpose(v Value) (Value, error) { return transposeValue(v, false) }

// CTranspose implements the ' operator (conjugate transpose).
func CTranspose(v Value) (Value, error) { return transposeValue(v, true) }

// AxpyFMA sets c[i] = a[i]*s + c[i] for every i < len(a); len(c) must be at
// least len(a). The multiply-add is fused where HardwareFMA is true.
func AxpyFMA(c, a []float64, s float64) { axpy(c, a, s, HardwareFMA) }

func axpy(c, a []float64, s float64, fused bool) {
	c = c[:len(a)] // one bounds check here instead of one per element
	if fused {
		for i, x := range a {
			c[i] = math.FMA(x, s, c[i])
		}
		return
	}
	for i, x := range a {
		c[i] = float64(x*s) + c[i]
	}
}

// softFMAInner is the longest inner dimension (the number of terms of each
// element's sum) for which products are still accumulated with fused
// multiply-adds where those are emulated in software (HardwareFMA false).
// Short sums are where a last-bit difference shows (hilb(3)*invhilb(3)
// prints as an exact identity only when fused), so they keep Octave's
// results; longer ones use a separate multiply and add, about 15 times
// faster there. The rule depends on the inner dimension only, so an
// element's value does not depend on how the product is split into
// columns.
const softFMAInner = 32

// GemmFused reports whether a product with inner dimension k is
// accumulated with fused multiply-adds: always where HardwareFMA,
// otherwise when k <= softFMAInner.
func GemmFused(k int) bool { return HardwareFMA || k <= softFMAInner }

// GemmChunk is the number of result columns to compute between two
// cancellation polls in a product with inner dimension k and m rows: a
// multiple of the four-column block, about pollWork multiply-adds.
func GemmChunk(m, k int) int {
	w := max(m*k, 1)
	return max(4, (pollWork/w)&^3)
}

// GemmColumns adds A*B to columns j0..j1-1 of C, for column-major A
// (m x k), B (k x n) and C (m x n). Every element is accumulated in k order
// with one multiply-add per term, fused as GemmFused(k) says, so the
// result does not depend on how the columns are split into calls. The
// columns are processed four at a time so each element of A is loaded once
// per four columns, which roughly triples the speed where memory traffic
// dominates (wasm in particular).
func GemmColumns(c, a, b []float64, m, k, n, j0, j1 int) {
	fused := GemmFused(k)
	j := j0
	for ; j+4 <= j1; j += 4 {
		c0 := c[j*m : (j+1)*m]
		c1 := c[(j+1)*m : (j+2)*m][:len(c0)]
		c2 := c[(j+2)*m : (j+3)*m][:len(c0)]
		c3 := c[(j+3)*m : (j+4)*m][:len(c0)]
		for p := 0; p < k; p++ {
			ap := a[p*m : (p+1)*m][:len(c0)]
			s0, s1, s2, s3 := b[p+j*k], b[p+(j+1)*k], b[p+(j+2)*k], b[p+(j+3)*k]
			if fused {
				for i, x := range ap {
					c0[i] = math.FMA(x, s0, c0[i])
					c1[i] = math.FMA(x, s1, c1[i])
					c2[i] = math.FMA(x, s2, c2[i])
					c3[i] = math.FMA(x, s3, c3[i])
				}
			} else {
				for i, x := range ap {
					c0[i] = float64(x*s0) + c0[i]
					c1[i] = float64(x*s1) + c1[i]
					c2[i] = float64(x*s2) + c2[i]
					c3[i] = float64(x*s3) + c3[i]
				}
			}
		}
	}
	for ; j < j1; j++ {
		cj := c[j*m : (j+1)*m]
		for p := 0; p < k; p++ {
			axpy(cj, a[p*m:(p+1)*m], b[p+j*k], fused)
		}
	}
}
