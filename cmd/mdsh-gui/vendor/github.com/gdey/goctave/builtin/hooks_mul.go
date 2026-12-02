package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// mulHookWork is the number of scalar multiplications (m*k*n) above which
// a matrix product is computed here, column by column with cancellation
// polls, instead of by the uninterruptible kernel of package value.
const mulHookWork = 1 << 22

// matMulHook is the interpreter hook for the * operator. Small products
// and everything that is not a plain floating-point matrix product go to
// value.Binary; large products run on a kernel that performs exactly the
// same arithmetic (same loop order, fused multiply-add for real data) but
// polls for cancellation between columns, so the result does not depend
// on which path was taken.
func matMulHook(in *interp.Interp, op value.Op, a, b value.Value) (value.Value, error) {
	x, ok1 := a.(*value.Array)
	y, ok2 := b.(*value.Array)
	if !ok1 || !ok2 || x.Numel() == 1 || y.Numel() == 1 {
		return value.Binary(op, a, b)
	}
	xd, yd := x.Dims(), y.Dims()
	if len(xd) != 2 || len(yd) != 2 || xd[1] != yd[0] || !x.Class().IsFloat() || !y.Class().IsFloat() {
		return value.Binary(op, a, b)
	}
	m, k, n := xd[0], xd[1], yd[1]
	if err := allocDims(szFloat, m, n); err != nil {
		return nil, err
	}
	if work3(m, k, n) < mulHookWork || x.IsDiagMatrix() || y.IsDiagMatrix() || x.IsPermMatrix() || y.IsPermMatrix() {
		return value.Binary(op, a, b)
	}
	single := x.Class() == value.Single || y.Class() == value.Single
	var r value.Value
	if x.IsComplex() || y.IsComplex() {
		zs, err := mulPollComplex(x.Complex128s(), y.Complex128s(), m, k, n, in.Poll)
		if err != nil {
			return nil, err
		}
		r = value.Narrow(value.ComplexMatrix([]int{m, n}, zs))
	} else {
		xs, err := mulPollReal(x.Float64s(), y.Float64s(), m, k, n, in.Poll)
		if err != nil {
			return nil, err
		}
		r = value.New([]int{m, n}, xs)
	}
	if single {
		return value.ToSingle(r)
	}
	return r, nil
}

// mulPollReal multiplies an m x k by a k x n column-major matrix; each
// inner product is accumulated in k order with a fused multiply-add.
func mulPollReal(a, b []float64, m, k, n int, poll func() error) ([]float64, error) {
	c := make([]float64, m*n)
	work := 0
	for j := 0; j < n; j++ {
		cj := c[j*m : (j+1)*m]
		for p := 0; p < k; p++ {
			s := b[p+j*k]
			ap := a[p*m : (p+1)*m]
			for i, x := range ap {
				cj[i] = math.FMA(x, s, cj[i])
			}
			if work += m; work >= 1<<20 {
				work = 0
				if err := poll(); err != nil {
					return nil, err
				}
			}
		}
	}
	return c, nil
}

// mulPollComplex is mulPollReal for complex data (plain multiply-add).
func mulPollComplex(a, b []complex128, m, k, n int, poll func() error) ([]complex128, error) {
	c := make([]complex128, m*n)
	work := 0
	for j := 0; j < n; j++ {
		cj := c[j*m : (j+1)*m]
		for p := 0; p < k; p++ {
			s := b[p+j*k]
			ap := a[p*m : (p+1)*m]
			for i, x := range ap {
				cj[i] += x * s
			}
			if work += m; work >= 1<<19 {
				work = 0
				if err := poll(); err != nil {
					return nil, err
				}
			}
		}
	}
	return c, nil
}

// matPowIntHook computes a ^ e for a square floating-point matrix and a
// positive integer e by repeated squaring through matMulHook (the same
// sequence of products package value performs), so that large powers can
// be cancelled.
func matPowIntHook(in *interp.Interp, a, b value.Value) (value.Value, bool, error) {
	x, ok := a.(*value.Array)
	if !ok || !x.Class().IsFloat() || len(x.Dims()) != 2 || x.Dims()[0] != x.Dims()[1] ||
		x.IsDiagMatrix() || x.IsPermMatrix() {
		return nil, false, nil
	}
	nn := x.Dims()[0]
	if work3(nn, nn, nn) < mulHookWork {
		return nil, false, nil
	}
	e, err := value.ScalarFloat(b)
	if err != nil || e < 1 || e != math.Trunc(e) || e > 1<<30 || (b.Class() == value.Single && x.Class() != value.Single) {
		return nil, false, nil
	}
	// Start from the identity, as package value does.
	id := make([]float64, nn*nn)
	for i := 0; i < nn; i++ {
		id[i+i*nn] = 1
	}
	var result value.Value = value.New([]int{nn, nn}, id)
	if x.Class() == value.Single {
		if result, err = value.ToSingle(result); err != nil {
			return nil, true, err
		}
	}
	var base value.Value = a
	for k := int(e); k > 0; k >>= 1 {
		if k&1 == 1 {
			if result, err = matMulHook(in, value.OpMul, result, base); err != nil {
				return nil, true, err
			}
		}
		if k > 1 {
			if base, err = matMulHook(in, value.OpMul, base, base); err != nil {
				return nil, true, err
			}
		}
	}
	return result, true, nil
}
