package builtin

import (
	"math"
	"math/cmplx"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// wireValueHooks connects package value's matrix division and matrix
// power to linalg. These process-wide hooks cannot print warnings; the
// interpreter-level hooks installed by wireInterpHooks do.
func wireValueHooks() {
	value.Hooks.LeftDivide = func(a, b value.Value) (value.Value, error) {
		r, _, err := matDivide(heavy{}, true, a, b)
		return r, err
	}
	value.Hooks.RightDivide = func(a, b value.Value) (value.Value, error) {
		r, _, err := matDivide(heavy{}, false, a, b)
		return r, err
	}
	value.Hooks.MatrixPower = func(a, b value.Value) (value.Value, error) {
		r, _, err := matPower(heavy{}, a, b)
		return r, err
	}
}

const singularMsg = "matrix singular to machine precision"

// wireInterpHooks routes \, / and ^ through linalg with the
// singular-matrix warning.
func wireInterpHooks(in *interp.Interp) {
	in.SetScalarPassBinaryHook(value.OpLeftDiv, func(in *interp.Interp, op value.Op, a, b value.Value) (value.Value, error) {
		if a.Numel() == 1 || !isArray(a) || !isArray(b) {
			return value.Binary(op, a, b)
		}
		r, singular, err := matDivide(opH(in, `\\`), true, a, b)
		if err == nil && singular {
			in.Warn("Octave:singular-matrix", singularMsg)
		}
		return r, err
	})
	in.SetScalarPassBinaryHook(value.OpDiv, func(in *interp.Interp, op value.Op, a, b value.Value) (value.Value, error) {
		if b.Numel() == 1 || !isArray(a) || !isArray(b) {
			return value.Binary(op, a, b)
		}
		r, singular, err := matDivide(opH(in, "/"), false, a, b)
		if err == nil && singular {
			in.Warn("Octave:singular-matrix", singularMsg)
		}
		return r, err
	})
	in.SetScalarPassBinaryHook(value.OpMul, matMulHook)
	in.SetScalarPassBinaryHook(value.OpPow, func(in *interp.Interp, op value.Op, a, b value.Value) (value.Value, error) {
		if (a.Numel() == 1 && b.Numel() == 1) || !isArray(a) || !isArray(b) {
			return value.Binary(op, a, b)
		}
		if isNonNegIntScalar(b) {
			if r, handled, err := matPowIntHook(in, a, b); handled {
				return r, err
			}
			return value.Binary(op, a, b) // repeated squaring in value
		}
		r, singular, err := matPower(opH(in, "^"), a, b)
		if err == nil && singular {
			in.Warn("Octave:singular-matrix", singularMsg)
		}
		return r, err
	})
}

func isArray(v value.Value) bool {
	_, ok := v.(*value.Array)
	return ok
}

func isNonNegIntScalar(v value.Value) bool {
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() {
		return false
	}
	x := a.Float(0)
	return x >= 0 && x == math.Trunc(x)
}

// toMat converts a real 2-d array to a linalg.Mat (sharing storage for
// doubles; linalg never modifies its inputs).
func toMat(v value.Value) (*linalg.Mat, error) {
	xs, err := value.AsFloat64s(v)
	if err != nil {
		return nil, err
	}
	d := v.Dims()
	if len(d) != 2 {
		return nil, &value.Error{Msg: "operation not defined for N-D objects"}
	}
	return &linalg.Mat{Rows: d[0], Cols: d[1], Data: xs}, nil
}

// toCMat converts a 2-d array to a linalg.CMat.
func toCMat(v value.Value) (*linalg.CMat, error) {
	zs, err := value.AsComplex128s(v)
	if err != nil {
		return nil, err
	}
	d := v.Dims()
	if len(d) != 2 {
		return nil, &value.Error{Msg: "operation not defined for N-D objects"}
	}
	return &linalg.CMat{Rows: d[0], Cols: d[1], Data: zs}, nil
}

// fromMat converts a linalg result to a value (taking ownership).
func fromMat(m *linalg.Mat) value.Value {
	return value.New([]int{m.Rows, m.Cols}, m.Data)
}

// fromCMat converts a complex linalg result, narrowing to real when the
// imaginary parts vanish.
func fromCMat(m *linalg.CMat) value.Value {
	return value.Narrow(value.ComplexMatrix([]int{m.Rows, m.Cols}, m.Data))
}

// withClass converts a double result to single when an operand was single.
func withClass(r value.Value, operands ...value.Value) value.Value {
	for _, o := range operands {
		if o.Class() == value.Single {
			if s, err := value.ToSingle(r); err == nil {
				return s
			}
		}
	}
	return r
}

// matDivide computes a \ b (left) or a / b for matrix operands.
func matDivide(h heavy, left bool, a, b value.Value) (value.Value, bool, error) {
	ad, bd := a.Dims(), b.Dims()
	opName := "/"
	if left {
		opName = "\\"
	}
	if len(ad) != 2 || len(bd) != 2 {
		return nil, false, &value.Error{Msg: "operator " + opName + ": not defined for N-D objects"}
	}
	conform := ad[1] == bd[1]
	if left {
		conform = ad[0] == bd[0]
	}
	if !conform {
		return nil, false, &value.Error{ID: value.IDNonconformant,
			Msg: "operator " + opName + ": nonconformant arguments (op1 is " + value.DimsString(ad) +
				", op2 is " + value.DimsString(bd) + ")"}
	}
	if value.IsComplex(a) || value.IsComplex(b) {
		ca, err := toCMat(a)
		if err != nil {
			return nil, false, err
		}
		cb, err := toCMat(b)
		if err != nil {
			return nil, false, err
		}
		var r *linalg.CMat
		var info linalg.SolveInfo
		if left {
			r, info, err = h.CLeftDivide(ca, cb)
		} else {
			r, info, err = h.CRightDivide(ca, cb)
		}
		if err != nil {
			return nil, false, linalgErr(err)
		}
		return withClass(fromCMat(r), a, b), info.Singular, nil
	}
	ma, err := toMat(a)
	if err != nil {
		return nil, false, err
	}
	mb, err := toMat(b)
	if err != nil {
		return nil, false, err
	}
	var r *linalg.Mat
	var info linalg.SolveInfo
	if left {
		r, info, err = h.LeftDivide(ma, mb)
	} else {
		r, info, err = h.RightDivide(ma, mb)
	}
	if err != nil {
		return nil, false, linalgErr(err)
	}
	return withClass(fromMat(r), a, b), info.Singular, nil
}

// matPower computes a ^ b when at least one operand is a matrix.
func matPower(h heavy, a, b value.Value) (value.Value, bool, error) {
	ad, bd := a.Dims(), b.Dims()
	aScalar, bScalar := a.Numel() == 1, b.Numel() == 1
	switch {
	case !aScalar && !bScalar:
		return nil, false, &value.Error{Msg: "for x^y, only square matrix arguments are permitted and one argument must be scalar.  Use .^ for elementwise power."}
	case bScalar:
		if len(ad) != 2 || ad[0] != ad[1] {
			return nil, false, &value.Error{Msg: "for x^y, only square matrix arguments are permitted and one argument must be scalar.  Use .^ for elementwise power."}
		}
		if value.IsComplex(b) {
			return nil, false, &value.Error{Msg: "operator ^: complex exponent of a matrix is not implemented"}
		}
		p, _ := value.ScalarFloat(b)
		if value.IsComplex(a) {
			if p != math.Trunc(p) {
				return nil, false, &value.Error{Msg: "operator ^: fractional power of a complex matrix is not implemented"}
			}
			ca, err := toCMat(a)
			if err != nil {
				return nil, false, err
			}
			r, rcond, err := h.CMatrixPowerInt(ca, int(p))
			if err != nil {
				return nil, false, linalgErr(err)
			}
			return withClass(fromCMat(r), a), rcond < linalg.Eps, nil
		}
		ma, err := toMat(a)
		if err != nil {
			return nil, false, err
		}
		re, cx, rcond, err := h.MatrixPower(ma, p)
		if err != nil {
			return nil, false, linalgErr(err)
		}
		singular := rcond < linalg.Eps
		if re != nil {
			return withClass(fromMat(re), a), singular, nil
		}
		return withClass(fromCMat(cx), a), singular, nil
	default: // scalar ^ square matrix: V * diag(s .^ lambda) / V
		if len(bd) != 2 || bd[0] != bd[1] {
			return nil, false, &value.Error{Msg: "for x^y, only square matrix arguments are permitted and one argument must be scalar.  Use .^ for elementwise power."}
		}
		s, err := value.ScalarComplex(a)
		if err != nil {
			return nil, false, err
		}
		var vals []complex128
		var v *linalg.CMat
		if value.IsComplex(b) {
			cb, err := toCMat(b)
			if err != nil {
				return nil, false, err
			}
			vals, v, err = h.CEig(cb)
			if err != nil {
				return nil, false, linalgErr(err)
			}
		} else {
			mb, err := toMat(b)
			if err != nil {
				return nil, false, err
			}
			vals, v, err = h.Eig(mb)
			if err != nil {
				return nil, false, linalgErr(err)
			}
		}
		n := len(vals)
		vd := linalg.NewC(n, n) // V * D
		for j := 0; j < n; j++ {
			d := cmplx.Pow(s, vals[j])
			for i := 0; i < n; i++ {
				vd.Data[i+j*n] = v.Data[i+j*n] * d
			}
		}
		r, _, err := h.CRightDivide(vd, v)
		if err != nil {
			return nil, false, linalgErr(err)
		}
		return withClass(fromCMat(r), a, b), false, nil
	}
}

// linalgErr maps a linalg error to Octave-style wording.
func linalgErr(err error) error {
	if err == nil {
		return nil
	}
	return interp.AsError(err)
}
