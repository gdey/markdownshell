package builtin

import (
	"errors"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Matrix factorisations: lu, qr, chol, svd, eig, hess, schur, balance.

func registerLaFactor(in *interp.Interp) {
	regM(in, laLU, "lu")
	regM(in, laQR, "qr")
	regM(in, laChol, "chol")
	regM(in, laSVD, "svd")
	regM(in, laEig, "eig")
	regM(in, laHess, "hess")
	regM(in, laSchur, "schur")
	regM(in, laBalance, "balance")
}

// laPermVec converts a 0-based permutation to a 1-based row vector value.
func laPermVec(perm []int, column bool) value.Value {
	xs := make([]float64, len(perm))
	for i, p := range perm {
		xs[i] = float64(p + 1)
	}
	if column {
		return laColF(xs)
	}
	return laRowF(xs)
}

// laLU implements lu: Y = lu(A), [L, U] = lu(A), [L, U, P] = lu(A) and
// the "vector" option.
func laLU(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	vector := false
	if len(c.Args) == 2 {
		s, ok := laStrOpt(c.Args[1])
		if !ok || s != "vector" {
			return nil, c.Errorf("only the \"vector\" option is supported")
		}
		vector = true
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	var l, u value.Value
	var pm *linalg.Mat
	var perm []int
	if m.isComplex() {
		cl, cu, p, pv, err := laH(c).CLU(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		pm, perm = p, pv
		switch {
		case c.Nargout <= 1:
			y := linalg.NewC(m.rows, m.cols)
			for j := 0; j < m.cols; j++ {
				for i := 0; i < m.rows; i++ {
					if i > j {
						y.Set(i, j, cl.At(i, j))
					} else {
						y.Set(i, j, cu.At(i, j))
					}
				}
			}
			return one(m.out(fromCMat(y))), nil
		case c.Nargout == 2:
			pl, err := laH(c).CMul(pm.T().ToComplex(), cl)
			if err != nil {
				return nil, laErr(c, err)
			}
			return []value.Value{m.out(fromCMat(pl)), m.out(fromCMat(cu))}, nil
		}
		l, u = fromCMat(cl), fromCMat(cu)
	} else {
		rl, ru, p, pv, err := laH(c).LU(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		pm, perm = p, pv
		switch {
		case c.Nargout <= 1:
			y := linalg.New(m.rows, m.cols)
			for j := 0; j < m.cols; j++ {
				for i := 0; i < m.rows; i++ {
					if i > j {
						y.Set(i, j, rl.At(i, j))
					} else {
						y.Set(i, j, ru.At(i, j))
					}
				}
			}
			return one(m.out(fromMat(y))), nil
		case c.Nargout == 2:
			pl, err := laH(c).Mul(pm.T(), rl)
			if err != nil {
				return nil, laErr(c, err)
			}
			return []value.Value{m.out(fromMat(pl)), m.out(fromMat(ru))}, nil
		}
		l, u = fromMat(rl), fromMat(ru)
	}
	var p value.Value
	if vector {
		p = laPermVec(perm, false)
	} else {
		p = fromMat(pm)
	}
	return []value.Value{m.out(l), m.out(u), p}, nil
}

// laQR implements qr: R = qr(A), [Q, R] = qr(A), [Q, R, P] = qr(A), with
// the economy forms qr(A, 0) and qr(A, "econ") and the "vector"/"matrix"
// permutation options.
func laQR(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	econ, vector := false, false
	for _, o := range c.Args[1:] {
		if s, ok := laStrOpt(o); ok {
			switch s {
			case "econ":
				econ = true
			case "0":
				econ, vector = true, true
			case "vector":
				vector = true
			case "matrix":
				vector = false
			default:
				return nil, c.Errorf("option \"%s\" is not valid", s)
			}
			continue
		}
		a, ok := o.(*value.Array)
		if !ok || a.Numel() != 1 || a.Float(0) != 0 {
			return nil, c.Errorf("solving a system with qr(A, B) is not implemented yet")
		}
		econ, vector = true, true
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if m.isComplex() {
		if c.Nargout == 3 {
			return nil, c.Errorf("column pivoting of a complex matrix is not implemented yet")
		}
		q, r, err := laH(c).CQR(m.cx, econ)
		if err != nil {
			return nil, laErr(c, err)
		}
		if c.Nargout <= 1 {
			return one(m.out(fromCMat(r))), nil
		}
		return []value.Value{m.out(fromCMat(q)), m.out(fromCMat(r))}, nil
	}
	if c.Nargout == 3 {
		q, r, perm, err := laH(c).QRPivot(m.re, econ)
		if err != nil {
			return nil, laErr(c, err)
		}
		var p value.Value
		if vector {
			p = laPermVec(perm, false)
		} else {
			pm := linalg.New(m.cols, m.cols)
			for j, pj := range perm {
				pm.Set(pj, j, 1)
			}
			p = fromMat(pm)
		}
		return []value.Value{m.out(fromMat(q)), m.out(fromMat(r)), p}, nil
	}
	q, r, err := laH(c).QR(m.re, econ)
	if err != nil {
		return nil, laErr(c, err)
	}
	if c.Nargout <= 1 {
		return one(m.out(fromMat(r))), nil
	}
	return []value.Value{m.out(fromMat(q)), m.out(fromMat(r))}, nil
}

// laChol implements chol: R = chol(A), [R, p] = chol(A) and the "upper" /
// "lower" options.
func laChol(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	lower := false
	if len(c.Args) == 2 {
		s, ok := laStrOpt(c.Args[1])
		switch {
		case ok && s == "lower":
			lower = true
		case ok && s == "upper":
		default:
			return nil, c.Errorf("optional argument must be one of \"vector\", \"lower\", or \"upper\"")
		}
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("A must be a square matrix")
	}
	if m.isComplex() {
		return nil, laNoComplex(c)
	}
	a := m.re
	if lower {
		// The "lower" form reads the lower triangle: factor the transpose.
		a = a.T()
	}
	r, err := laH(c).Cholesky(a)
	p := 0.0
	if err != nil {
		var npd linalg.ErrNotPosDef
		if !errors.As(err, &npd) {
			return nil, laErr(c, err)
		}
		if c.Nargout < 2 {
			return nil, c.Errorf("input matrix must be positive definite")
		}
		p = float64(npd.Index)
		if r == nil {
			r = linalg.New(0, 0)
		}
	}
	if lower {
		r = r.T()
	}
	return laOuts(c, m.out(fromMat(r)), num(p)), nil
}

// laSVD implements svd: s = svd(A), [U, S, V] = svd(A) and the economy
// forms svd(A, 0) / svd(A, "econ").
func laSVD(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	econ := false
	if len(c.Args) == 2 {
		if s, ok := laStrOpt(c.Args[1]); ok {
			if s != "econ" && s != "0" {
				return nil, c.Errorf("option must be \"econ\" or 0")
			}
		} else if a, ok := c.Args[1].(*value.Array); !ok || a.Numel() != 1 || a.Float(0) != 0 {
			return nil, c.Errorf("option must be \"econ\" or 0")
		}
		econ = true
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !laFinite(m.re.Data) {
		return nil, c.Errorf("cannot take SVD of matrix containing Inf or NaN values")
	}
	if c.Nargout <= 1 {
		s, err := laH(c).SingularValues(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		return one(m.out(laColF(s))), nil
	}
	u, s, v, err := laH(c).SVD(m.re, econ)
	if err != nil {
		return nil, laErr(c, err)
	}
	sm := linalg.New(u.Cols, v.Cols)
	for i, x := range s {
		sm.Set(i, i, x)
	}
	return laOuts(c, m.out(fromMat(u)), m.out(fromMat(sm)), m.out(fromMat(v))), nil
}

// laEig implements eig: lambda = eig(A), [V, D] = eig(A), the generalized
// forms eig(A, B) and the "vector" / "matrix" options.
func laEig(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	args := c.Args
	asVector := c.Nargout <= 1
	for len(args) > 1 {
		s, ok := laStrOpt(args[len(args)-1])
		if !ok {
			break
		}
		switch s {
		case "vector":
			asVector = true
		case "matrix":
			asVector = false
		case "balance", "nobalance", "chol", "qz":
		default:
			return nil, c.Errorf("invalid option \"%s\"", s)
		}
		args = args[:len(args)-1]
	}
	if len(args) > 2 {
		return nil, c.InvalidCall()
	}
	m, err := laMatVal(c, args[0])
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("argument must be a square matrix")
	}
	var vals []complex128
	var vecs *linalg.CMat
	wantV := c.Nargout == 2
	if len(args) == 2 {
		b, err := laMatVal(c, args[1])
		if err != nil {
			return nil, err
		}
		if !b.isSquare() {
			return nil, c.Errorf("argument must be a square matrix")
		}
		if b.rows != m.rows {
			return nil, c.Errorf("argument dimensions do not match")
		}
		vals, vecs, err = laGenEig(c, m, b)
		if err != nil {
			return nil, laEigErr(c, err)
		}
		m.single = m.single || b.single
	} else {
		switch {
		case m.isComplex() && wantV:
			vals, vecs, err = laH(c).CEig(m.cx)
		case m.isComplex():
			vals, err = laH(c).CEigVals(m.cx)
		case wantV:
			vals, vecs, err = laH(c).Eig(m.re)
		default:
			vals, err = laH(c).EigVals(m.re)
		}
		if err != nil {
			return nil, laEigErr(c, err)
		}
	}
	var d value.Value
	if asVector {
		d = laVecC(vals, true)
	} else {
		n := len(vals)
		dm := linalg.NewC(n, n)
		for i, z := range vals {
			dm.Set(i, i, z)
		}
		d = fromCMat(dm)
	}
	if !wantV {
		return one(m.out(d)), nil
	}
	return []value.Value{m.out(fromCMat(vecs)), m.out(d)}, nil
}

func laEigErr(c *interp.Call, err error) error {
	if errors.Is(err, linalg.ErrNonFinite) {
		return c.Errorf("matrix contains Inf or NaN values, cannot compute")
	}
	return laErr(c, err)
}

// laGenEig solves the generalized problem A*v = lambda*B*v. A symmetric A
// with a symmetric positive-definite B is reduced through the Cholesky
// factor of B (real ascending eigenvalues, V'*B*V = I); every other pair
// is solved as the standard problem for B \ A, which is only adequate for
// a well-conditioned B.
func laGenEig(c *interp.Call, a, b *laM) ([]complex128, *linalg.CMat, error) {
	if !a.isComplex() && !b.isComplex() && linalg.IsSymmetric(a.re, 0) && linalg.IsSymmetric(b.re, 0) {
		if r, err := laH(c).Cholesky(b.re); err == nil {
			rt := r.T()
			x, err := laH(c).ForwardSubst(rt, a.re)
			if err != nil {
				return nil, nil, err
			}
			ct, err := laH(c).ForwardSubst(rt, x.T())
			if err != nil {
				return nil, nil, err
			}
			n := ct.Rows
			sym := linalg.New(n, n)
			for j := 0; j < n; j++ {
				for i := 0; i < n; i++ {
					sym.Set(i, j, 0.5*(ct.At(i, j)+ct.At(j, i)))
				}
			}
			w, y, err := laH(c).SymEig(sym)
			if err != nil {
				return nil, nil, err
			}
			v, err := laH(c).BackSubst(r, y)
			if err != nil {
				return nil, nil, err
			}
			vals := make([]complex128, len(w))
			for i, x := range w {
				vals[i] = complex(x, 0)
			}
			return vals, v.ToComplex(), nil
		}
	}
	if a.isComplex() || b.isComplex() {
		q, _, err := laH(c).CLeftDivide(b.complexMat(), a.complexMat())
		if err != nil {
			return nil, nil, err
		}
		return laH(c).CEig(q)
	}
	q, _, err := laH(c).LeftDivide(b.re, a.re)
	if err != nil {
		return nil, nil, err
	}
	return laH(c).Eig(q)
}

// laHess implements H = hess(A) and [P, H] = hess(A).
func laHess(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("argument must be a square matrix")
	}
	var h, p value.Value
	if m.isComplex() {
		ch, cp, err := laH(c).CHess(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		h, p = fromCMat(ch), fromCMat(cp)
	} else {
		rh, rp, err := laH(c).Hess(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		h, p = fromMat(rh), fromMat(rp)
	}
	if c.Nargout <= 1 {
		return one(m.out(h)), nil
	}
	return []value.Value{m.out(p), m.out(h)}, nil
}

// laSchur implements S = schur(A), [U, S] = schur(A) and the "real" /
// "complex" options.
func laSchur(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	cplx := false
	if len(c.Args) == 2 {
		s, ok := laStrOpt(c.Args[1])
		switch {
		case ok && s == "complex":
			cplx = true
		case ok && s == "real":
		case ok:
			return nil, c.Errorf("ordering option \"%s\" is not implemented yet", s)
		default:
			return nil, c.Errorf("second argument must be a string")
		}
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("argument must be a square matrix")
	}
	var s, u value.Value
	if m.isComplex() || cplx {
		t, z, err := laH(c).CSchur(m.complexMat())
		if err != nil {
			return nil, laErr(c, err)
		}
		s, u = fromCMat(t), fromCMat(z)
	} else {
		t, z, err := laH(c).Schur(m.re)
		if err != nil {
			return nil, laErr(c, err)
		}
		s, u = fromMat(t), fromMat(z)
	}
	if c.Nargout <= 1 {
		return one(m.out(s)), nil
	}
	return []value.Value{m.out(u), m.out(s)}, nil
}

// laBalance implements AA = balance(A), [DD, AA] = balance(A) and
// [S, P, AA] = balance(A) (scaling only, no permutation).
func laBalance(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	m, err := laRealArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("argument must be a square matrix")
	}
	b, scale, err := laH(c).Balance(m.re)
	if err != nil {
		return nil, laErr(c, err)
	}
	switch {
	case c.Nargout <= 1:
		return one(m.out(fromMat(b))), nil
	case c.Nargout == 2:
		return []value.Value{m.out(fromMat(linalg.Diag(scale))), m.out(fromMat(b))}, nil
	}
	perm := make([]float64, len(scale))
	for i := range perm {
		perm[i] = float64(i + 1)
	}
	return []value.Value{m.out(laColF(scale)), laColF(perm), m.out(fromMat(b))}, nil
}
