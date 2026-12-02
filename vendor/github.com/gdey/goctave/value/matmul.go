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
		work := 0
		for j := 0; j < n; j++ {
			cj := cf[j*m : (j+1)*m]
			for p := 0; p < k; p++ {
				if work += m; work >= pollWork {
					work = 0
					checkPoll()
				}
				s := bf[p+j*k]
				ap := af[p*m : (p+1)*m]
				for i, x := range ap {
					cj[i] = math.FMA(x, s, cj[i])
				}
			}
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
