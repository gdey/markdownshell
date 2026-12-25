package builtin

import (
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCoreOps registers the function forms of the operators and the
// concatenation functions.
func registerCoreOps(in *interp.Interp) {
	binary := map[string]value.Op{
		"minus": value.OpSub, "rdivide": value.OpElDiv, "ldivide": value.OpElLeftDiv,
		"mrdivide": value.OpDiv, "mldivide": value.OpLeftDiv, "power": value.OpElPow,
		"mpower": value.OpPow, "eq": value.OpEq, "ne": value.OpNe, "lt": value.OpLt,
		"le": value.OpLe, "gt": value.OpGt, "ge": value.OpGe,
	}
	for name, op := range binary {
		op := op
		reg(in, func(c *interp.Call) ([]value.Value, error) {
			if err := c.NArgs(2, 2); err != nil {
				return nil, err
			}
			return oneErr(c.Interp.Binary(op, c.Args[0], c.Args[1]))
		}, name)
	}
	// plus, times, mtimes, and, or accept two or more arguments.
	nary := map[string]value.Op{
		"plus": value.OpAdd, "times": value.OpElMul, "mtimes": value.OpMul,
		"and": value.OpElAnd, "or": value.OpElOr,
	}
	for name, op := range nary {
		op := op
		reg(in, func(c *interp.Call) ([]value.Value, error) {
			if err := c.NArgs(2, -1); err != nil {
				return nil, err
			}
			acc := c.Args[0]
			for _, a := range c.Args[1:] {
				var err error
				if acc, err = c.Interp.Binary(op, acc, a); err != nil {
					return nil, err
				}
			}
			return one(acc), nil
		}, name)
	}
	unary := map[string]value.Op{
		"uminus": value.OpUMinus, "uplus": value.OpUPlus, "not": value.OpNot,
		"transpose": value.OpTranspose, "ctranspose": value.OpHermitian,
	}
	for name, op := range unary {
		op := op
		reg(in, func(c *interp.Call) ([]value.Value, error) {
			if err := c.NArgs(1, 1); err != nil {
				return nil, err
			}
			return oneErr(value.Unary(op, c.Args[0]))
		}, name)
	}
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		// xor (X1, X2, ...) folds from the left.
		if err := c.NArgs(2, -1); err != nil {
			return nil, err
		}
		acc := c.Args[0]
		for _, y := range c.Args[1:] {
			a, err := value.Binary(value.OpElOr, acc, y)
			if err != nil {
				if ve, ok := err.(*value.Error); ok && ve.ID == value.IDNonconformant {
					return nil, c.Errorf("X and Y must be of compatible size or scalars")
				}
				return nil, err
			}
			b, err := value.Binary(value.OpElAnd, acc, y)
			if err != nil {
				return nil, err
			}
			nb, err := value.Unary(value.OpNot, b)
			if err != nil {
				return nil, err
			}
			if acc, err = value.Binary(value.OpElAnd, a, nb); err != nil {
				return nil, err
			}
		}
		return one(acc), nil
	}, "xor")

	reg(in, biColon, "colon")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return one(value.Empty()), nil
		}
		c.Interp.WarnConcat(c.Args)
		return oneErr(value.HorzCat(c.Args...))
	}, "horzcat")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return one(value.Empty()), nil
		}
		c.Interp.WarnConcat(c.Args)
		return oneErr(value.VertCat(c.Args...))
	}, "vertcat")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, -1); err != nil {
			return nil, err
		}
		dim, err := c.Int(0)
		if err != nil || dim < 1 {
			return nil, c.Errorf("DIM must be a valid dimension")
		}
		if len(c.Args) == 1 {
			return one(value.Empty()), nil
		}
		c.Interp.WarnConcat(c.Args[1:])
		return oneErr(value.Cat(dim, c.Args[1:]...))
	}, "cat")
}

func biColon(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	base, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	step := 1.0
	li := 1
	if len(c.Args) == 3 {
		if step, err = c.Float(1); err != nil {
			return nil, err
		}
		li = 2
	}
	limit, err := c.Float(li)
	if err != nil {
		return nil, err
	}
	r, err := value.Range(base, step, limit)
	if err != nil {
		return nil, err
	}
	for _, a := range c.Args {
		if cls := a.Class(); cls.IsInteger() || cls == value.Single {
			return oneErr(value.Convert(r, cls))
		}
	}
	return one(r), nil
}
