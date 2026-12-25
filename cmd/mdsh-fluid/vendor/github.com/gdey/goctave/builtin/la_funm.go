package builtin

import (
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/linalg"
	"github.com/gdey/goctave/value"
)

// Matrix functions: expm, logm, sqrtm.

func registerLaFunm(in *interp.Interp) {
	regM(in, laExpm, "expm")
	regM(in, laLogm, "logm")
	regM(in, laSqrtm, "sqrtm")
}

func laFunmArg(c *interp.Call) (*laM, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	m, err := laMatArg(c, 0)
	if err != nil {
		return nil, err
	}
	if !m.isSquare() {
		return nil, c.Errorf("A must be a square matrix")
	}
	return m, nil
}

// laExpm implements expm(A).
func laExpm(c *interp.Call) ([]value.Value, error) {
	m, err := laFunmArg(c)
	if err != nil {
		return nil, err
	}
	if m.isComplex() {
		r, err := laH(c).CExpm(m.cx)
		if err != nil {
			return nil, laErr(c, err)
		}
		return one(m.out(fromCMat(r))), nil
	}
	r, err := laH(c).Expm(m.re)
	if err != nil {
		return nil, laErr(c, err)
	}
	return one(m.out(fromMat(r))), nil
}

// laLogm implements logm(A), the principal matrix logarithm.
func laLogm(c *interp.Call) ([]value.Value, error) {
	m, err := laFunmArg(c)
	if err != nil {
		return nil, err
	}
	var r *linalg.CMat
	if m.isComplex() {
		r, err = laH(c).CLogm(m.cx)
	} else {
		r, err = laH(c).Logm(m.re)
	}
	if err != nil {
		return nil, laErr(c, err)
	}
	return one(m.out(fromCMat(r))), nil
}

// laSqrtm implements sqrtm(A), the principal matrix square root.
func laSqrtm(c *interp.Call) ([]value.Value, error) {
	m, err := laFunmArg(c)
	if err != nil {
		return nil, err
	}
	var r *linalg.CMat
	var singular bool
	if m.isComplex() {
		r, singular, err = laH(c).CSqrtm(m.cx)
	} else {
		r, singular, err = laH(c).Sqrtm(m.re)
	}
	if err != nil {
		return nil, laErr(c, err)
	}
	if singular && m.rows > 1 {
		c.Interp.Warn("", "sqrtm: matrix is singular, may not have a square root")
	}
	return one(m.out(fromCMat(r))), nil
}
